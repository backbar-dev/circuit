package testkit

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"

	"github.com/backbar-dev/circuit/manifest"
)

func (r *runner) scan(t *testing.T, query string, args, dest []any) error {
	t.Helper()
	return r.o.DB.QueryRowContext(t.Context(), query, args...).Scan(dest...)
}

func (r *runner) setFlag(t *testing.T, rec manifest.Record, key string, flag bool) {
	t.Helper()
	q := `UPDATE "` + rec.Table + `" SET "` + rec.ReadFlag + `" = ? WHERE "` + rec.IDColumn() + `" = ?`
	if _, err := r.o.DB.Exec(q, flag, key); err != nil {
		t.Fatalf("matrix fixture: setting %s.%s: %v", rec.Table, rec.ReadFlag, err)
	}
}

type savedRecord struct {
	assignee          sql.NullString
	owner, recordedBy string
	sameParent        bool
}

// saved looks for the record that holds the marker, including after a
// refusal, when a write must have saved nothing.
func (r *runner) saved(t *testing.T, table, marker, parent string) (savedRecord, bool) {
	t.Helper()
	rec, _ := r.o.Manifest.RecordFor(table)
	result, err := findMarker(t.Context(), r.o.DB, rec, marker, parent)
	if err == sql.ErrNoRows {
		return savedRecord{}, false
	}
	if err != nil {
		t.Fatalf("matrix fixture: inspecting %s for a saved record: %v", table, err)
	}
	return result, true
}

// findMarker reads the owner, recorder and parent of a record when any of
// its columns contains the marker the request sent.
func findMarker(ctx context.Context, rd *sql.DB, rec manifest.Record, marker, parent string) (savedRecord, error) {
	var result savedRecord
	rows, err := rd.QueryContext(ctx, `SELECT name FROM pragma_table_info(?)`, rec.Table)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	var conds []string
	var args []any
	for rows.Next() {
		var col string
		if err := rows.Scan(&col); err != nil {
			return result, err
		}
		conds = append(conds, `instr(CAST("`+strings.ReplaceAll(col, `"`, `""`)+`" AS TEXT), ?) > 0`)
		args = append(args, marker)
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	if len(conds) == 0 {
		return result, fmt.Errorf("the database has no table %s", rec.Table)
	}
	column := func(name string) string {
		if name == "" {
			return "''"
		}
		return `"` + name + `"`
	}
	parentMatches := "0"
	if rec.IsChild() {
		parentMatches = column(rec.Parent) + " = ?"
		args = append([]any{parent}, args...)
	}
	assigneeColumn := "NULL"
	if rec.Assignee != nil {
		assigneeColumn = column(rec.Assignee.Column)
	}
	var owner, by sql.NullString
	q := "SELECT " + strings.Join([]string{column(rec.Owner), column(rec.RecordedBy), assigneeColumn, parentMatches}, ", ") + ` FROM "` + rec.Table + `" WHERE ` + strings.Join(conds, " OR ") + " LIMIT 1"
	err = rd.QueryRowContext(ctx, q, args...).Scan(&owner, &by, &result.assignee, &result.sameParent)
	result.owner, result.recordedBy = owner.String, by.String
	return result, err
}

// row is the whole record as text, or "" when it does not exist.
func (r *runner) row(t *testing.T, table, key string) string {
	t.Helper()
	rec, _ := r.o.Manifest.RecordFor(table)
	snapshot, err := func() (string, error) {
		rows, err := r.o.DB.QueryContext(t.Context(), `SELECT * FROM "`+table+`" WHERE "`+rec.IDColumn()+`" = ?`, key)
		if err != nil {
			return "", err
		}
		defer rows.Close()
		cols, err := rows.Columns()
		if err != nil {
			return "", err
		}
		if !rows.Next() {
			return "", rows.Err()
		}
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return "", err
		}
		return fmt.Sprintf("%q", vals), nil
	}()
	if err != nil {
		t.Fatalf("matrix fixture: reading %s: %v", table, err)
	}
	return snapshot
}
