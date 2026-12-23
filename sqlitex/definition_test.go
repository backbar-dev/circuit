package sqlitex

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
	"testing/fstest"
)

func TestDefinition(t *testing.T) {
	ctx := t.Context()
	const migration = `CREATE TABLE requests (
		id INTEGER PRIMARY KEY, reference TEXT NOT NULL UNIQUE, title TEXT NOT NULL,
		status TEXT NOT NULL, category TEXT NOT NULL);`
	allowed := []AllowedValues{
		{Table: "requests", Column: "status", Values: []string{"submitted", "closed"}},
		{Table: "requests", Column: "category", Values: []string{"equipment", "facilities"}},
	}
	insert := `INSERT INTO requests (reference, title, status, category) VALUES (?, ?, ?, ?)`
	open := func(t *testing.T, path string) *sql.DB {
		t.Helper()
		db, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	exec := func(t *testing.T, db *sql.DB, statement string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, statement, args...); err != nil {
			t.Fatal(err)
		}
	}
	describe := func(t *testing.T, path, source string, sets []AllowedValues, statements ...string) (Definition, []byte) {
		t.Helper()
		db := open(t, filepath.Join(t.TempDir(), path))
		migrations := fstest.MapFS{"0001_requests.sql": {Data: []byte(source)}}
		if err := Migrate(ctx, db, migrations); err != nil {
			t.Fatal(err)
		}
		for _, statement := range statements {
			exec(t, db, statement)
		}
		def, err := Describe(ctx, db, migrations, sets)
		if err != nil {
			t.Fatal(err)
		}
		data, err := def.JSON()
		if err != nil {
			t.Fatal(err)
		}
		return def, data
	}

	original, saved := describe(t, "original.db", migration, allowed)
	reordered := []AllowedValues{allowed[1], {Table: "requests", Column: "status", Values: []string{"closed", "submitted"}}}
	_, equal := describe(t, "different.db", migration, reordered,
		`INSERT INTO requests (reference, title, status, category) VALUES ('SB-307', 'Seized trolley wheel', 'submitted', 'equipment')`,
		`UPDATE kit_migrations SET applied_at = '2000-01-01T00:00:00Z'`)
	if !bytes.Equal(saved, equal) {
		t.Fatal("database path, rows, migration time or allowed-value order changed the definition")
	}
	edited, changed := describe(t, "edited.db", migration+"\n-- Same schema", allowed)
	if !slices.Equal(original.Schema, edited.Schema) || bytes.Equal(saved, changed) {
		t.Fatal("migration edit must change JSON while leaving schema unchanged")
	}
	for _, tc := range []struct{ name, ddl string }{
		{"index", "CREATE INDEX requests_status ON requests(status)"},
		{"trigger", `CREATE TRIGGER requests_title BEFORE INSERT ON requests
			WHEN trim(NEW.title) = '' BEGIN SELECT RAISE(ABORT, 'title required'); END`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, changed := describe(t, tc.name+".db", migration, allowed, tc.ddl)
			if bytes.Equal(saved, changed) {
				t.Fatal("additional schema object did not change JSON")
			}
		})
	}
	newValues := []AllowedValues{{Table: "requests", Column: "status", Values: []string{"submitted", "resolved"}}, allowed[1]}
	_, changed = describe(t, "statuses.db", migration, newValues)
	if bytes.Equal(saved, changed) {
		t.Fatal("changed allowed statuses did not change JSON")
	}

	var old Definition
	if err := json.Unmarshal(saved, &old); err != nil {
		t.Fatal(err)
	}
	db := open(t, filepath.Join(t.TempDir(), "restored.db"))
	for _, statement := range old.Schema {
		exec(t, db, statement)
	}
	exec(t, db, insert, "SB-307", "Seized trolley wheel", "submitted", "equipment")
	var title string
	if err := db.QueryRowContext(ctx, "SELECT title FROM requests WHERE reference = ?", "SB-307").Scan(&title); err != nil || title != "Seized trolley wheel" {
		t.Fatalf("read restored schema: title = %q, error = %v", title, err)
	}
	if err := CheckValues(ctx, db, old.Allowed); err != nil {
		t.Fatal(err)
	}
	exec(t, db, "UPDATE requests SET status = 'resolved' WHERE reference = ?", "SB-307")
	if err := CheckValues(ctx, db, old.Allowed); err == nil {
		t.Fatal("old definition accepted a status introduced later")
	}
}
