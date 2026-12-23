package sqlitex

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/backbar-dev/circuit/internal/sqliteschema"
)

// Definition describes the data created by a fresh installation. Schema
// lists the ordinary DDL in creation order by object type. ShadowSQL records
// changes to module-owned tables separately, since creating the virtual
// table already created those tables. Use the app's constructors to recreate
// installations with custom module state or persistent options.
type Definition struct {
	Version       int                          `json:"version"`
	Schema        []string                     `json:"schema"`
	ShadowSQL     []string                     `json:"shadow_sql,omitempty"`
	Migrations    []MigrationChanges           `json:"migrations"`
	Allowed       []AllowedValues              `json:"allowed"`
	UserVersion   int64                        `json:"user_version,omitempty"`
	ApplicationID int64                        `json:"application_id,omitempty"`
	FTS5          map[string]map[string]string `json:"fts5,omitempty"`
}

// Describe reads a disposable database after the app has prepared all of
// its persistent tables, including its queues. No app rows or clock values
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
	targets := make(map[string][]string)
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
		if len(change.Targets) > 0 {
			targets[change.Migration] = change.Targets
		}
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM kit_migrations").Scan(&count); err != nil {
		return Definition{}, err
	}
	if count != len(d.Migrations) {
		return Definition{}, fmt.Errorf("sqlitex: expected a fresh database containing only the app's migrations")
	}
	if len(targets) > 0 {
		if err := checkTargets(ctx, migrations, targets); err != nil {
			return Definition{}, err
		}
	}
	d.Allowed, err = checkedValues(ctx, db, allowed)
	if err != nil {
		return Definition{}, err
	}
	if err := db.QueryRowContext(ctx, "PRAGMA main.user_version").Scan(&d.UserVersion); err != nil {
		return Definition{}, err
	}
	if err := db.QueryRowContext(ctx, "PRAGMA main.application_id").Scan(&d.ApplicationID); err != nil {
		return Definition{}, err
	}
	shadows, err := sqliteschema.Shadows(ctx, db)
	if err != nil {
		return Definition{}, err
	}
	for name := range shadows {
		if strings.HasSuffix(name, "_config") {
			config, err := ftsConfig(ctx, db, name)
			if err != nil {
				return Definition{}, err
			}
			if d.FTS5 == nil {
				d.FTS5 = make(map[string]map[string]string)
			}
			d.FTS5[name] = config
		}
	}
	// Auto-indexes are implicit in their table SQL.
	rows, err := db.QueryContext(ctx, `SELECT type, name, sql FROM main.sqlite_schema
		WHERE sql IS NOT NULL AND name NOT GLOB 'sqlite_*'
		ORDER BY CASE type WHEN 'table' THEN 1 WHEN 'view' THEN 2 WHEN 'index' THEN 3 ELSE 4 END, name`)
	if err != nil {
		return Definition{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, name, ddl string
		if err := rows.Scan(&kind, &name, &ddl); err != nil {
			return Definition{}, err
		}
		if generated, shadow := shadows[name]; kind == "table" && shadow {
			if generated != ddl {
				d.ShadowSQL = append(d.ShadowSQL, ddl)
			}
			continue
		}
		d.Schema = append(d.Schema, ddl)
	}
	if err := rows.Err(); err != nil {
		return Definition{}, err
	}
	return d, nil
}

// FTS5 stores persistent options separately from the CREATE statement.
// quote preserves the difference between strings, integers and blobs.
func ftsConfig(ctx context.Context, db *sql.DB, name string) (map[string]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT k, quote(v) FROM main."`+strings.ReplaceAll(name, `"`, `""`)+`"`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	config := make(map[string]string)
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, err
		}
		config[key] = value
	}
	return config, rows.Err()
}

// A declared target may have disappeared by the end of the migration.
// Replay only when needed, validating each against its own prior schema.
func checkTargets(ctx context.Context, migrations fs.FS, targets map[string][]string) error {
	scratch, err := sql.Open("sqlite", "file::memory:?_pragma=foreign_keys(1)")
	if err != nil {
		return err
	}
	defer scratch.Close()
	scratch.SetMaxOpenConns(1)
	return migrate(ctx, scratch, migrations, targets)
}

func checkMigrationTargets(ctx context.Context, tx *sql.Tx, targets []string) error {
	tables, err := sqliteschema.Tables(ctx, tx)
	if err != nil {
		return err
	}
	for _, target := range targets {
		table, column, _ := strings.Cut(target, ".")
		exists := slices.Contains(tables, table)
		if exists && column != "*" {
			err := tx.QueryRowContext(ctx, `SELECT EXISTS(
				SELECT 1 FROM pragma_table_xinfo(?, 'main') WHERE name = ? AND hidden <> 1)`, table, column).Scan(&exists)
			if err != nil {
				return err
			}
		}
		if !exists {
			return fmt.Errorf("changes-data target %q does not exist before this migration", target)
		}
	}
	return nil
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
