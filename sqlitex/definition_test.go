package sqlitex

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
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
	for _, tc := range []struct {
		name, ddl string
		position  int
	}{
		{"app kit table", "CREATE TABLE kit_requests_queue (id INTEGER PRIMARY KEY)", 1},
		{"virtual table", "CREATE VIRTUAL TABLE requests_search USING fts5(title)", 2},
		{"view", "CREATE VIEW requests_inbox AS SELECT title FROM requests", 2},
		{"index", "CREATE INDEX requests_status ON requests(status)", 2},
		{"trigger", `CREATE TRIGGER requests_title BEFORE INSERT ON requests
			WHEN trim(NEW.title) = '' BEGIN SELECT RAISE(ABORT, 'title required'); END`, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			def, changed := describe(t, "object.db", migration, allowed, tc.ddl)
			want := slices.Insert(slices.Clone(original.Schema), tc.position, tc.ddl)
			if !slices.Equal(def.Schema, want) {
				t.Fatalf("schema = %q, want %q", def.Schema, want)
			}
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

func TestDefinitionMigrationLedger(t *testing.T) {
	ctx := t.Context()
	db, err := Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	const first = "0001_requests.sql"
	const second = "0002_status.sql"
	migrations := fstest.MapFS{
		second: {Data: []byte("ALTER TABLE requests ADD COLUMN status TEXT")},
		first:  {Data: []byte("CREATE TABLE requests (id INTEGER PRIMARY KEY)")},
	}
	if err := Migrate(ctx, db, migrations); err != nil {
		t.Fatal(err)
	}
	def, err := Describe(ctx, db, migrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(def.Migrations) != 2 {
		t.Fatalf("migrations = %+v, want two entries", def.Migrations)
	}
	for i, name := range []string{first, second} {
		got := def.Migrations[i]
		wantHash := fmt.Sprintf("%x", sha256.Sum256(migrations[name].Data))
		if got.Migration != name || got.SHA256 != wantHash {
			t.Errorf("migration %d = %+v, want %s with digest %s", i, got, name, wantHash)
		}
	}

	t.Run("edited source", func(t *testing.T) {
		edited := fstest.MapFS{
			first:  migrations[first],
			second: {Data: []byte(string(migrations[second].Data) + "\n-- Changed after application")},
		}
		if err := Applied(ctx, db, edited); err == nil || !strings.Contains(err.Error(), second+" has changed") {
			t.Fatalf("Applied with edited migration = %v", err)
		}
		if _, err := Describe(ctx, db, edited, nil); err == nil || !strings.Contains(err.Error(), second+" has changed") {
			t.Fatalf("Describe with edited migration = %v", err)
		}
	})

	t.Run("extra recorded migration", func(t *testing.T) {
		_, err := db.ExecContext(ctx, `INSERT INTO kit_migrations (name, sha256, applied_at)
			SELECT '0003_extra.sql', sha256, applied_at FROM kit_migrations WHERE name = ?`, second)
		if err != nil {
			t.Fatal(err)
		}
		if err := Applied(ctx, db, migrations); err != nil {
			t.Fatalf("Applied must accept a later migration: %v", err)
		}
		if _, err := Describe(ctx, db, migrations, nil); err == nil || !strings.Contains(err.Error(), "expected a fresh database") {
			t.Fatalf("Describe with an extra ledger entry = %v", err)
		}
	})
}
