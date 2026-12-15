package ownership

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/backbar-dev/circuit/gateway"
	"github.com/backbar-dev/circuit/internal/verified"
)

var updateGolden = flag.Bool("update-golden", false, "rewrite testdata/conditions.golden")

// allConditions lists every condition the package builds: Check for
// reading and changing, and Visible, for every table and every kind of
// reader.
func allConditions(t *testing.T) string {
	t.Helper()
	p, _ := setup(t)
	ids := []struct {
		name string
		id   gateway.Identity
	}{{"owner", owner}, {"peer", peer}, {"admin", admin}, {"reviewer", reviewer}, {"network", network}, {"card", card}, {"wardCard", wardCard}, {"adminCard", adminCard}}
	var b strings.Builder
	for _, tbl := range []string{"drafts", "cases", "reviews", "wardlist", "notes"} {
		for _, who := range ids {
			id := who.id
			ctx := verified.MarkPerson(gateway.WithIdentity(context.Background(), id), id.Email, id.Card, id.Roles)
			for _, a := range []Action{Read, Edit} {
				g, err := p.Check(ctx, tbl, 1, a)
				cond, args, werr := g.Where(tbl, a)
				fmt.Fprintf(&b, "%s %s check %v: %v | %q %v %v\n", tbl, who.name, a, err, cond, args, werr)
			}
			sc, err := p.Visible(ctx, tbl)
			cond, args, werr := sc.Where(tbl)
			fmt.Fprintf(&b, "%s %s visible: %v | %q %v %v\n", tbl, who.name, err, cond, args, werr)
		}
	}
	return b.String()
}

// The conditions are exactly those of the release before teams (v0.16.0),
// byte for byte: the golden file was written by the same test run against
// that release, and neither adding teams nor removing them changed it.
func TestConditionsUnchanged(t *testing.T) {
	const path = "testdata/conditions.golden"
	got := allConditions(t)
	if *updateGolden {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("the conditions changed:\n%s", got)
	}
}
