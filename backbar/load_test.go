package backbar

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An app whose root holds backbar.yaml alone loads from it, and one with
// app.yaml alone loads from that.
func TestLoadManifest(t *testing.T) {
	const bb = "backbar: 1\nname: notes\ntitle: Notes\nsite: { health: { command: [CMD, /app, -healthcheck] } }\ndata: { class: none }\nroutes:\n  - { path: /, methods: [GET], who: user }\n"
	const app = "name: legacy\ntitle: Legacy\nsubdomain: legacy\ndata_class: none\n"
	for name, c := range map[string]struct {
		files      map[string]string
		file, want string
	}{
		"backbar.yaml alone": {map[string]string{"backbar.yaml": bb}, "backbar.yaml", "notes"},
		"app.yaml alone":     {map[string]string{"app.yaml": app}, "app.yaml", "legacy"},
	} {
		dir := t.TempDir()
		for f, body := range c.files {
			if err := os.WriteFile(filepath.Join(dir, f), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		m, file, err := LoadManifest(dir)
		if err != nil || file != c.file || m.Name != c.want {
			t.Errorf("%s: %v, %s, %v", name, m, file, err)
			continue
		}
		if !HasDeclaration(dir) {
			t.Errorf("%s: no declaration found", name)
		}
		if file == "backbar.yaml" && (m.SiteHost() != "notes.{$DOMAIN}" || m.Port != 8080) {
			t.Errorf("%s: host %s, port %d", name, m.SiteHost(), m.Port)
		}
	}
	if HasDeclaration(t.TempDir()) {
		t.Error("an empty directory has a declaration")
	}
}

// The review's reproduction of H1: a root that holds both files was read
// from backbar.yaml, and app.yaml was ignored without a word. Both files
// together are refused, with a message that names both and says to remove
// app.yaml.
func TestBothDeclarationsRefused(t *testing.T) {
	const bb = "backbar: 1\nname: notes\ntitle: Notes\nsite: { health: { command: [CMD, /app, -healthcheck] } }\ndata: { class: none }\nroutes:\n  - { path: /, methods: [GET], who: user }\n"
	const app = "name: legacy\ntitle: Legacy\nsubdomain: legacy\ndata_class: none\n"
	dir := t.TempDir()
	for f, body := range map[string]string{"backbar.yaml": bb, "app.yaml": app} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, err := range map[string]error{
		"ManifestFile": func() error { _, err := ManifestFile(dir); return err }(),
		"LoadManifest": func() error { _, _, err := LoadManifest(dir); return err }(),
	} {
		if err == nil || !strings.Contains(err.Error(), "both backbar.yaml and app.yaml") || !strings.Contains(err.Error(), "remove app.yaml") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
