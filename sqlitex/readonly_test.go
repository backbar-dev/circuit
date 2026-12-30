package sqlitex

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/backbar-dev/circuit/internal/verified"
)

// The refusal holds on a connection the pool kept and on one opened for the
// request, as happens after a query that ran out of time.
func TestReadOnlyContextCannotWriteAndTheNextRequestCan(t *testing.T) {
	for name, idle := range map[string]int{"kept connection": 1, "new connection": 0} {
		t.Run(name, func(t *testing.T) {
			db, err := Open(filepath.Join(t.TempDir(), "app.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			db.SetMaxIdleConns(idle)
			if _, err := db.Exec(`CREATE TABLE t(n INT)`); err != nil {
				t.Fatal(err)
			}
			ctx := verified.MarkReadOnly(context.Background())
			var n int
			for i := 0; i < 2; i++ {
				if _, err := db.ExecContext(ctx, `INSERT INTO t VALUES (1)`); err == nil {
					t.Error("Exec wrote")
				}
				if err := db.QueryRowContext(ctx, `INSERT INTO t VALUES (1) RETURNING n`).Scan(&n); err == nil {
					t.Error("Query wrote")
				}
				if s, err := db.PrepareContext(ctx, `INSERT INTO t VALUES (1)`); err == nil {
					if _, err := s.ExecContext(ctx); err == nil {
						t.Error("a prepared statement wrote")
					}
					s.Close()
				}
				tx, err := db.BeginTx(ctx, nil)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := tx.Exec(`INSERT INTO t VALUES (1)`); err == nil {
					t.Error("a transaction wrote")
				}
				if err := tx.QueryRow(`SELECT count(*) FROM t`).Scan(&n); err != nil || n != i {
					t.Errorf("a transaction read %d, %v; want %d", n, err, i)
				}
				if err := tx.Commit(); err != nil {
					t.Error(err)
				}
				if _, err := db.Exec(`INSERT INTO t VALUES (1)`); err != nil {
					t.Errorf("the next request could not write: %v", err)
				}
			}
		})
	}
}
