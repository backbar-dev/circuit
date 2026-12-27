// Command kitlint checks an app made from vps-app-template for the mistakes
// the kit cannot prevent by construction. The reusable CI workflow runs it;
// run it locally with `go run github.com/backbar-dev/circuit/cmd/kitlint .`.
//
// Go code outside the kit must not make its own network clients: no
// http.Get or its siblings, no http.DefaultClient or DefaultTransport, no
// http.Client or http.Transport literals, no net.Dial or tls.Dial, and no
// os/exec. Outside services are reached through egress.New, so outbound in
// backbar.yaml stays the complete list.
//
// Nor may it read or write a cookie with net/http's own calls: a cookie is
// kept through package device, which signs it and sets its attributes.
//
// Nor may its SQL use a PRAGMA, SQLite's schema tables or the database's
// clock. Package sqlitex sets every connection, and a PRAGMA on the pool's
// one connection would change it for the whole process; a time comes from
// Go, so the test clock applies and the SQL stays portable.
//
// Templates must work under the kit's CSP and htmx settings: no inline event
// handlers, no style attributes, no <style> blocks, no hx-on or x-html, and
// no <script> without the nonce.
//
// "kitlint all" adds the checks on the rest of the repository; see all.go.
package main

import (
	"flag"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

type finding struct {
	pos  string
	rule string
	msg  string
}

// Usage:
//
//	kitlint [dir]                    the code and template checks (as before)
//	kitlint all [-base REF] [-upstream] [dir]
//	                                 every check: code, compose, docs, vendor,
//	                                 migrations, generated files, Dockerfile,
//	                                 workflows and the manifest

// Remove only after checking Machine main against the accepted release.
const machineReleasePending = false

func main() {
	args := os.Args[1:]
	var (
		findings []finding
		warnings []finding
		err      error
	)
	if len(args) > 0 && args[0] == "all" {
		fl := flag.NewFlagSet("all", flag.ExitOnError)
		base := fl.String("base", "", "git ref the migrations are compared with, such as origin/main; a ref that cannot be read fails the run")
		upstream := fl.Bool("upstream", false, "download each vendored file again and compare it with the registry")
		minKit := fl.String("min-kit", "", "the oldest Circuit version the app may require, such as v0.7.0")
		machine := fl.String("machine", machineRequirementsURL, "URL or file of the server platform's declaration requirements (the oldest kit and the required fields); off skips the check")
		_ = fl.Parse(args[1:])
		if machineReleasePending {
			fmt.Fprintln(os.Stderr, "kitlint: Machine declaration requirements pending in untagged Circuit C0. Use a released Circuit toolchain.")
			os.Exit(2)
		}
		root := "."
		if fl.NArg() > 0 {
			root = fl.Arg(0)
		}
		findings, warnings, err = lintAll(root, options{base: *base, upstream: *upstream, minKit: *minKit, machine: *machine})
	} else {
		root := "."
		if len(args) > 0 {
			root = args[0]
		}
		findings, err = lint(root)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "kitlint:", err)
		os.Exit(2)
	}
	report("warning", warnings)
	report("error", findings)
	if len(findings) > 0 {
		fmt.Fprintf(os.Stderr, "kitlint: %d finding(s)\n", len(findings))
		os.Exit(1)
	}
}

func report(level string, fs []finding) {
	for _, f := range fs {
		fmt.Printf("%s: %s: %s: %s\n", f.pos, level, f.rule, f.msg)
		if os.Getenv("GITHUB_ACTIONS") == "true" {
			file, line, _ := strings.Cut(f.pos, ":")
			line, _, _ = strings.Cut(line, ":")
			if line == "" {
				line = "1"
			}
			fmt.Printf("::%s file=%s,line=%s,title=kitlint %s::%s\n", level, file, line, f.rule, f.msg)
		}
	}
}

