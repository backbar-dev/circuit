// The matrix reaches suggestions only; legacy and archived have no page.
package unreached_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/backbar-dev/circuit/access"
	"github.com/backbar-dev/circuit/manifest"
	"github.com/backbar-dev/circuit/ownership"
	"github.com/backbar-dev/circuit/router"
	"github.com/backbar-dev/circuit/sqlitex"
	"github.com/backbar-dev/circuit/testkit"
)

const origin = "https://unreached.example.org"

func TestUnreachedApp(t *testing.T) {
	db, err := sqlitex.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE suggestions (id INTEGER PRIMARY KEY, body TEXT NOT NULL); CREATE TABLE legacy (id INTEGER PRIMARY KEY, body TEXT NOT NULL); CREATE TABLE archived (id INTEGER PRIMARY KEY, body TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	m, err := manifest.Load("app.yaml")
	if err != nil {
		t.Fatal(err)
	}
	own, err := ownership.New(context.Background(), db, m)
	if err != nil {
		t.Fatal(err)
	}
	failed := func(w http.ResponseWriter, err error) {
		if errors.Is(err, ownership.ErrNotFound) {
			http.Error(w, "There is no such page.", http.StatusNotFound)
			return
		}
		http.Error(w, "failed", http.StatusInternalServerError)
	}
	rt := router.New(router.Options{PublicOrigin: origin})
	rt.HandleFunc("GET /suggestions", access.Role("moderator"), func(w http.ResponseWriter, r *http.Request) {
		sc, err := own.Visible(r.Context(), "suggestions")
		if err != nil {
			failed(w, err)
			return
		}
		cond, args, err := sc.Where("suggestions")
		if err != nil {
			failed(w, err)
			return
		}
		rows, err := db.QueryContext(r.Context(), `SELECT body FROM suggestions WHERE `+cond, args...)
		if err != nil {
			failed(w, err)
			return
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var b string
			if err := rows.Scan(&b); err != nil {
				failed(w, err)
				return
			}
			out = append(out, b)
		}
		fmt.Fprint(w, strings.Join(out, "\n"))
	})
	rt.HandleFunc("POST /suggestions/{id}/delete", access.Role("moderator"), func(w http.ResponseWriter, r *http.Request) {
		g, err := own.Check(r.Context(), "suggestions", r.PathValue("id"), ownership.Edit)
		if err != nil {
			failed(w, err)
			return
		}
		id, err := g.Record("suggestions", ownership.Edit)
		if err != nil {
			failed(w, err)
			return
		}
		if _, err := db.ExecContext(r.Context(), `DELETE FROM suggestions WHERE id = ?`, id); err != nil {
			failed(w, err)
			return
		}
		http.Redirect(w, r, "/suggestions", http.StatusSeeOther)
	})
	testkit.Run(t, "access-matrix.md", testkit.Options{
		Handler: rt, Origin: origin, Manifest: m, DB: db, AdminRole: "moderator",
		Seed: func(t *testing.T, table string, owner testkit.Identity, marker string) string {
			res, err := db.Exec(`INSERT INTO suggestions(body) VALUES (?)`, "Suggestion "+marker)
			if err != nil {
				t.Fatal(err)
			}
			id, _ := res.LastInsertId()
			return fmt.Sprint(id)
		},
	}, map[string]testkit.Action{
		"suggestion.list": testkit.List("suggestions", func() *http.Request {
			r, _ := http.NewRequest(http.MethodGet, "/suggestions", nil)
			return r
		}),
		"suggestion.delete": testkit.OnRecord("suggestions", func(key string) *http.Request {
			r, _ := http.NewRequest(http.MethodPost, "/suggestions/"+key+"/delete", nil)
			return r
		}),
	})
}
