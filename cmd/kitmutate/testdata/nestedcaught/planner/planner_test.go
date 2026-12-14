package planner_test

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/backbar-dev/circuit/access"
	"github.com/backbar-dev/circuit/cmd/kitmutate/testdata/nestedcaught/planner"
	"github.com/backbar-dev/circuit/ownership"
	"github.com/backbar-dev/circuit/router"
	"github.com/backbar-dev/circuit/sqlitex"
	"github.com/backbar-dev/circuit/testkit"
)

const origin = "https://nested.example.org"

// The planner's access matrix, in the planner's own package, is the only
// test that reaches its role check.
func TestPlannerMatrix(t *testing.T) {
	db, err := sqlitex.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(planner.Schema); err != nil {
		t.Fatal(err)
	}
	s, err := planner.Open(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	rt := router.New(router.Options{PublicOrigin: origin})
	rt.HandleFunc("GET /slots/{id}", access.Role("user"), func(w http.ResponseWriter, r *http.Request) {
		got, err := s.Slot(r.Context(), r.PathValue("id"))
		if errors.Is(err, ownership.ErrNotFound) {
			http.Error(w, "There is no such page.", http.StatusNotFound)
			return
		}
		if err != nil {
			http.Error(w, "failed", http.StatusInternalServerError)
			return
		}
		fmt.Fprint(w, got)
	})
	testkit.Run(t, "access-matrix.md", testkit.Options{
		Handler: rt, Origin: origin, Manifest: s.M, DB: db, AdminRole: "staff",
		Seed: func(t *testing.T, table string, owner testkit.Identity, marker string) string {
			res, err := db.Exec(`INSERT INTO slots(body) VALUES (?)`, "Slot "+marker)
			if err != nil {
				t.Fatal(err)
			}
			id, _ := res.LastInsertId()
			return fmt.Sprint(id)
		},
	}, map[string]testkit.Action{
		"slot.read": testkit.OnRecord("slots", func(key string) *http.Request {
			r, _ := http.NewRequest(http.MethodGet, "/slots/"+key, nil)
			return r
		}),
	})
}
