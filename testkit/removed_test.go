package testkit

import (
	"strings"
	"testing"
)

// A matrix that still carries the column for an administrator in another
// team is refused with a message that says teams have been removed, under
// every heading that column was read under, rather than being read as a
// column for a role of that name.
func TestAMatrixWithAnAnotherTeamColumnIsRefused(t *testing.T) {
	for _, heading := range []string{"Another team", "Administrator in another team", "Another tenant", "Another workspace", "Outsider", "`outsider`", "**Another team**"} {
		src := "| Action | Owner | Another person | Administrator | " + heading + " | Not signed in | Network | Break-glass card |\n" +
			"|---|---|---|---|---|---|---|---|\n" +
			"| List requests `request.list` | own | own | yes | no | no | no | no |\n"
		_, err := ParseMatrix(src)
		if err == nil || !strings.Contains(err.Error(), "teams have been removed from Backbar") || !strings.Contains(err.Error(), "access-matrix.md:1:") {
			t.Errorf("%s: %v", heading, err)
		}
	}
}

// A table that is not a matrix, because it leaves out a required identity,
// is still ignored, whatever its columns say.
func TestAnotherTableNamingAnotherTeamIsIgnored(t *testing.T) {
	src := "| Term | Another team |\n|---|---|\n| a | b |\n\n" +
		"| Action | Owner | Another person | Administrator | Not signed in | Network | Break-glass card |\n" +
		"|---|---|---|---|---|---|---|\n" +
		"| List requests `request.list` | own | own | yes | no | no | no |\n"
	m, err := ParseMatrix(src)
	if err != nil || len(m.Rows) != 1 {
		t.Fatalf("rows %v, %v", m, err)
	}
}
