package sqlitex_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/backbar-dev/circuit/sqlitex"
)

func metadataDefinition(t *testing.T) (exec func(string), describe func() (sqlitex.Definition, []byte)) {
	t.Helper()
	db, _ := openDB(t)
	ctx := t.Context()
	migrations := fstest.MapFS{}
	if err := sqlitex.Migrate(ctx, db, migrations); err != nil {
		t.Fatal(err)
	}
	exec = func(statement string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	describe = func() (sqlitex.Definition, []byte) {
		t.Helper()
		d, err := sqlitex.Describe(ctx, db, migrations, nil)
		if err != nil {
			t.Fatal(err)
		}
		data, err := d.JSON()
		if err != nil {
			t.Fatal(err)
		}
		return d, data
	}
	exec("CREATE VIRTUAL TABLE docs USING fts5(body, content='')")
	return exec, describe
}

func TestDefinitionKeepsAppTableNamedLikeFTSShadow(t *testing.T) {
	exec, describe := metadataDefinition(t)
	_, before := describe()

	const table = "CREATE TABLE docs_content (id INTEGER PRIMARY KEY, title TEXT NOT NULL)"
	exec(table)
	withTable, afterTable := describe()
	if !slices.Contains(withTable.Schema, table) || bytes.Equal(before, afterTable) {
		t.Fatalf("app-owned docs_content did not enter the definition: %q", withTable.Schema)
	}

	const index = "CREATE UNIQUE INDEX unique_doc_title ON docs_content(title)"
	exec(index)
	withIndex, afterIndex := describe()
	if !slices.Contains(withIndex.Schema, index) || bytes.Equal(afterTable, afterIndex) {
		t.Fatalf("app-owned docs_content index did not enter the definition: %q", withIndex.Schema)
	}
}

func TestDefinitionTracksSchemaAddedToFTSShadow(t *testing.T) {
	exec, describe := metadataDefinition(t)
	isShadow := func(ddl string) bool {
		return strings.HasPrefix(ddl, "CREATE TABLE ") && strings.Contains(ddl, "docs_data")
	}
	d, before := describe()
	if slices.ContainsFunc(d.Schema, isShadow) {
		t.Fatalf("unchanged FTS shadow table entered the definition: %q", d.Schema)
	}

	for _, ddl := range []string{
		"CREATE INDEX docs_data_app_index ON docs_data(block)",
		"CREATE TRIGGER docs_data_app_trigger AFTER INSERT ON docs_data BEGIN SELECT 1; END",
	} {
		exec(ddl)
		d, after := describe()
		if !slices.Contains(d.Schema, ddl) || slices.ContainsFunc(d.Schema, isShadow) || bytes.Equal(before, after) {
			t.Fatalf("definition did not record only the extra object %q: %q", ddl, d.Schema)
		}
		before = after
	}

	exec("ALTER TABLE docs_data ADD COLUMN app_note TEXT")
	d, after := describe()
	if !slices.ContainsFunc(d.Schema, func(ddl string) bool {
		return isShadow(ddl) && strings.Contains(ddl, "app_note TEXT")
	}) || bytes.Equal(before, after) {
		t.Fatalf("altered FTS shadow table did not enter the definition: %q", d.Schema)
	}

	// Changing the table shape must not hide its persistent options.
	exec("ALTER TABLE docs_config ADD COLUMN app_note TEXT")
	config, _ := describe()
	if len(config.FTS5["docs_config"]) == 0 {
		t.Fatal("altered FTS configuration table lost its options")
	}
}

func TestDefinitionTracksPersistedSQLiteOptions(t *testing.T) {
	for _, tt := range []struct {
		name, statement string
	}{
		{"user_version", "PRAGMA main.user_version = 17"},
		{"application_id", "PRAGMA main.application_id = 1263096912"},
		{"fts5 automerge", "INSERT INTO docs(docs, rank) VALUES ('automerge', 8)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			exec, describe := metadataDefinition(t)
			_, before := describe()
			exec(tt.statement)
			_, after := describe()
			if bytes.Equal(before, after) {
				t.Fatalf("%s did not change the definition", tt.statement)
			}
		})
	}
}

func TestDefinitionIgnoresFTSRows(t *testing.T) {
	exec, describe := metadataDefinition(t)
	_, before := describe()
	exec("INSERT INTO docs(rowid, body) VALUES (1, 'Ramp wheel'), (2, 'Spare trolley')")
	_, after := describe()
	if !bytes.Equal(before, after) {
		t.Fatal("ordinary indexed rows changed the definition")
	}
}
