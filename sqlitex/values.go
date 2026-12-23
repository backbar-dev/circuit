package sqlitex

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
)

// AllowedValues declares the finite text values permitted in one column.
type AllowedValues struct {
	Table  string   `json:"table"`
	Column string   `json:"column"`
	Values []string `json:"values"`
}

// CheckValues checks stored values against finite TEXT sets. It does not
// change the database or interpret what an application's values mean.
func CheckValues(ctx context.Context, db *sql.DB, sets []AllowedValues) error {
	_, err := checkedValues(ctx, db, sets)
	return err
}

func checkedValues(ctx context.Context, db *sql.DB, sets []AllowedValues) ([]AllowedValues, error) {
	if db == nil {
		return nil, errors.New("values: database is nil")
	}
	out := make([]AllowedValues, len(sets))
	copy(out, sets)
	if len(out) == 0 {
		return []AllowedValues{}, nil
	}
	seen := make(map[string]struct{}, len(out))
	for i := range out {
		s := &out[i]
		if strings.TrimSpace(s.Table) == "" || strings.TrimSpace(s.Column) == "" {
			return nil, fmt.Errorf("values: set %d needs a table and column", i)
		}
		key := strings.ToLower(s.Table) + "\x00" + strings.ToLower(s.Column)
		if _, ok := seen[key]; ok {
			return nil, fmt.Errorf("values: duplicate table and column in set %d", i)
		}
		seen[key] = struct{}{}
		if len(s.Values) == 0 {
			return nil, fmt.Errorf("values: set %d has no allowed values", i)
		}
		values := append([]string(nil), s.Values...)
		unique := make(map[string]struct{}, len(values))
		for _, value := range values {
			if _, ok := unique[value]; ok {
				return nil, fmt.Errorf("values: set %d has duplicate values", i)
			}
			unique[value] = struct{}{}
		}
		sort.Strings(values)
		s.Values = values
	}
	sort.Slice(out, func(i, j int) bool {
		if !strings.EqualFold(out[i].Table, out[j].Table) {
			return strings.ToLower(out[i].Table) < strings.ToLower(out[j].Table)
		}
		return strings.ToLower(out[i].Column) < strings.ToLower(out[j].Column)
	})

	for _, set := range out {
		if err := checkColumn(ctx, db, set); err != nil {
			return nil, fmt.Errorf("values: %s.%s: %w", set.Table, set.Column, err)
		}
	}
	return out, nil
}

func checkColumn(ctx context.Context, db *sql.DB, set AllowedValues) error {
	var ok bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(
	   SELECT 1 FROM main.sqlite_schema s, pragma_table_info(s.name) c
	   WHERE s.type='table' AND s.name=? COLLATE NOCASE AND c.name=? COLLATE NOCASE
	   AND trim(c.type)='TEXT' COLLATE NOCASE
	)`, set.Table, set.Column).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return errors.New("expected an existing TEXT column")
	}
	ident := func(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }
	col := ident(set.Column)
	// Use byte-for-byte comparison even on columns with NOCASE collation.
	rows, err := db.QueryContext(ctx, "SELECT DISTINCT typeof("+col+"), "+col+" COLLATE BINARY FROM main."+ident(set.Table)+" WHERE "+col+" IS NOT NULL")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var typ, value string
		if err := rows.Scan(&typ, &value); err != nil {
			return err
		}
		if _, ok := slices.BinarySearch(set.Values, value); typ != "text" || !ok {
			return errors.New("stored value outside the declared set")
		}
	}
	return rows.Err()
}
