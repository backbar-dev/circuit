// Command circuit holds the author's tools for backbar.yaml.
//
//	circuit routes [-server ./cmd/server] [-table FILE] [-check] [dir]
//
// routes prints the app's routes in A3's form, as backbar.yaml's roles and
// routes keys, so that an author can compare them with the file. A role
// whose routes the app registers with access.CardRole is written with
// card: true, and card is never written in readers (revision 17). It reads the route
// table the app prints with -routes (go run <server> -routes, run in dir),
// or the table in FILE ("-" for standard input). The card page labels come
// from backbar.yaml in dir, when it exists.
//
// With -check it compares the routes with backbar.yaml instead of printing
// them, and lists every difference.
//
// What -check proves: every route the kit's router registers, read from
// the table the server prints with -routes, has the pattern, methods, who,
// readers and card page that backbar.yaml declares, every route the file
// declares is registered, and each card role's routes are registered with
// access.CardRole. It reads the router, not the running server, so it
// proves nothing about a handler that cmd/server puts in front of the
// router or beside it.
//
// kitlint stops the usual ways of doing that, and the obvious deliberate
// ones: in cmd/server, every server must be given the router itself, and
// an http.ServeMux, the default mux and net/http's wrapping handlers are
// refused; net/http may not be dot-imported anywhere. kitlint is not a
// sandbox, and code written to evade it can still do so. The proxy
// enforces backbar.yaml's routes whatever the app serves, so a handler the
// router does not know about can be reached only by the people the route
// around it admits.
//
//	circuit label [-predicate] [-circuit VERSION] [dir]
//
// label checks backbar.yaml in dir and prints the value of the image label
// run.backbar.declaration: the file as one line of JSON. With -predicate it
// prints the attestation's predicate for that label instead, naming the
// version of Circuit's tools (-circuit, or the version this command was
// built from). The app CI's publish job uses both.
//
// Exit status: 0 when the routes were printed or agree, or the label was
// printed; 1 when the routes differ from backbar.yaml; 2 on a usage or
// setup error, or a backbar.yaml that fails its checks.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/backbar-dev/circuit/access"
	"github.com/backbar-dev/circuit/backbar"
	"github.com/backbar-dev/circuit/router"
)

func main() { os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)) }

const usage = `usage: circuit routes [-server ./cmd/server] [-table FILE] [-check] [dir]
       circuit label [-predicate] [-circuit VERSION] [dir]`

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	switch args[0] {
	case "routes":
		return routes(args[1:], stdin, stdout, stderr)
	case "label":
		return label(args[1:], stdout, stderr)
	}
	fmt.Fprintf(stderr, "circuit: %q is not a command\n%s\n", args[0], usage)
	return 2
}

func routes(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("routes", flag.ContinueOnError)
	fs.SetOutput(stderr)
	server := fs.String("server", "./cmd/server", "the app's main package, which prints its route table with -routes")
	table := fs.String("table", "", "read the route table from this file (- for standard input) instead of running the server")
	check := fs.Bool("check", false, "compare the routes with backbar.yaml and list every difference")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	dir := "."
	if fs.NArg() > 1 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	if fs.NArg() == 1 {
		dir = fs.Arg(0)
	}
	fail := func(err error) int {
		fmt.Fprintln(stderr, "circuit routes:", err)
		return 2
	}

	// A root that holds both backbar.yaml and app.yaml is refused, with or
	// without -check.
	if _, err := backbar.ManifestFile(dir); err != nil {
		return fail(err)
	}
	var file *backbar.File
	if _, err := os.Stat(filepath.Join(dir, backbar.FileName)); err == nil {
		if file, err = backbar.LoadDir(dir); err != nil {
			return fail(err)
		}
	} else if *check {
		return fail(fmt.Errorf("there is no %s in %s to check against", backbar.FileName, dir))
	}

	var raw []byte
	var err error
	switch *table {
	case "":
		raw, err = serverTable(dir, *server)
	case "-":
		raw, err = io.ReadAll(io.LimitReader(stdin, 4<<20))
	default:
		raw, err = os.ReadFile(*table)
	}
	if err != nil {
		return fail(err)
	}
	rs, err := ParseTable(raw)
	if err != nil {
		return fail(err)
	}
	var cards map[string]string
	if file != nil {
		cards = file.CardPages()
	}
	got, err := backbar.FromRouter(rs, cards)
	if err != nil {
		return fail(err)
	}
	if !*check {
		fmt.Fprint(stdout, backbar.FormatRoles(file, got)+backbar.FormatRoutes(got))
		return 0
	}
	if diff := append(backbar.CompareRoutes(file.Routes, got), backbar.CompareCardRoles(file, got)...); len(diff) > 0 {
		fmt.Fprintln(stderr, "The app's routes differ from backbar.yaml:")
		for _, d := range diff {
			fmt.Fprintln(stderr, "  "+d)
		}
		fmt.Fprintln(stderr, "Change the code or backbar.yaml until they agree. circuit routes, without -check, prints the app's routes in the file's form.")
		return 1
	}
	fmt.Fprintln(stdout, "The app's routes agree with backbar.yaml.")
	return 0
}