func lint(root string) ([]finding, error) {
	var out []finding
	// The kit's own packages open and inspect the database; the sql rule is
	// for the apps made with it.
	kitItself := isKitModule(moduleOf(root))
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "vendor", "node_modules", "testdata":
				if path != root {
					return filepath.SkipDir
				}
			}
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		switch {
		case strings.HasSuffix(path, "_test.go"):
			// Tests run in CI, never in the container, and need their own
			// HTTP clients and commands to drive the app from outside.
			return nil
		case strings.HasSuffix(path, ".go"):
			fs, err := lintGo(path, rel)
			if err != nil {
				return err
			}
			for _, f := range fs {
				if !(kitItself && f.rule == "sql") {
					out = append(out, f)
				}
			}
		case strings.HasSuffix(path, ".html") || strings.HasSuffix(path, ".tmpl"):
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			out = append(out, lintTemplate(rel, string(b))...)
		}
		return nil
	})
	return out, err
}

var bannedHTTPFuncs = map[string]bool{"Get": true, "Post": true, "Head": true, "PostForm": true}

// cookieHTTPNames are net/http's cookie functions and type, and
// cookieMethods the request's cookie methods. kitlint has no type
// information, so a method of these names on any value is flagged.
var (
	cookieHTTPNames = map[string]bool{"SetCookie": true, "Cookie": true, "ParseCookie": true, "ParseSetCookie": true}
	cookieMethods   = map[string]bool{"Cookie": true, "Cookies": true, "CookiesNamed": true}
)

// escapeBypass are the html/template types that tell the template a value is
// already safe, so it is inserted without escaping.
var escapeBypass = map[string]bool{"HTML": true, "HTMLAttr": true, "JS": true, "JSStr": true, "CSS": true, "URL": true, "Srcset": true}

