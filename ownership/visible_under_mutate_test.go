//go:build ownership_mutate

package ownership

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A record under the granted parent that its own rule refuses is reached
// once the check is off, so the parent's key does not confine it, and the
// report says widened, with no parent: the peer's reply 2 sits under the
// owner's comment 1.
func TestMutationReportUnderParentStillWidens(t *testing.T) {
	p, _ := underSetup(t)
	report := filepath.Join(t.TempDir(), "report")
	t.Setenv("KIT_OWNERSHIP_REPORT", report)
	t.Setenv("KIT_OWNERSHIP_DISABLE", "replies:list")
	g, err := p.Check(as(owner), "comments", 1, Read)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.VisibleUnder(as(owner), "replies", g); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(report)
	if !strings.Contains(string(b), "replies\tlist\towner@example.org\ttrue\n") || strings.Contains(string(b), "parent:") {
		t.Errorf("the report does not show the list widened under its parent:\n%s", b)
	}
}
