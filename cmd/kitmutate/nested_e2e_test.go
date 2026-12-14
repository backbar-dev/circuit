package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The planner's app.yaml, which the planner package embeds, must be
// mutated as the root manifest is, and -pkg naming only the app's root
// package must not keep the planner's tests out of the run.
func nestedRun(t *testing.T, app string) (map[string]result, string) {
	t.Helper()
	e2e(t)
	var out bytes.Buffer
	res, err := mutate(options{dir: "../..", manifest: "cmd/kitmutate/testdata/" + app + "/app.yaml", pkg: "./cmd/kitmutate/testdata/" + app + "/", ops: true}, &out)
	t.Log("\n" + out.String())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]result{}
	for _, r := range res {
		got[r.mutation.String()] = r
	}
	return got, out.String()
}

// A nested declaration whose check no test would notice going missing is
// MISSED, and the report names the nested file.
func TestMutationNestedDeclarationMissed(t *testing.T) {
	got, out := nestedRun(t, "nestedmissed")
	file := "cmd/kitmutate/testdata/nestedmissed/planner/app.yaml"
	for _, name := range []string{"slots", "slots role", "slots list"} {
		r, ok := got[name+" in "+file]
		if !ok {
			t.Errorf("no run for %s in %s: %v", name, file, got)
			continue
		}
		if r.outcome != missed {
			t.Errorf("%s was %s, want MISSED: %s", r.mutation, r.outcome, r.message)
		}
	}
	if !strings.Contains(out, "MISSED   slots role in "+file+": ") {
		t.Errorf("the report does not name %s against the MISSED role run:\n%s", file, out)
	}
}

// A nested declaration whose check the access matrix in its own package
// catches is caught.
func TestMutationNestedDeclarationCaught(t *testing.T) {
	got, _ := nestedRun(t, "nestedcaught")
	file := "cmd/kitmutate/testdata/nestedcaught/planner/app.yaml"
	for _, name := range []string{"slots", "slots read", "slots role"} {
		r, ok := got[name+" in "+file]
		if !ok {
			t.Errorf("no run for %s in %s: %v", name, file, got)
			continue
		}
		if r.outcome != caught {
			t.Errorf("%s was %s, want caught: %s", r.mutation, r.outcome, r.message)
		}
	}
	for name, r := range got {
		if r.outcome == missed {
			t.Errorf("%s was MISSED: %s", name, r.message)
		}
	}
}

// nestedDeclarations finds an app.yaml only where a Go file beside it names
// it, and never under testdata, a hidden directory or a nested module.
func TestNestedDeclarations(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("app.yaml", "name: root\n")
	write("main.go", "package main // reads app.yaml\n")
	write("internal/store/planner/app.yaml", "name: planner\n")
	write("internal/store/planner/open.go", "package planner\n\n//go:embed app.yaml migrations/*.sql\n")
	write("internal/recipe/app.yaml", "name: recipe\n")
	write("internal/recipe/recipe_test.go", "package recipe\n\nvar _ = \"app.yaml\"\n")
	write("internal/stray/app.yaml", "name: stray\n")
	write("internal/stray/stray.go", "package stray\n")
	write("docs/app.yaml", "name: docs\n")
	write("internal/x/testdata/app.yaml", "name: fixture\n")
	write("internal/x/testdata/x.go", "package x // app.yaml\n")
	write(".hidden/app.yaml", "name: hidden\n")
	write(".hidden/h.go", "package h // app.yaml\n")
	write("tools/go.mod", "module tools\n")
	write("tools/app.yaml", "name: tools\n")
	write("tools/t.go", "package t // app.yaml\n")
	got, err := nestedDeclarations(root, filepath.Join(root, "app.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var rel []string
	for _, p := range got {
		r, _ := filepath.Rel(root, p)
		rel = append(rel, filepath.ToSlash(r))
	}
	want := "internal/recipe/app.yaml internal/store/planner/app.yaml"
	if strings.Join(rel, " ") != want {
		t.Errorf("%v, want %s", rel, want)
	}
}

// A run on a nested declaration names its file; the root manifest's runs
// keep their names.
func TestNestedMutationNames(t *testing.T) {
	root := mutation{table: "drafts", op: "read"}
	nested := mutation{table: "occupancy", op: "role", file: "internal/store/planner/app.yaml"}
	if root.String() != "drafts read" || root.source() != "app.yaml" {
		t.Errorf("%q from %q", root, root.source())
	}
	if nested.String() != "occupancy role in internal/store/planner/app.yaml" || nested.source() != "internal/store/planner/app.yaml" {
		t.Errorf("%q from %q", nested, nested.source())
	}
	// A child's parent runs are the parent's runs from the same file.
	listed := map[string]bool{"comments in x/app.yaml": true, "comments read in x/app.yaml": true}
	got := parentRuns(mutation{table: "replies", op: "list", file: "x/app.yaml"}, "comments:read", listed)
	if strings.Join(got, ",") != "comments in x/app.yaml,comments read in x/app.yaml" {
		t.Errorf("%v", got)
	}
}
