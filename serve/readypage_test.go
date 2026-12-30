package serve

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/backbar-dev/circuit/access"
	"github.com/backbar-dev/circuit/gateway"
	"github.com/backbar-dev/circuit/lifecycle"
	"github.com/backbar-dev/circuit/router"
	"github.com/backbar-dev/circuit/sqlitex"
)

// startApp serves an app whose GET /notes is h, wired as the manual says. The
// readiness check opens the path named, or no page when it is empty.
func startApp(t *testing.T, named string, h http.HandlerFunc) (*running, *lifecycle.Lifecycle) {
	t.Helper()
	rt := router.New(router.Options{PublicOrigin: "https://notes.example.org", ProxyAddress: "192.0.2.1",
		Deny: func(w http.ResponseWriter, r *http.Request, status int) {
			http.Redirect(w, r, "https://signin.example.org/", http.StatusFound)
		}})
	rt.HandleFunc("GET /{$}", access.Public("the landing page"), func(http.ResponseWriter, *http.Request) {})
	rt.HandleFunc("GET /notes", access.Role("user"), h)
	lc := lifecycle.New(lifecycle.Options{ActivateAfter: -1})
	if named != "" {
		lc.Check("signed-in page", rt.ReadyPage(named))
	}
	lc.Started()
	return start(t, Options{Handler: lc.Track(rt), Ready: lc.Ready}), lc
}

// The fault this check exists for: the public page and /healthz are fine, and
// every page behind sign-in answers 500.
func TestReadyzIsUnreadyWhenTheSignedInPageFails(t *testing.T) {
	for _, c := range []struct {
		name string
		page http.HandlerFunc
		says string
	}{
		{"500", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "ann@example.org", 500) }, "/notes answered 500"},
		{"panic", func(http.ResponseWriter, *http.Request) { panic("ann@example.org") }, "/notes panicked"},
		{"no answer in time", func(http.ResponseWriter, *http.Request) { time.Sleep(4 * time.Second) }, "/notes did not answer"},
		{"redirect to sign-in", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://signin.example.org/?for=ann@example.org", http.StatusFound)
		}, "/notes answered 302"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, lc := startApp(t, "/notes", c.page)
			if code, _, _ := get(t, r.base+"/healthz"); code != 200 {
				t.Fatalf("/healthz: %d", code)
			}
			for i := 0; i < 3; i++ {
				if code, body, _ := get(t, r.base+"/readyz"); code != 503 || body != "not ready\n" {
					t.Fatalf("/readyz: %d %q, want 503 and nothing more", code, body)
				}
			}
			logs := r.log.String()
			if strings.Count(logs, c.says) != 1 {
				t.Errorf("the log does not say %q once: %s", c.says, logs)
			}
			if strings.Contains(logs, "ann@example.org") {
				t.Errorf("the log repeats what the page said: %s", logs)
			}
			if lc.State() != lifecycle.Ready {
				t.Errorf("the check made the app %s, so its background work started", lc.State())
			}
			if code, _, _ := get(t, r.base+"/"); code != 200 {
				t.Errorf("the public page: %d", code)
			}
		})
	}
}

func TestReadyzIsReadyWhenTheSignedInPageOpensOrNoneIsNamed(t *testing.T) {
	r, lc := startApp(t, "/notes", func(w http.ResponseWriter, r *http.Request) {})
	if code, body, _ := get(t, r.base+"/readyz"); code != 200 || body != "ready\n" {
		t.Errorf("a page that opens: %d %q", code, body)
	}
	if lc.State() != lifecycle.Ready {
		t.Errorf("the check made the app %s, so its background work started", lc.State())
	}
	opened := false
	r, _ = startApp(t, "", func(w http.ResponseWriter, r *http.Request) { opened = true; w.WriteHeader(500) })
	if code, body, _ := get(t, r.base+"/readyz"); code != 200 || body != "ready\n" || opened {
		t.Errorf("no page named: %d %q, page opened: %t", code, body, opened)
	}
}

// A page that adds a member at first sight, counts the visit and writes an
// audit entry leaves none of them, and the app can still write afterwards.
func TestTheReadinessCheckLeavesNothingInTheDatabase(t *testing.T) {
	db, err := sqlitex.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(q string) {
		t.Helper()
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TABLE members(email TEXT); CREATE TABLE visits(n INT); CREATE TABLE audit(what TEXT)`)
	exec(`INSERT INTO visits VALUES (0)`)
	count := func() (n int) {
		t.Helper()
		if err := db.QueryRow(`SELECT (SELECT count(*) FROM members) + (SELECT count(*) FROM audit) + (SELECT n FROM visits)`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	var refused int
	write := func(ctx context.Context, email string) {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Errorf("begin: %v", err)
			return
		}
		defer tx.Rollback()
		// The page forgets the request's context inside the transaction.
		if _, err := tx.Exec(`INSERT INTO members VALUES (?)`, email); err != nil {
			refused++
		}
		_ = tx.Commit()
		var n int
		if err := db.QueryRowContext(ctx, `UPDATE visits SET n = n + 1 RETURNING n`).Scan(&n); err != nil {
			refused++
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO audit VALUES ('opened')`); err != nil {
			refused++
		}
	}
	r, _ := startApp(t, "/notes", func(w http.ResponseWriter, r *http.Request) {
		id, _ := gateway.From(r.Context())
		write(r.Context(), id.Email) // and ignores that it failed
		var one int
		if err := db.QueryRowContext(r.Context(), `SELECT 1`).Scan(&one); err != nil {
			t.Errorf("the page could not read: %v", err)
		}
	})
	if code, _, _ := get(t, r.base+"/readyz"); code != 200 {
		t.Errorf("/readyz: %d: %s", code, r.log.String())
	}
	if n := count(); n != 0 || refused != 3 {
		t.Errorf("the check left %d changes behind, with %d of 3 writes refused", n, refused)
	}
	refused = 0
	write(context.Background(), "ann@example.org")
	if n := count(); n != 3 || refused != 0 {
		t.Errorf("after the check the app made %d of 3 changes, with %d refused", n, refused)
	}
}
