package main

import (
	"os"
	"path/filepath"
	"testing"
)

// cmd/server serves the kit's router itself: a ServeMux, a net/http
// wrapper, or any handler but the router given to a server is refused,
// except in a file behind the dev, perf or kittest tag; and net/http is
// never dot-imported.
func TestServerMuxRefused(t *testing.T) {
	for name, c := range map[string]struct {
		file, src string
		refused   bool
	}{
		"a ServeMux around the router":    {"cmd/server/main.go", "package main\n\nimport \"net/http\"\n\nfunc serve(h http.Handler) { mux := http.NewServeMux(); mux.Handle(\"/\", h); _ = http.ListenAndServe(\":8080\", mux) }\n", true},
		"StripPrefix":                     {"cmd/server/main.go", "package main\n\nimport \"net/http\"\n\nfunc serve(h http.Handler) { _ = http.ListenAndServe(\":8080\", http.StripPrefix(\"/app\", h)) }\n", true},
		"the default mux":                 {"cmd/server/main.go", "package main\n\nimport \"net/http\"\n\nfunc serve(h http.Handler) { http.Handle(\"/\", h) }\n", true},
		"the router itself":               {"cmd/server/main.go", "package main\n\nimport (\n\t\"net/http\"\n\n\t\"github.com/backbar-dev/circuit/router\"\n)\n\nfunc serve() { _ = http.ListenAndServe(\":8080\", router.New(router.Options{})) }\n", false},
		"a parameter of unknown origin":   {"cmd/server/main.go", "package main\n\nimport \"net/http\"\n\nfunc serve(h http.Handler) { _ = http.ListenAndServe(\":8080\", h) }\n", true},
		"a profiler built with a tag":     {"cmd/server/pprof_perf.go", "//go:build perf\n\npackage main\n\nimport \"net/http\"\n\nfunc init() { _ = http.NewServeMux() }\n", false},
		"a HandlerFunc around the router": {"cmd/server/main.go", "package main\n\nimport (\n\t\"net/http\"\n\n\t\"github.com/backbar-dev/circuit/router\"\n)\n\nfunc serve() { rt := router.New(router.Options{}); _ = http.ListenAndServe(\":8080\", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { rt.ServeHTTP(w, r) })) }\n", true},
		"a server with the router":        {"cmd/server/main.go", "package main\n\nimport (\n\t\"net/http\"\n\n\t\"github.com/backbar-dev/circuit/router\"\n)\n\nfunc serve() { rt := router.New(router.Options{}); s := &http.Server{Addr: \":8080\", Handler: rt}; _ = s.ListenAndServe() }\n", false},
		"a server with Routes()":          {"cmd/server/main.go", "package main\n\nimport \"net/http\"\n\ntype app struct{}\n\nfunc (app) Routes() http.Handler { return nil }\n\nfunc serve(a app) { _ = http.ListenAndServe(\":8080\", a.Routes()) }\n", false},
		"a server with no handler":        {"cmd/server/main.go", "package main\n\nimport \"net/http\"\n\nfunc serve() { s := &http.Server{Addr: \":8080\"}; _ = s.ListenAndServe() }\n", true},
		"nil, the default mux":            {"cmd/server/main.go", "package main\n\nimport \"net/http\"\n\nfunc serve() { _ = http.ListenAndServe(\":8080\", nil) }\n", true},
		"a Handler set later":             {"cmd/server/main.go", "package main\n\nimport \"net/http\"\n\nfunc serve(h http.Handler) { s := &http.Server{Addr: \":8080\"}; s.Handler = h; _ = s.ListenAndServe() }\n", true},
		"a variable reassigned":           {"cmd/server/main.go", "package main\n\nimport (\n\t\"net/http\"\n\n\t\"github.com/backbar-dev/circuit/router\"\n)\n\nfunc serve(h http.Handler) { var rt http.Handler = router.New(router.Options{}); rt = h; _ = http.ListenAndServe(\":8080\", rt) }\n", true},
		"a dot import anywhere":           {"internal/web/web.go", "package web\n\nimport . \"net/http\"\n\nvar _ = NewServeMux\n", true},
		"a file behind another tag":       {"cmd/server/prod.go", "//go:build prod\n\npackage main\n\nimport \"net/http\"\n\nfunc init() { _ = http.NewServeMux() }\n", true},
		"a file behind !perf":             {"cmd/server/notperf.go", "//go:build !perf\n\npackage main\n\nimport \"net/http\"\n\nfunc init() { _ = http.NewServeMux() }\n", true},
		"a file for the dev build":        {"cmd/server/dev.go", "//go:build dev\n\npackage main\n\nimport \"net/http\"\n\nfunc init() { _ = http.NewServeMux() }\n", false},
		"a ServeMux elsewhere":            {"internal/tool/tool.go", "package tool\n\nimport \"net/http\"\n\nvar _ = http.NewServeMux()\n", false},
	} {
		root := t.TempDir()
		p := filepath.Join(root, c.file)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(c.src), 0o644); err != nil {
			t.Fatal(err)
		}
		fs, err := lint(root)
		if err != nil {
			t.Fatal(err)
		}
		got := false
		for _, f := range fs {
			if f.rule == "router" {
				got = true
			}
		}
		if got != c.refused {
			t.Errorf("%s: refused %v, want %v: %v", name, got, c.refused, fs)
		}
	}
}
