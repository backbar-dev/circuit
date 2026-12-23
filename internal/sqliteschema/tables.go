// Package sqliteschema identifies the tables that belong to the app.
package sqliteschema

import (
	"context"
	"database/sql"
	"fmt"
)

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// Shadows returns the tables that SQLite creates for virtual tables. SQLite
// also reports names it recognises as shadows even when the module did not
// make them. For example, a contentless FTS5 table docs leaves docs_content
// available to the app. Recreate just the virtual tables to tell them apart.
func Shadows(ctx context.Context, db queryer) (map[string]bool, error) {
	virtual, err := stringsFrom(ctx, db, `SELECT s.sql FROM main.sqlite_schema AS s
		JOIN pragma_table_list AS t ON t.name = s.name
		WHERE t."schema" = 'main' AND t.type = 'virtual' AND s.type = 'table'
		ORDER BY s.name`)
	if err != nil || len(virtual) == 0 {
		return nil, err
	}
	scratch, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, err
	}
	defer scratch.Close()
	scratch.SetMaxOpenConns(1)
	for _, ddl := range virtual {
		if _, err := scratch.ExecContext(ctx, ddl); err != nil {
			return nil, fmt.Errorf("recreate virtual table: %w", err)
		}
	}
	names, err := stringsFrom(ctx, scratch, `SELECT name FROM pragma_table_list
		WHERE "schema" = 'main' AND type = 'shadow'`)
	if err != nil {
		return nil, err
	}
	shadows := make(map[string]bool, len(names))
	for _, name := range names {
		shadows[name] = true
	}
	return shadows, nil
}

// Tables gives both migration checks the same ordinary tables, in name order.
func Tables(ctx context.Context, db queryer) ([]string, error) {
	shadows, err := Shadows(ctx, db)
	if err != nil {
		return nil, err
	}
	names, err := stringsFrom(ctx, db, `SELECT name FROM pragma_table_list
		WHERE "schema" = 'main' AND type IN ('table', 'shadow')
		  AND name NOT GLOB 'sqlite_*' AND name <> 'kit_migrations'
		ORDER BY name`)
	if err != nil {
		return nil, err
	}
	tables := names[:0]
	for _, name := range names {
		if !shadows[name] {
			tables = append(tables, name)
		}
	}
	return tables, nil
}

func stringsFrom(ctx context.Context, db queryer, query string) ([]string, error) {
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		out = append(out, value)
	}
	return out, rows.Err()
}
