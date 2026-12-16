package backbar

import (
	"os"
	"path/filepath"
	"testing"
)

// An app whose root holds backbar.yaml alone loads from it; one with
// app.yaml alone loads from that; backbar.yaml is read when both exist.
func TestLoadManifest(t *testing.T) {
	const bb = "backbar: 1\nname: notes\ntitle: Notes\nsite: { subdomain: notes, port: 8080, health: { command: [CMD, /app, -healthcheck] } }\ndata: { class: none }\nroutes:\n  - { path: /, methods: [GET], who: user }\n"
	const app = "name: legacy\ntitle: Legacy\nsubdomain: legacy\ndata_class: none\n"
	for name, c := range map[string]struct {
		files      map[string]string
		file, want string
	}{
		"backbar.yaml alone": {map[string]string{"backbar.yaml": bb}, "backbar.yaml", "notes"},
		"app.yaml alone":     {map[string]string{"app.yaml": app}, "app.yaml", "legacy"},
		"both":               {map[string]string{"backbar.yaml": bb, "app.yaml": app}, "backbar.yaml", "notes"},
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
