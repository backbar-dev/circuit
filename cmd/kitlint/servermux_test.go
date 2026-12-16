package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cmd/server serves the kit's router itself: a ServeMux or a net/http
// wrapper there is refused, except in a file the ordinary build leaves out.
func TestServerMuxRefused(t *testing.T) {
	for name, c := range map[string]struct {
		file, src string
		refused   bool
	}{
		"a ServeMux around the router": {"cmd/server/main.go", "package main\n\nimport \"net/http\"\n\nfunc serve(h http.Handler) { mux := http.NewServeMux(); mux.Handle(\"/\", h); _ = http.ListenAndServe(\":8080\", mux) }\n", true},
		"StripPrefix":                  {"cmd/server/main.go", "package main\n\nimport \"net/http\"\n\nfunc serve(h http.Handler) { _ = http.ListenAndServe(\":8080\", http.StripPrefix(\"/app\", h)) }\n", true},
		"the default mux":              {"cmd/server/main.go", "package main\n\nimport \"net/http\"\n\nfunc serve(h http.Handler) { http.Handle(\"/\", h) }\n", true},
		"the router itself":            {"cmd/server/main.go", "package main\n\nimport \"net/http\"\n\nfunc serve(h http.Handler) { _ = http.ListenAndServe(\":8080\", h) }\n", false},
		"a profiler built with a tag":  {"cmd/server/pprof_perf.go", "//go:build perf\n\npackage main\n\nimport \"net/http\"\n\nfunc init() { _ = http.NewServeMux() }\n", false},
		"a ServeMux elsewhere":         {"internal/tool/tool.go", "package tool\n\nimport \"net/http\"\n\nvar _ = http.NewServeMux()\n", false},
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
			if f.rule == "router" && strings.Contains(f.msg, "circuit routes -check") {
				got = true
			}
		}
		if got != c.refused {
			t.Errorf("%s: refused %v, want %v: %v", name, got, c.refused, fs)
		}
	}
}
