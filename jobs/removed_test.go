package jobs

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/backbar-dev/circuit/gateway"
	"github.com/backbar-dev/circuit/internal/verified"
)

// A queue made before the tenant column gains it, so that the previous
// release, which reads the column, still runs after a rollback. A second
// start finds the column already there.
func TestOldQueueGainsTheTenantColumn(t *testing.T) {
	db := openDB(t, dbPath(t))
	if _, err := db.Exec(`CREATE TABLE kit_jobs (id INTEGER PRIMARY KEY, kind TEXT NOT NULL, payload BLOB NOT NULL, idem_key TEXT UNIQUE,
		state TEXT NOT NULL, attempts INTEGER NOT NULL DEFAULT 0, max_attempts INTEGER NOT NULL, run_at INTEGER NOT NULL,
		locked_by TEXT, locked_until INTEGER, last_error TEXT, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	q := newQueue(t, db, Options{})
	if _, _, err := q.Enqueue(context.Background(), "sync", nil); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM pragma_table_info('kit_jobs') WHERE name = 'tenant'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("tenant column: %d, %v", n, err)
	}
	newQueue(t, db, Options{})
}

// A Key that holds the unit separator is refused, so that no Key can match
// a key that a release with teams stored as team, separator, Key.
func TestAKeyHoldingTheUnitSeparatorIsRefused(t *testing.T) {
	db := openDB(t, dbPath(t))
	q := newQueue(t, db, Options{})
	if _, _, err := q.Enqueue(context.Background(), "sync", nil, Key("alpha\x1fweekly")); err == nil {
		t.Fatal("a key holding the unit separator was accepted")
	}
}

// Enqueue never writes the tenant column, whatever identity the request
// carries, and a handler runs with no identity.
func TestAJobRunsAsNobody(t *testing.T) {
	db := openDB(t, dbPath(t))
	q := newQueue(t, db, Options{})
	var mu sync.Mutex
	var hadID []bool
	q.Handle("sync", func(ctx context.Context, j Job) error {
		_, ok := gateway.From(ctx)
		mu.Lock()
		hadID = append(hadID, ok)
		mu.Unlock()
		return nil
	})
	rctx := verified.Mark(gateway.WithIdentity(context.Background(), gateway.Identity{Email: "a@example.org", Roles: []string{"user", "admin"}}))
	if _, _, err := q.Enqueue(rctx, "sync", nil); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := q.EnqueueTx(rctx, tx, "sync", nil); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var stored int
	if err := db.QueryRow(`SELECT count(*) FROM kit_jobs WHERE tenant IS NOT NULL`).Scan(&stored); err != nil || stored != 0 {
		t.Fatalf("%d jobs stored a tenant, %v", stored, err)
	}
	start(t, q)
	eventually(t, "both jobs ran", func() bool { mu.Lock(); defer mu.Unlock(); return len(hadID) == 2 })
	for _, ok := range hadID {
		if ok {
			t.Fatal("a job ran with an identity")
		}
	}
}

// Each run of a job carries a token of its own, so that a grant on an
// assigned record made in one run cannot be used in another.
func TestEachRunHasItsOwnToken(t *testing.T) {
	db := openDB(t, dbPath(t))
	q := newQueue(t, db, Options{})
	tokens := make(chan any, 2)
	q.Handle("sync", func(ctx context.Context, j Job) error {
		tokens <- verified.Token(ctx)
		return nil
	})
	for range 2 {
		if _, _, err := q.Enqueue(context.Background(), "sync", nil); err != nil {
			t.Fatal(err)
		}
	}
	start(t, q)
	var got []any
	for range 2 {
		select {
		case tok := <-tokens:
			if tok == nil {
				t.Fatal("a job ran without a token")
			}
			got = append(got, tok)
		case <-time.After(5 * time.Second):
			t.Fatal("the jobs did not run")
		}
	}
	if got[0] == got[1] {
		t.Fatal("two runs shared a token")
	}
}

// A job stored by a release with teams, its tenant column filled, still runs
// once, and the upgrade leaves the queue's schema and the stored column as
// they were, so that a rollback finds them unchanged.
func TestAStoredJobFromAnOlderReleaseRuns(t *testing.T) {
	path := dbPath(t)
	db := openDB(t, path)
	oldSchema, err := os.ReadFile("testdata/v029-queue.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(string(oldSchema)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO kit_jobs(id,kind,payload,state,max_attempts,run_at,created_at,updated_at,tenant)
		VALUES(41,'sync','{"synthetic":true}','queued',5,0,unixepoch(),unixepoch(),'ws-a')`); err != nil {
		t.Fatal(err)
	}
	var before int
	if err := db.QueryRow("PRAGMA schema_version").Scan(&before); err != nil {
		t.Fatal(err)
	}
	q := newQueue(t, db, Options{})
	var after int
	if err := db.QueryRow("PRAGMA schema_version").Scan(&after); err != nil || before != after {
		t.Fatalf("queue schema changed on upgrade: %d -> %d, %v", before, after, err)
	}
	seen := make(chan bool, 1)
	q.Handle("sync", func(ctx context.Context, j Job) error {
		_, hadID := gateway.From(ctx)
		seen <- j.ID == 41 && string(j.Payload) == `{"synthetic":true}` && !hadID
		return nil
	})
	start(t, q)
	select {
	case ok := <-seen:
		if !ok {
			t.Fatal("the stored job ran with the wrong payload or with an identity")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the stored job did not run")
	}
	eventually(t, "stored job completed", func() bool {
		var state, tenant string
		err := db.QueryRow("SELECT state,tenant FROM kit_jobs WHERE id=41").Scan(&state, &tenant)
		return err == nil && state == "done" && tenant == "ws-a"
	})
}
