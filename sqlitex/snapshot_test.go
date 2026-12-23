package sqlitex_test

import (
	"context"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/backbar-dev/circuit/sqlitex"
)

func TestSnapshotEveryCopiesApplicationData(t *testing.T) {
	t.Setenv("BACKBAR_PRIVATE_CHECK", "0")
	db, source := openDB(t)
	const body = "Ramp trolley inspection"
	if _, err := db.Exec("INSERT INTO t (id, body) VALUES (?, ?)", 12, body); err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(t.TempDir(), "snapshot", "app.db")
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go sqlitex.SnapshotEvery(ctx, source, dest, time.Hour, func(err error) { t.Error(err) })
		// The first copy must be complete before the periodic timer fires.
		synctest.Wait()
	})

	copyDB, err := sqlitex.Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer copyDB.Close()
	var got string
	if err := copyDB.QueryRowContext(t.Context(), "SELECT body FROM t WHERE id = ?", 12).Scan(&got); err != nil || got != body {
		t.Fatalf("snapshot row = %q, error = %v, want %q", got, err, body)
	}
}
