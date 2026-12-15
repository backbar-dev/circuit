package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBadFixturesAllFlagged(t *testing.T) {
	fs, err := lint("testdata/bad")
	if err != nil {
		t.Fatal(err)
	}
	count := map[string]int{}
	for _, f := range fs {
		count[f.rule]++
	}
	want := map[string]int{"egress": 12, "exec": 3, "csp": 7, "htmx": 1, "alpine": 1, "escaping": 2, "cookie": 7, "sql": 12}
	for rule, n := range want {
		if count[rule] != n {
			t.Errorf("rule %s: %d findings, want %d (all: %v)", rule, count[rule], n, fs)
		}
	}
}

func TestGoodFixturesClean(t *testing.T) {
	fs, err := lint("testdata/good")
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) != 0 {
		t.Fatalf("false positives: %v", fs)
	}
}

func TestTestFilesAreExempt(t *testing.T) {
	dir := t.TempDir()
	src := "package x\n\nimport \"net/http\"\n\nvar c = &http.Client{}\n"
	if err := os.WriteFile(filepath.Join(dir, "x_test.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	fs, err := lint(dir)
	if err != nil || len(fs) != 0 {
		t.Fatalf("a test file was flagged: %v %v", fs, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "x.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if fs, _ := lint(dir); len(fs) != 1 {
		t.Fatalf("the same code outside a test was not flagged: %v", fs)
	}
}

// The sql rule is for apps: the kit's own packages open and inspect the
// database, and an app's code is still checked.
func TestSQLRuleSparesTheKitItself(t *testing.T) {
	src := "package x\n\nvar q = `SELECT name FROM pragma_table_info(?)`\n"
	for mod, want := range map[string]int{kitModule: 0, "example.org/club": 1} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module "+mod+"\n\ngo 1.25\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "x.go"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		fs, err := lint(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(fs) != want {
			t.Errorf("module %s: %d findings, want %d: %v", mod, len(fs), want, fs)
		}
	}
}

// must returns the findings of a check, failing the test on a walk error.
func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// An inline script is refused with or without a nonce, unless the app's
// backbar.yaml sets browser.inline_scripts (revision 11, addendum 1).
func TestInlineScriptsFollowBackbarYAML(t *testing.T) {
	page := "<script nonce=\"{{.Nonce}}\">x()</script>\n<script src=\"/static/a.js\"></script>\n"
	for _, allow := range []bool{false, true} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "page.html"), []byte(page), 0o600); err != nil {
			t.Fatal(err)
		}
		y := "backbar: 1\nname: notes\ntitle: Notes\n" +
			"site: { subdomain: notes, port: 8080, health: { command: [CMD, /app, -healthcheck] } }\n" +
			"data: { class: none }\nroutes:\n  - { path: /**, methods: [GET], who: user }\n"
		if allow {
			y += "browser: { inline_scripts: true }\n"
		}
		if err := os.WriteFile(filepath.Join(dir, "backbar.yaml"), []byte(y), 0o600); err != nil {
			t.Fatal(err)
		}
		fs, err := lint(dir)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, f := range fs {
			if f.rule == "csp" {
				n++
			}
		}
		if want := map[bool]int{false: 1, true: 0}[allow]; n != want {
			t.Errorf("inline_scripts %v: %d csp findings, want %d: %v", allow, n, want, fs)
		}
	}
}

// Each form the review found passing the old checks is caught, and the
// forms a browser treats as harmless are not (revision 12, A2.5).
func TestMarkupBypassesAreCaught(t *testing.T) {
	for src, want := range map[string]string{
		`<script data-a=" src=y">x()</script>`:                         "csp",
		`<script{{if .X}} src="a"{{end}}>x()</script>`:                 "csp",
		`<SCRIPT type=module>x()</SCRIPT>`:                             "csp",
		`<img/onerror=x()>`:                                            "csp",
		`<svg/onload=x()>`:                                             "csp",
		`<a href="java&#115;cript:x()">a</a>`:                          "csp",
		`<a href="&#106;avascript:x()">a</a>`:                          "csp",
		"<a href=\"java\tscript:x()\">a</a>":                           "csp",
		`<a href="  JavaScript:x()">a</a>`:                             "csp",
		`<object data="javascript:x()"></object>`:                      "csp",
		`<button formaction="javascript:x()">b</button>`:               "csp",
		`<meta http-equiv=refresh content="0; url=javascript:x()">`:    "csp",
		`<meta http-equiv="Refresh" content="0;URL='javascript:x()'">`: "csp",
		`<div hx-on-click="x()"></div>`:                                "htmx",
		`<div X-HTML="body"></div>`:                                    "alpine",
		`<link rel=stylesheet href="//cdn.example.org/a.css">`:         "csp",
		`<script src="{{asset "js/app.js"}}"></script>`:                "",
		`<script type="application/json">{"a":1}</script>`:             "",
		`<a href="/notes?q={{.Q}}">n</a>`:                              "",
		`<meta http-equiv=refresh content="5; url=/notes">`:            "",
		`<p>Write javascript: in the box</p>`:                          "",
	} {
		fs := lintTemplate("t.html", src, false)
		got := ""
		if len(fs) > 0 {
			got = fs[0].rule
		}
		if got != want || len(fs) > 1 {
			t.Errorf("%s: findings %v, want rule %q once", src, fs, want)
		}
	}
}

// Markup is read from every template extension and from Go strings that
// hold a tag, but not from a message that only names a tag.
func TestMarkupIsReadWherever(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"a.gohtml": "<script>x()</script>\n",
		"b.htm":    "<img/onerror=x()>\n",
		"c.svg":    "<svg/onload=x()></svg>\n",
		"d.go":     "package d\n\nconst page = `<a href=\"javascript:x()\">a</a>`\n\nconst msg = \"<style> block; move the rules to app.css\"\n",
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fs, err := lint(dir)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, f := range fs {
		if f.rule == "csp" {
			seen[strings.SplitN(f.pos, ":", 2)[0]] = true
		}
	}
	for _, name := range []string{"a.gohtml", "b.htm", "c.svg", "d.go"} {
		if !seen[name] {
			t.Errorf("%s: no csp finding (all: %v)", name, fs)
		}
	}
	if len(fs) != 4 {
		t.Errorf("want exactly four findings, got %v", fs)
	}
}
