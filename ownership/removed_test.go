package ownership

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/backbar-dev/circuit/manifest"
	"github.com/backbar-dev/circuit/sqlitex"
)

// An app does not start on a server still configured for teams: New refuses
// each removed setting, naming it, and says to run a copy of the app for
// each group.
func TestNewRefusesARemovedTeamSetting(t *testing.T) {
	db, err := sqlitex.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE drafts (id INTEGER PRIMARY KEY, author_email TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	m, err := manifest.Parse([]byte("name: demo\ntitle: Demo\nsubdomain: demo\ndata_class: personal\nrecords:\n  - {table: drafts, label: Drafts, owner: author_email, read: private, change: private}\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"GATEWAY_SENDS_TEAM", "GATEWAY_SENDS_TENANT", "KIT_TEAM_TOKEN", "KIT_TENANT_TOKEN", "KIT_TEAM_MAX"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "true")
			p, err := New(context.Background(), db, m)
			if p != nil || err == nil || !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), "teams have been removed from Backbar") || !strings.Contains(err.Error(), "separate copy of the app") {
				t.Errorf("New with %s set: %v", name, err)
			}
		})
	}
	if _, err := New(context.Background(), db, m); err != nil {
		t.Errorf("New with none set: %v", err)
	}
}
