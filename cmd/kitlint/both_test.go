package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeBoth writes a root holding both backbar.yaml and app.yaml, the
// review's reproduction of H1.
func writeBoth(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"backbar.yaml": "backbar: 1\nname: notes\ntitle: Notes\nsite: { health: { command: [CMD, /app, -healthcheck] } }\ndata: { class: none }\nroutes:\n  - { path: /, methods: [GET], who: user }\n",
		"app.yaml":     "name: notes\ntitle: Notes\nsubdomain: notes\ndata_class: none\n",
	}
	for f, body := range files {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestLintAllRefusesBothDeclarations(t *testing.T) {
	findings, _, err := lintAll(writeBoth(t), options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 1 || !strings.Contains(findings[0].msg, "both backbar.yaml and app.yaml") {
		t.Fatalf("got %v", findings)
	}
}
