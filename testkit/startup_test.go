package testkit

import (
	"path/filepath"
	"reflect"
	"testing"
	"testing/fstest"

	"github.com/backbar-dev/circuit/jobs"
	"github.com/backbar-dev/circuit/lease"
	"github.com/backbar-dev/circuit/schedule"
	"github.com/backbar-dev/circuit/sqlitex"
	"github.com/backbar-dev/circuit/webhook"
)

// A constructor can rewrite rows without changing any CREATE statement.
// Exercise the same constructors on an already populated database.
func TestReopeningKeepsStoredRows(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "app.db")
	migrations := fstest.MapFS{"0001_notes.sql": {Data: []byte("CREATE TABLE notes (body TEXT NOT NULL)")}}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	read := func(seed bool) (map[string]*tableState, string) {
		t.Helper()
		db, err := sqlitex.Open(path)
		check(err)
		defer func() { check(db.Close()) }()
		check(sqlitex.Migrate(ctx, db, migrations))
		q, err := jobs.New(ctx, db, jobs.Options{})
		check(err)
		_, err = lease.New(ctx, db, "worker", lease.Options{})
		check(err)
		_, err = schedule.New(ctx, db, q, nil)
		check(err)
		_, err = webhook.NewSQLiteReplay(ctx, db)
		check(err)
		if seed {
			_, _, err = q.Enqueue(ctx, "digest", []byte(`{"issue":37}`))
			check(err)
			check(generateRows(ctx, db, 1))
		}
		tables, err := snapshotTables(ctx, db)
		check(err)
		for name, table := range tables {
			check(table.readErr)
			if table.rows == 0 {
				t.Fatalf("no row in %s", name)
			}
		}
		// The ordinary migration comparison excludes Circuit's own ledger.
		var ledger string
		check(db.QueryRowContext(ctx, `SELECT json_group_array(json_array(name, sha256, applied_at) ORDER BY name)
			FROM kit_migrations`).Scan(&ledger))
		return tables, ledger
	}
	before, ledger := read(true)
	after, reopened := read(false)
	if ledger != reopened || !reflect.DeepEqual(before, after) {
		t.Fatal("opening the same release twice changed stored rows")
	}
}
