package removed_test

import (
	"strings"
	"testing"

	"github.com/backbar-dev/circuit/internal/removed"
)

func TestTeamSettingsAreRefused(t *testing.T) {
	for _, name := range removed.TeamSettings {
		t.Setenv(name, "")
	}
	if err := removed.Check(); err != nil {
		t.Fatalf("no setting set: %v", err)
	}
	for _, name := range removed.TeamSettings {
		for _, value := range []string{"true", "false", "x"} {
			t.Run(name+"="+value, func(t *testing.T) {
				t.Setenv(name, value)
				err := removed.Check()
				if err == nil {
					t.Fatal("accepted")
				}
				for _, want := range []string{name, "teams have been removed from Backbar", "separate copy of the app"} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("the message lacks %q: %v", want, err)
					}
				}
			})
		}
	}
}
