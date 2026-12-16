package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// healthWarning returns kitlint's health warning for root, or "".
func healthWarning(t *testing.T, root string) string {
	t.Helper()
	_, warnings, err := lintAll(root, options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range warnings {
		if w.rule == "health" {
			return w.pos + ": " + w.msg
		}
	}
	return ""
}

// A health app that backbar.yaml declares has no health_attestation key,
// so kitlint names the default attestation file, as the app itself does.
func TestHealthWarningNamesTheAttestation(t *testing.T) {
	root := t.TempDir()
	body := "backbar: 1\nname: rota\ntitle: Rota\nsite: { health: { command: [CMD, /app, -healthcheck] } }\ndata: { class: health }\nroutes:\n  - { path: /, methods: [GET], who: user }\n"
	if err := os.WriteFile(filepath.Join(root, "backbar.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got := healthWarning(t, root)
	want := "backbar.yaml: this app holds health information and compliance/health-attestation.md does not exist"
	if !strings.HasPrefix(got, want) {
		t.Fatalf("got %q, want it to begin %q", got, want)
	}
	if err := os.MkdirAll(filepath.Join(root, "compliance"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "compliance", "health-attestation.md"), []byte("recorded\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := healthWarning(t, root); got != "" {
		t.Fatalf("the attestation exists, but kitlint warns %q", got)
	}
}
