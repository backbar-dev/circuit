//go:build ownership_mutate

package ownership

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The team arm of the mutation build, for an app whose teams keep their
// records in files, hands the lookup the first team's file whoever asks, so a
// check that is correct only because each team has a file of its own fails.
func TestMutationTeamArmOpensTheWrongFile(t *testing.T) {
	p, st, _ := filesSetup(t, "ws-a", "ws-b")
	addRequest(t, st, ownerA, "r1", "a1")
	if _, err := p.Check(as(adminB), "requests", "r1", Read); !errors.Is(err, ErrNotFound) {
		t.Fatalf("before the mutation: %v", err)
	}
	t.Setenv("KIT_OWNERSHIP_DISABLE", "requests:team")
	if _, err := p.Check(as(adminB), "requests", "r1", Read); err != nil {
		t.Errorf("with the team arm switched off, the other team's admin was still refused: %v", err)
	}
	t.Setenv("KIT_OWNERSHIP_DISABLE", "comments:team")
	if _, err := p.Check(as(adminB), "requests", "r1", Read); !errors.Is(err, ErrNotFound) {
		t.Errorf("another table's arm switched off changed requests: %v", err)
	}
}

// The mutation build's own probe (widened) reads the caller's own file. A
// child table whose every check is switched off, and which the app lists
// only through VisibleUnder, was reported as reached in another team's file
// by the probe alone, although no lookup the app made had opened one; a
// real lookup on the table is still reported.
func TestMutationProbeKeepsTheCallersFile(t *testing.T) {
	p, st, _ := filesSetup(t, "ws-a", "ws-b")
	addRequest(t, st, adminB, "r2", "b1")
	if err := st.Tx(as(adminB), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO comments(id, request_id, body) VALUES ('k2', 'r2', 'hello')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	report := filepath.Join(t.TempDir(), "report")
	t.Setenv("KIT_OWNERSHIP_REPORT", report)
	t.Setenv("KIT_OWNERSHIP_DISABLE", "comments")
	g, err := p.Check(as(adminB), "requests", "r2", Read)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.VisibleUnder(as(adminB), "comments", g); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(report)
	if strings.Contains(string(b), "comments\tteam\t") {
		t.Errorf("the probe noted the team arm, though the app opened no other file:\n%s", b)
	}
	if _, err := p.Check(as(adminB), "comments", "k2", Read); !errors.Is(err, ErrNotFound) {
		t.Errorf("a lookup under the team arm still found the record in the caller's own file: %v", err)
	}
	b, _ = os.ReadFile(report)
	if !strings.Contains(string(b), "comments\tteam\tadmin-b@example.org\ttrue\n") {
		t.Errorf("a real lookup in another team's file was not noted:\n%s", b)
	}
}
