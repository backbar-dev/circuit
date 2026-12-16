package main

import (
	"io"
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

func TestMutateRefusesBothDeclarations(t *testing.T) {
	for _, manifest := range []string{"", "backbar.yaml", "app.yaml"} {
		_, err := mutate(options{dir: writeBoth(t), manifest: manifest, pkg: "./..."}, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "both backbar.yaml and app.yaml") {
			t.Errorf("-manifest %q: got %v", manifest, err)
		}
	}
}