func lintGo(path, rel string) ([]finding, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	// Map each import's local name to its path, so an aliased import of
	// net/http is still recognised.
	names := map[string]string{}
	for _, imp := range f.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)
		name := p[strings.LastIndex(p, "/")+1:]
		if imp.Name != nil {
			name = imp.Name.Name
		}
		names[name] = p
	}
	var out []finding
	add := func(n ast.Node, rule, msg string) {
		pos := fset.Position(n.Pos())
		pos.Filename = rel
		out = append(out, finding{pos.String(), rule, msg})
	}
	for _, imp := range f.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)
		switch p {
		case "os/exec":
			add(imp, "exec", "an app must not run other programs")
		case "plugin":
			add(imp, "exec", "an app must not load code at run time")
		case "net/smtp":
			add(imp, "egress", "net/smtp sends mail outside the kit; use the mail package (s.mail)")
		case "net/rpc", "net/rpc/jsonrpc":
			add(imp, "egress", p+" opens connections outside the egress client")
		case "net/http":
			if imp.Name != nil && imp.Name.Name == "." {
				add(imp, "router", "a dot import of net/http hides its handlers and servers from kitlint's checks; import it by name")
			}
		}
	}
	pkgOf := func(e ast.Expr) (string, string, bool) {
		sel, ok := e.(*ast.SelectorExpr)
		if !ok {
			return "", "", false
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok {
			return "", "", false
		}
		p, ok := names[id.Name]
		return p, sel.Sel.Name, ok
	}
	// isHTTP reports whether e names net/http's type called name.
	isHTTP := func(e ast.Expr, name string) bool {
		p, n, ok := pkgOf(e)
		return ok && p == "net/http" && n == name
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			p, name, ok := pkgOf(x)
			if !ok {
				return true
			}
			switch {
			case p == "net/http" && bannedHTTPFuncs[name]:
				add(x, "egress", "http."+name+" uses the default client; use the client from egress.New")
			case p == "net/http" && (name == "DefaultClient" || name == "DefaultTransport"):
				add(x, "egress", "http."+name+" bypasses the egress allowlist; use egress.New")
			case p == "net" && strings.HasPrefix(name, "Dial"):
				add(x, "egress", "net."+name+" opens a connection outside the egress client")
			case p == "html/template" && escapeBypass[name]:
				add(x, "escaping", "template."+name+" marks text as safe and skips escaping; pass the plain string to the template")
			case p == "crypto/tls" && strings.HasPrefix(name, "Dial"):
				add(x, "egress", "tls."+name+" opens a connection outside the egress client")
			case p == "net/http" && name == "Transport":
				add(x, "egress", "an http.Transport makes connections outside the egress client; use egress.New")
			case p == "net/http/httputil" && (name == "ReverseProxy" || name == "NewSingleHostReverseProxy"):
				add(x, "egress", "httputil."+name+" forwards requests outside the egress client")
			case p == "net/http" && cookieHTTPNames[name]:
				add(x, "cookie", "http."+name+" handles a cookie outside the kit; keep device state with package device")
			case p == "os" && name == "StartProcess":
				add(x, "exec", "an app must not run other programs")
			case p == "syscall" && (name == "Exec" || name == "ForkExec" || name == "StartProcess"):
				add(x, "exec", "an app must not run other programs")
			}
		case *ast.CompositeLit:
			if isHTTP(x.Type, "Client") {
				add(x, "egress", "an http.Client literal bypasses the egress allowlist; use egress.New")
			}
		case *ast.BasicLit:
			if x.Kind == token.STRING {
				if v, err := strconv.Unquote(x.Value); err == nil && (strings.EqualFold(v, "Set-Cookie") || strings.EqualFold(v, "Cookie")) {
					add(x, "cookie", "the "+v+" header is read or written outside the kit; keep device state with package device")
				}
			}
		case *ast.CallExpr:
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok && cookieMethods[sel.Sel.Name] {
				if _, _, isPkg := pkgOf(sel); !isPkg {
					add(x, "cookie", "r."+sel.Sel.Name+" reads a cookie outside the kit; keep device state with package device")
				}
			}
			// new(http.Client) makes a client as surely as a literal does.
			if id, ok := x.Fun.(*ast.Ident); ok && id.Name == "new" && len(x.Args) == 1 && isHTTP(x.Args[0], "Client") {
				add(x, "egress", "new(http.Client) bypasses the egress allowlist; use egress.New")
			}
		case *ast.ValueSpec:
			// var c http.Client declares a usable client; a pointer is fine,
			// because it must still be given one, from egress.New.
			if x.Type != nil && isHTTP(x.Type, "Client") {
				add(x, "egress", "a variable of type http.Client is a client outside the egress allowlist; hold the *http.Client from egress.New")
			}
		case *ast.Field:
			if isHTTP(x.Type, "Client") {
				add(x, "egress", "a field of type http.Client is a client outside the egress allowlist; hold the *http.Client from egress.New")
			}
		}
		return true
	})
	lintSQL(f, add)
	if isServerMain(rel) && inImageBuild(path) {
		lintServerMux(f, pkgOf, add)
		lintServerHandler(f, pkgOf, add)
	}
	return out, nil
}

// serverWrappers are net/http's muxes and the handlers that wrap another
// handler. In cmd/server, each would put a handler of its own in front of
// the kit's router, or beside it.
var serverWrappers = map[string]bool{
	"NewServeMux": true, "ServeMux": true, "DefaultServeMux": true, "Handle": true, "HandleFunc": true,
	"StripPrefix": true, "TimeoutHandler": true, "MaxBytesHandler": true, "AllowQuerySemicolons": true,
	"NewCrossOriginProtection": true,
}

// isServerMain reports whether rel is a file of the app's cmd/server, the
// main package the Dockerfile builds.
func isServerMain(rel string) bool {
	rel = filepath.ToSlash(rel)
	return strings.HasPrefix(rel, "cmd/server/") && !strings.Contains(strings.TrimPrefix(rel, "cmd/server/"), "/")
}

