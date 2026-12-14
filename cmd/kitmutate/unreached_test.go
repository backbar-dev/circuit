package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A table no code reads or changes, and on which every operation run was
// unused, is unused as a whole; a table the app's code reads stays MISSED,
// with the place that reads it.
func TestMutationTableNoCodeReaches(t *testing.T) {
	e2e(t)
	var out bytes.Buffer
	res, err := mutate(options{dir: "../..", manifest: "cmd/kitmutate/testdata/unreached/app.yaml", pkg: "./cmd/kitmutate/testdata/unreached/", ops: true}, &out)
	t.Log("\n" + out.String())
	if err != nil {
		t.Fatal(err)
	}
	got := outcomes(res)
	if got["legacy"] != unused {
		t.Errorf("legacy, which no code reaches, was %v, want unused", got["legacy"])
	}
	if got["archived"] != missed {
		t.Errorf("archived, which the app's code reads, was %v, want MISSED", got["archived"])
	}
	for _, r := range res {
		if r.table == "archived" && r.op == "" && !strings.Contains(r.message, "archive.go:13") {
			t.Errorf("the archived run does not name the code that reads it: %s", r.message)
		}
	}
}

func TestNamesTable(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("app.go", "package app\n\n// notes FROM notes in a comment is not code.\nconst route = \"/admin/requests/{id}/notes\"\nconst label = \"internal_notes\"\n")
	write("app_test.go", "package app\n\nconst q = \"SELECT * FROM notes\"\n")
	write("testdata/x.go", "package x\n\nconst q = \"SELECT * FROM notes\"\n")
	write("migrations/0001.sql", "CREATE TABLE notes (id INTEGER PRIMARY KEY);\nCREATE INDEX notes_id ON notes(id);\n")
	write("nested/go.mod", "module nested\n")
	write("nested/n.go", "package n\n\nconst q = \"SELECT * FROM notes\"\n")
	if where, err := namesTable(dir, "notes"); err != nil || len(where) != 0 {
		t.Fatalf("names found where no code queries the table: %v, %v", where, err)
	}
	for name, body := range map[string]string{
		"a.go":  "package app\n\nconst q = `SELECT body\n\tFROM notes WHERE id = ?`\n",
		"b.go":  "package app\n\nvar t = own.Check(ctx, \"notes\", id, ownership.Read)\n",
		"c.go":  "package app\n\nconst q = \"DELETE FROM main.\\\"notes\\\" WHERE 1\"\n",
		"d.go":  "package app\n\nconst q = \"SELECT x FROM \" + \"notes WHERE 1\"\n",
		"e.go":  "package app\n\nconst q = \"update NOTES set x = 1\"\n",
		"f.sql": "CREATE TRIGGER t AFTER INSERT ON other BEGIN INSERT INTO copy SELECT * FROM notes; END;\n",
		// The review's cases (14 December): each reads notes, and each was
		// missed by the keyword patterns alone.
		"g.go":  "package app\n\nconst q = \"SELECT n.body FROM requests r, notes n WHERE n.rid = r.id\"\n",
		"h.sql": "SELECT body\nFROM\n  notes\nWHERE id = 1;\n",
		"i.go":  "package app\n\nconst q = `SELECT * FROM \"main\".\"notes\"`\n",
		"j.go":  "package app\n\nconst q = \"SELECT * FROM (notes) WHERE 1\"\n",
		"k.go":  "package app\n\nconst q = \"UPDATE OR IGNORE notes SET x = 1\"\n",
		"l.go":  "package app\n\nconst q = \"SELECT * FROM 'notes'\"\n",
		"m.sql": "CREATE VIEW v AS\n  SELECT body FROM other, notes;\n",
	} {
		t.Run(name, func(t *testing.T) {
			sub := filepath.Join(dir, "case-"+strings.TrimSuffix(name, filepath.Ext(name)))
			if err := os.MkdirAll(sub, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(sub, name), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			where, err := namesTable(dir, "notes")
			if err != nil || len(where) != 1 || !strings.HasPrefix(where[0], "case-") {
				t.Errorf("want one place in %s, got %v, %v", name, where, err)
			}
			os.RemoveAll(sub)
		})
	}
}

// The decision waits for every operation run, and any run that was not
// unused keeps the table MISSED.
func TestUnreachedDecision(t *testing.T) {
	dir := t.TempDir()
	base := result{mutation: mutation{table: "notes"}, outcome: missed, message: "no test reached"}
	ops := []string{"notes read", "notes edit"}
	r := base
	if ok, _ := unreached(&r, ops, map[string]result{"notes read": {outcome: unused}}, dir); ok {
		t.Error("decided before every operation run was known")
	}
	r = base
	if ok, _ := unreached(&r, ops, map[string]result{"notes read": {outcome: unused}, "notes edit": {outcome: guarded}}, dir); !ok || r.outcome != missed {
		t.Errorf("a guarded operation run gave %v", r.outcome)
	}
	r = base
	if ok, _ := unreached(&r, nil, nil, dir); !ok || r.outcome != missed {
		t.Errorf("a table with no operation runs gave %v", r.outcome)
	}
	r = base
	if ok, _ := unreached(&r, ops, map[string]result{"notes read": {outcome: unused}, "notes edit": {outcome: unused}}, dir); !ok || r.outcome != unused {
		t.Errorf("a table no code reaches gave %v", r.outcome)
	}
}

// TestSourceRoot: the search covers the package kitmutate tests, which for
// ./... is the app's whole directory, not the manifest's folder.
func TestSourceRoot(t *testing.T) {
	for _, c := range []struct{ dir, pkg, want string }{
		{".", "./...", "."},
		{"/app", "./...", "/app"},
		{"/app", "", "/app"},
		{"../..", "./cmd/kitmutate/testdata/unreached/", filepath.FromSlash("../../cmd/kitmutate/testdata/unreached")},
		{"/app", "./internal/...", filepath.FromSlash("/app/internal")},
	} {
		if got := sourceRoot(c.dir, c.pkg); got != c.want {
			t.Errorf("sourceRoot(%q, %q) = %q, want %q", c.dir, c.pkg, got, c.want)
		}
	}
}