func serverTable(dir, server string) ([]byte, error) {
	cmd := exec.Command("go", "run", server, "-routes")
	cmd.Dir = dir
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("go run %s -routes: %v\n%s", server, err, strings.TrimSpace(errb.String()))
	}
	return out.Bytes(), nil
}

// ParseTable reads the route table router.(*Router).Table prints: one route
// a line, as the method ("*" for none), the path and the level.
func ParseTable(b []byte) ([]router.Route, error) {
	var out []router.Route
	sc := bufio.NewScanner(bytes.NewReader(b))
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 3 {
			return nil, fmt.Errorf("line %d of the route table is not \"method path level\"", n)
		}
		method, path := f[0], f[1]
		if method == "*" {
			method = ""
		}
		rest := strings.TrimSpace(strings.TrimPrefix(line, f[0]))
		rest = strings.TrimSpace(strings.TrimPrefix(rest, path))
		level, err := access.ParseLevel(rest)
		if err != nil {
			return nil, fmt.Errorf("line %d of the route table: %w", n, err)
		}
		pattern := path
		if method != "" {
			pattern = method + " " + path
		}
		out = append(out, router.Route{Pattern: pattern, Method: method, Path: path, Level: level})
	}
	if len(out) == 0 {
		return nil, errors.New("the route table is empty")
	}
	return out, sc.Err()
}

func label(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("label", flag.ContinueOnError)
	fs.SetOutput(stderr)
	predicate := fs.Bool("predicate", false, "print the attestation's predicate for the label")
	version := fs.String("circuit", "", "the version of Circuit's tools to name in the predicate (default: this command's)")
	if err := fs.Parse(args); err != nil || fs.NArg() > 1 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	dir := "."
	if fs.NArg() == 1 {
		dir = fs.Arg(0)
	}
	f, err := backbar.LoadDir(dir)
	if err != nil {
		fmt.Fprintln(stderr, "circuit label:", err)
		return 2
	}
	l, err := f.Label()
	if err != nil {
		fmt.Fprintln(stderr, "circuit label:", err)
		return 2
	}
	if !*predicate {
		fmt.Fprintf(stdout, "%s\n", l)
		return 0
	}
	v := *version
	if v == "" {
		v = ownVersion()
	}
	b, err := json.Marshal(backbar.NewPredicate(l, v))
	if err != nil {
		fmt.Fprintln(stderr, "circuit label:", err)
		return 2
	}
	fmt.Fprintf(stdout, "%s\n", b)
	return 0
}

// ownVersion is the module version this command was built from, as
// go run github.com/backbar-dev/circuit/cmd/circuit@v0.35.0 records it.
func ownVersion() string {
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
		return bi.Main.Version
	}
	return "(devel)"
}