// nonImageTags are the build tags that no image is built with: the
// development build, the profiler and the test kit.
var nonImageTags = map[string]bool{"dev": true, "perf": true, "kittest": true}

// inImageBuild reports whether the file at path may be part of the image.
// A file is left out only when its //go:build line needs one of
// nonImageTags; every other tag is taken as set, so a file behind any
// other tag is checked as though it ships.
func inImageBuild(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return true
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "package ") {
			break
		}
		if !constraint.IsGoBuild(line) {
			continue
		}
		expr, err := constraint.Parse(line)
		if err != nil {
			return true
		}
		return expr.Eval(func(tag string) bool { return !nonImageTags[tag] })
	}
	return true
}

// lintServerHandler requires, in cmd/server, that the handler given to
// http.Server's Handler field, http.ListenAndServe, ListenAndServeTLS,
// Serve and ServeTLS is the kit's router itself: a call of router.New or of
// a method named Routes, or a variable set from one. Anything else,
// http.HandlerFunc wrappers and nil (the default mux) included, is
// refused.
func lintServerHandler(f *ast.File, pkgOf func(ast.Expr) (string, string, bool), add func(ast.Node, string, string)) {
	const routerPkg = "github.com/backbar-dev/circuit/router"
	isRouterCall := func(e ast.Expr) bool {
		c, ok := e.(*ast.CallExpr)
		if !ok {
			return false
		}
		if p, name, ok := pkgOf(c.Fun); ok {
			return p == routerPkg && name == "New"
		}
		sel, ok := c.Fun.(*ast.SelectorExpr)
		return ok && sel.Sel.Name == "Routes" && len(c.Args) == 0
	}
	// routers holds the variables set only from the router.
	routers := map[string]bool{}
	others := map[string]bool{}
	note := func(id *ast.Ident, v ast.Expr) {
		if id == nil || id.Name == "_" {
			return
		}
		if isRouterCall(v) {
			routers[id.Name] = true
		} else {
			others[id.Name] = true
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.AssignStmt:
			if len(x.Lhs) == len(x.Rhs) {
				for i, l := range x.Lhs {
					if id, ok := l.(*ast.Ident); ok {
						note(id, x.Rhs[i])
					}
				}
			} else {
				for _, l := range x.Lhs {
					if id, ok := l.(*ast.Ident); ok {
						others[id.Name] = true
					}
				}
			}
		case *ast.ValueSpec:
			for i, id := range x.Names {
				if i < len(x.Values) {
					note(id, x.Values[i])
				} else {
					others[id.Name] = true
				}
			}
		}
		return true
	})
	isRouter := func(e ast.Expr) bool {
		if isRouterCall(e) {
			return true
		}
		id, ok := e.(*ast.Ident)
		return ok && routers[id.Name] && !others[id.Name]
	}
	const msg = "cmd/server must serve the kit's router itself, the value router.New or a Routes method returns, so that the routes the server answers are the routes circuit routes -check compares with backbar.yaml"
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CompositeLit:
			t := x.Type
			if u, ok := t.(*ast.StarExpr); ok {
				t = u.X
			}
			if p, name, ok := pkgOf(t); !ok || p != "net/http" || name != "Server" {
				return true
			}
			var h ast.Expr
			for _, el := range x.Elts {
				if kv, ok := el.(*ast.KeyValueExpr); ok {
					if k, ok := kv.Key.(*ast.Ident); ok && k.Name == "Handler" {
						h = kv.Value
					}
				}
			}
			if h == nil || !isRouter(h) {
				add(x, "router", "http.Server's Handler is not the kit's router: "+msg)
			}
		case *ast.CallExpr:
			p, name, ok := pkgOf(x.Fun)
			if !ok || p != "net/http" {
				return true
			}
			arg := map[string]int{"ListenAndServe": 1, "Serve": 1, "ListenAndServeTLS": 3, "ServeTLS": 3}
			i, served := arg[name]
			if !served {
				return true
			}
			if i >= len(x.Args) || !isRouter(x.Args[i]) {
				add(x, "router", "http."+name+" is given a handler other than the kit's router: "+msg)
			}
		case *ast.AssignStmt:
			// srv.Handler = h on a server built elsewhere in the file.
			for i, l := range x.Lhs {
				if sel, ok := l.(*ast.SelectorExpr); ok && sel.Sel.Name == "Handler" && i < len(x.Rhs) && !isRouter(x.Rhs[i]) {
					add(x, "router", "a server's Handler is set to something other than the kit's router: "+msg)
				}
			}
		}
		return true
	})
}

