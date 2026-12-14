// Package planner is a second store with a declaration of its own, as an
// app's planner store embeds its own app.yaml.
package planner

import (
	"context"
	"database/sql"
	_ "embed"

	"github.com/backbar-dev/circuit/manifest"
	"github.com/backbar-dev/circuit/ownership"
)

//go:embed app.yaml
var declaration []byte

// Schema creates the planner's one table.
const Schema = `CREATE TABLE slots (id INTEGER PRIMARY KEY, body TEXT NOT NULL)`

// Store is the planner.
type Store struct {
	DB *sql.DB
	M  *manifest.Manifest
	P  *ownership.Policy
}

// Open builds the planner's policy from its own declaration.
func Open(ctx context.Context, db *sql.DB) (*Store, error) {
	m, err := manifest.Parse(declaration)
	if err != nil {
		return nil, err
	}
	p, err := ownership.New(ctx, db, m)
	if err != nil {
		return nil, err
	}
	return &Store{DB: db, M: m, P: p}, nil
}

// Slots lists the slots the person in ctx may see.
func (s *Store) Slots(ctx context.Context) ([]string, error) {
	sc, err := s.P.Visible(ctx, "slots")
	if err != nil {
		return nil, err
	}
	cond, args, err := sc.Where("slots")
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT body FROM slots WHERE `+cond+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var b string
		if err := rows.Scan(&b); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
