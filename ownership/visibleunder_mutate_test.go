//go:build ownership_mutate

package ownership

// Reviewer's tests for the report lines VisibleUnder writes in the mutation
// build (issue #98): widened is decided under the parent's confinement, and
// the fifth field names the parent and the grant's action.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// reportLines returns the report's lines for the table.
func reportLines(t *testing.T, path, table string) [][]string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var out [][]string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		f := strings.Split(l, "\t")
		if len(f) >= 4 && f[0] == table {
			out = append(out, f)
		}
	}
	return out
}

func mutateUnder(t *testing.T, disable string) string {
	t.Helper()
	report := filepath.Join(t.TempDir(), "report")
	t.Setenv("KIT_OWNERSHIP_REPORT", report)
	t.Setenv("KIT_OWNERSHIP_DISABLE", disable)
	return report
}

func readUnder(t *testing.T, p *Policy, ctx context.Context, table string, g Grant) {
	t.Helper()
	if _, err := p.VisibleUnder(ctx, table, g); err != nil {
		t.Fatal(err)
	}
}

// Switching off the comments' link to their parent widens the owner's reach
// over the whole table (comment 2, under the peer's request), but not under
// request 1, so the line says not widened and names the parent.
func TestMutationVisibleUnderGuardedLine(t *testing.T) {
	p, _ := underSetup(t)
	g := mustCheck(t, p, as(owner), "requests", 1, Read)
	report := mutateUnder(t, "comments:parent")
	readUnder(t, p, as(owner), "comments", g)
	lines := reportLines(t, report, "comments")
	found := false
	for _, f := range lines {
		if f[1] != "parent" {
			continue
		}
		found = true
		if f[3] != "false" || len(f) != 5 || f[4] != "parent:requests:read" {
			t.Errorf("the line is %q, want not widened with parent:requests:read", strings.Join(f, "\\t"))
		}
	}
	if !found {
		t.Errorf("no parent line for comments:\n%q", lines)
	}
}

// An Edit grant is named as edit.
func TestMutationVisibleUnderEditGrant(t *testing.T) {
	p, _ := underSetup(t)
	g := mustCheck(t, p, as(owner), "requests", 1, Edit)
	report := mutateUnder(t, "comments:parent")
	readUnder(t, p, as(owner), "comments", g)
	for _, f := range reportLines(t, report, "comments") {
		if len(f) == 5 && f[4] != "parent:requests:edit" {
			t.Errorf("an Edit grant is named %q", f[4])
		}
	}
}

// (a) Plain Visible, as with AND request_id = ? added by hand, still reports
// the line as widened, with no parent field.
func TestMutationPlainVisibleStaysWidened(t *testing.T) {
	p, _ := underSetup(t)
	report := mutateUnder(t, "comments:parent")
	if _, err := p.Visible(as(owner), "comments"); err != nil {
		t.Fatal(err)
	}
	lines := reportLines(t, report, "comments")
	if len(lines) == 0 {
		t.Fatal("no line for comments")
	}
	for _, f := range lines {
		if len(f) != 4 || f[3] != "true" {
			t.Errorf("plain Visible wrote %q, want widened with four fields", strings.Join(f, "\\t"))
		}
	}
}

// A grant replayed by another person is not laundered: with the comments'
// link off, the peer reaches comment 1 under the owner's request 1, which
// the link would have refused, so the line is widened.
func TestMutationVisibleUnderReplayedGrantWidens(t *testing.T) {
	p, _ := underSetup(t)
	g := mustCheck(t, p, as(owner), "requests", 1, Read)
	report := mutateUnder(t, "comments:parent")
	if _, err := p.VisibleUnder(as(peer), "comments", g); err != nil {
		return // refusing the replay outright is also right
	}
	seen := false
	for _, f := range reportLines(t, report, "comments") {
		if f[2] != "peer@example.org" || f[1] != "parent" {
			continue
		}
		seen = true
		if f[3] != "true" {
			t.Errorf("the replayed grant's line is %q, want widened", strings.Join(f, "\\t"))
		}
	}
	if !seen {
		t.Error("the replayed grant wrote no line for the peer")
	}
}

// Every check on the comments switched off: each line under the parent is
// confined to request 1's one comment, so none is widened and each names
// the parent.
func TestMutationVisibleUnderWholeTable(t *testing.T) {
	p, _ := underSetup(t)
	g := mustCheck(t, p, as(owner), "requests", 1, Read)
	report := mutateUnder(t, "comments")
	readUnder(t, p, as(owner), "comments", g)
	lines := reportLines(t, report, "comments")
	if len(lines) == 0 {
		t.Fatal("no line for comments")
	}
	marked := false
	for _, f := range lines {
		if f[3] != "false" {
			t.Errorf("the line %q is widened under the parent", strings.Join(f, "\\t"))
		}
		if len(f) == 5 {
			marked = true
			if f[4] != "parent:requests:read" {
				t.Errorf("the line %q names the wrong parent", strings.Join(f, "\\t"))
			}
		}
	}
	if !marked {
		t.Errorf("no line names the parent:\n%q", lines)
	}
}
