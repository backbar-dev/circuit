package planner_test

import (
	"path/filepath"
	"testing"

	"github.com/backbar-dev/circuit/cmd/kitmutate/testdata/nestedmissed/planner"
	"github.com/backbar-dev/circuit/sqlitex"
	"github.com/backbar-dev/circuit/testkit"
)

// The planner's only test reads the slots as a person without the staff
// role and never says what they should see, so switching the role check off
// goes unnoticed.
func TestSlots(t *testing.T) {
	db, err := sqlitex.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(planner.Schema); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO slots(body) VALUES ('Monday')`); err != nil {
		t.Fatal(err)
	}
	s, err := planner.Open(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	who := testkit.Identity{Key: testkit.Peer, Email: "peer@example.org", Roles: []string{"user"}}
	got, err := s.Slots(who.Context(t.Context()))
	t.Log(got, err)
}
