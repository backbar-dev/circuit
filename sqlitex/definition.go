package sqlitex

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
)

// Definition describes the data created by a fresh installation. The schema
// statements can build an empty copy for tests. The migration digests also
// distinguish changes to data that leave the final schema unchanged.
type Definition struct {
	Version    int                `json:"version"`
	Schema     []string           `json:"schema"`
	Migrations []MigrationChanges `json:"migrations"`
	Allowed    []AllowedValues    `json:"allowed"`
}

// Describe reads a disposable database after the app has prepared all of
// its persistent tables, including its queues. No row data or clock values
// go into the file. Callers must never use a live user's database here.
func Describe(ctx context.Context, db *sql.DB, migrations fs.FS, allowed []AllowedValues) (Definition, error) {
	d := Definition{Version: 1, Migrations: []MigrationChanges{}}
	if err := Applied(ctx, db, migrations); err != nil {
		return Definition{}, err
	}
	entries, err := fs.ReadDir(migrations, ".")
	if err != nil {
		return Definition{}, err
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		b, err := fs.ReadFile(migrations, e.Name())
		if err != nil {
			return Definition{}, err
		}
		change, err := ParseMigrationChanges(e.Name(), b)
		if err != nil {
			return Definition{}, err
		}
		d.Migrations = append(d.Migrations, change)
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM kit_migrations").Scan(&count); err != nil {
		return Definition{}, err
	}
	if count != len(d.Migrations) {
		return Definition{}, fmt.Errorf("sqlitex: expected a fresh database containing only the app's migrations")
	}
	d.Allowed, err = checkedValues(ctx, db, allowed)
	if err != nil {
		return Definition{}, err
	}
	// Auto-indexes are implicit in their table SQL. SQLite also creates
	// internal tables and shadow tables for virtual modules itself.
	rows, err := db.QueryContext(ctx, `SELECT sql FROM main.sqlite_schema
		WHERE sql IS NOT NULL AND name NOT GLOB 'sqlite_*'
		AND tbl_name NOT IN (SELECT name FROM pragma_table_list WHERE "schema"='main' AND type='shadow')
		ORDER BY CASE type WHEN 'table' THEN 1 WHEN 'view' THEN 2 WHEN 'index' THEN 3 ELSE 4 END, name`)
	if err != nil {
		return Definition{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var ddl string
		if err := rows.Scan(&ddl); err != nil {
			return Definition{}, err
		}
		d.Schema = append(d.Schema, ddl)
	}
	if err := rows.Err(); err != nil {
		return Definition{}, err
	}
	return d, nil
}

// JSON is the exact, readable content of deploy/data.json. Include its
// final newline when computing run.backbar.data.
func (d Definition) JSON() ([]byte, error) {
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// ChangesJSON is the compact run.backbar.data-changes label. Machine
// matches each entry against newly applied rows in kit_migrations.
func (d Definition) ChangesJSON() ([]byte, error) {
	changes := []MigrationChanges{}
	for _, change := range d.Migrations {
		if len(change.Targets) > 0 {
			changes = append(changes, change)
		}
	}
	return json.Marshal(changes)
}
