package declaration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/backbar-dev/circuit/access"
	"github.com/backbar-dev/circuit/backbar"
	"github.com/backbar-dev/circuit/router"
)

// The same app, declared once in backbar.yaml and once in app.yaml.
const (
	markersBackbarYAML = `backbar: 1
name: handover
title: Theatre handover
site:
  health: { command: [CMD, /app/healthcheck] }
data: { class: personal }
roles:
  - { name: clinician, label: Clinician }
  - { name: oncall, label: On call, card: true }
routes:
  - { path: /, methods: [GET], who: user }
  - { path: /today, methods: [GET], who: oncall, card_page: "Today's list" }
  - { path: /lists/**, methods: [GET, POST], who: clinician }
`
	markersAppYAML = `name: handover
title: Theatre handover
subdomain: handover
data_class: personal
roles:
  - name: clinician
    label: Clinician
  - name: oncall
    label: On call
    card: true
card_pages:
  - path: /today
    label: Today's list
`
)

// markerLines returns the snippet of the app declared in file, as
// declaration.Site describes it, reduced to its role markers.
func markerLines(t *testing.T, file, body string) []string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	m, _, err := backbar.LoadManifest(dir)
	if err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	if m.FromBackbarFile() != (file == "backbar.yaml") {
		t.Fatalf("%s: FromBackbarFile is %v", file, m.FromBackbarFile())
	}
	rt := router.New(router.Options{PublicOrigin: "https://handover.example.org"})
	rt.HandleFunc("GET /{$}", access.Role("user"), ok)
	rt.HandleFunc("GET /today", access.CardRole("oncall"), ok)
	rt.HandleFunc("GET /lists/", access.Role("clinician"), ok)
	rt.HandleFunc("POST /lists/", access.Role("clinician"), ok)
	out, err := rt.Caddy(Site(m))
	if err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	var lines []string
	for _, l := range strings.Split(out, "\n") {
		for _, marker := range []string{"# scaffold-roles:", "# scaffold-card-roles:", "# scaffold-card-pages:"} {
			if strings.HasPrefix(strings.TrimSpace(l), marker) {
				lines = append(lines, strings.TrimSpace(l))
			}
		}
	}
	return lines
}

// An app that backbar.yaml declares carries the same role markers as the
// same app declared in app.yaml, because Machine's released route renderer
// reads the roles from those markers.
func TestBackbarFileKeepsRoleMarkers(t *testing.T) {
	declared := markerLines(t, "backbar.yaml", markersBackbarYAML)
	legacy := markerLines(t, "app.yaml", markersAppYAML)
	want := []string{
		`# scaffold-roles: clinician "Clinician" oncall "On call"`,
		`# scaffold-card-roles: oncall`,
		`# scaffold-card-pages: /today "Today's list"`,
	}
	if strings.Join(legacy, "\n") != strings.Join(want, "\n") {
		t.Fatalf("app.yaml markers:\n%s\nwant:\n%s", strings.Join(legacy, "\n"), strings.Join(want, "\n"))
	}
	if strings.Join(declared, "\n") != strings.Join(legacy, "\n") {
		t.Errorf("backbar.yaml markers:\n%s\napp.yaml markers:\n%s", strings.Join(declared, "\n"), strings.Join(legacy, "\n"))
	}
}
