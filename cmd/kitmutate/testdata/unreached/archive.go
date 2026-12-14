// Package unreached is kitmutate's test app with a table no code reaches,
// and one only code that no test runs reaches.
package unreached

import (
	"context"
	"database/sql"
)

// Archived reads the archived records without a check, and no test calls
// it, so kitmutate must not call the archived table unused.
func Archived(ctx context.Context, db *sql.DB) (*sql.Rows, error) {
	return db.QueryContext(ctx, `SELECT body FROM archived`)
}