// lintServerMux refuses, in cmd/server, an http.ServeMux and every net/http
// handler that wraps another. circuit routes -check compares the routes
// the kit's router registers with backbar.yaml, so the server must serve
// that router as it is, with nothing in front of it that answers other
// paths or changes the ones it answers.
func lintServerMux(f *ast.File, pkgOf func(ast.Expr) (string, string, bool), add func(ast.Node, string, string)) {
	ast.Inspect(f, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if p, name, ok := pkgOf(sel); ok && p == "net/http" && serverWrappers[name] {
			add(sel, "router", "http."+name+" puts a handler in front of or beside the kit's router in cmd/server, so the routes the server answers could differ from the routes circuit routes -check compares with backbar.yaml; serve the router itself")
		}
		return true
	})
}

var (
	reOnAttr     = regexp.MustCompile(`(?i)<[^>]*\son[a-z]+\s*=`)
	reStyleAttr  = regexp.MustCompile(`(?i)<[^>]*\sstyle\s*=`)
	reStyleTag   = regexp.MustCompile(`(?i)<style[\s>]`)
	reHxOn       = regexp.MustCompile(`(?i)\shx-on[:\-=]`)
	reXHTML      = regexp.MustCompile(`(?i)\sx-html\s*=`)
	reScript     = regexp.MustCompile(`(?i)<script\b[^>]*>`)
	reJSURL      = regexp.MustCompile(`(?i)(href|src|action)\s*=\s*["']?\s*javascript:`)
	reExternal   = regexp.MustCompile(`(?i)<(script|link|img|iframe)\b[^>]*\s(src|href)\s*=\s*["']?(https?:)?//`)
	reHTMLHelper = regexp.MustCompile(`\|\s*safeHTML|template\.HTML\b`)
)

func lintTemplate(rel, s string) []finding {
	var out []finding
	lineOf := func(i int) int { return strings.Count(s[:i], "\n") + 1 }
	check := func(re *regexp.Regexp, rule, msg string) {
		for _, m := range re.FindAllStringIndex(s, -1) {
			out = append(out, finding{fmt.Sprintf("%s:%d", rel, lineOf(m[0])), rule, msg})
		}
	}
	check(reOnAttr, "csp", "inline event handler; bind behaviour in app.js with Alpine.data")
	check(reStyleAttr, "csp", "style attribute; use a class, or set a custom property from app.js")
	check(reStyleTag, "csp", "<style> block; move the rules to app.css")
	check(reHxOn, "htmx", "hx-on runs inline script; use an Alpine component")
	check(reXHTML, "alpine", "x-html inserts unescaped HTML; use x-text")
	check(reJSURL, "csp", "javascript: URL")
	check(reExternal, "csp", "a file from another site; vendor it under static/")
	check(reHTMLHelper, "escaping", "unescaped HTML; let html/template escape the value")
	for _, m := range reScript.FindAllStringIndex(s, -1) {
		tag := s[m[0]:m[1]]
		if !strings.Contains(tag, "src=") && !strings.Contains(tag, "nonce=") {
			out = append(out, finding{fmt.Sprintf("%s:%d", rel, lineOf(m[0])), "csp", "inline <script> without the nonce"})
		}
	}
	return out
}
