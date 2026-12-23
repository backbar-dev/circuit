package sqlitex_test

import (
	"path/filepath"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/backbar-dev/circuit/sqlitex"
)

func TestDescribeChecksTargetsAgainstEachMigrationPreSchema(t *testing.T) {
	const changeName = "0002_change.sql"
	for _, tc := range []struct {
		name, target, change, later string
		valid                       bool
	}{
		{name: "unknown table", target: "missing.*", change: "SELECT 1;"},
		{name: "unknown column", target: "requests.missing", change: "SELECT 1;"},
		{name: "table introduced later", target: "future.*", change: "SELECT 1;",
			later: "CREATE TABLE future (id INTEGER PRIMARY KEY);"},
		{name: "table dropped by declaration", target: "requests.*", change: "DROP TABLE requests;", valid: true},
		{name: "column dropped by declaration", target: "requests.status",
			change: "ALTER TABLE requests DROP COLUMN status;", valid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			migrations := fstest.MapFS{
				"0001_requests.sql": {Data: []byte("CREATE TABLE requests (id INTEGER PRIMARY KEY, status TEXT);")},
				changeName: {Data: []byte("-- destroys-data: remove old request data\n" +
					"-- changes-data: " + tc.target + "\n" + tc.change)},
			}
			if tc.later != "" {
				migrations["0003_future.sql"] = &fstest.MapFile{Data: []byte(tc.later)}
			}

			db, err := sqlitex.Open(filepath.Join(t.TempDir(), "targets.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if err := sqlitex.Migrate(ctx, db, migrations); err != nil {
				t.Fatalf("apply valid SQL before describing its targets: %v", err)
			}
			def, err := sqlitex.Describe(ctx, db, migrations, nil)
			if !tc.valid {
				if err == nil {
					t.Fatalf("Describe accepted target %q absent before %s", tc.target, changeName)
				}
				return
			}
			if err != nil {
				t.Fatalf("Describe rejected valid target %q: %v", tc.target, err)
			}
			if len(def.Migrations) != 2 || def.Migrations[1].Migration != changeName ||
				!slices.Equal(def.Migrations[1].Targets, []string{tc.target}) {
				t.Fatalf("Describe did not retain target %q: %+v", tc.target, def.Migrations)
			}
		})
	}
}
