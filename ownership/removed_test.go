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

// An app that kept teams in rows held every team's records in one table,
// told apart only by the team column. New refuses to start while a declared
// table still has a team or tenant column, whatever its case, so that
// deleting the team keys alone cannot show every group's records to every
// other group. An undeclared table may keep such a column.
func TestNewRefusesADeclaredTableWithATeamColumn(t *testing.T) {
	m, err := manifest.Parse([]byte("name: demo\ntitle: Demo\nsubdomain: demo\ndata_class: personal\nrecords:\n  - {table: drafts, label: Drafts, owner: author_email, read: managed:admin, change: managed:admin}\nroles:\n  - {name: admin, label: Administrator}\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, col := range []string{"team", "tenant", "Team", "TENANT"} {
		t.Run(col, func(t *testing.T) {
			db, err := sqlitex.Open(filepath.Join(t.TempDir(), "t.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.Exec(`CREATE TABLE drafts (id INTEGER PRIMARY KEY, author_email TEXT NOT NULL, ` + col + ` TEXT)`); err != nil {
				t.Fatal(err)
			}
			p, err := New(context.Background(), db, m)
			want := "drafts still has a " + col + " column, so the app does not start"
			if p != nil || err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "separate copy of the app for each group, then drop the column") {
				t.Errorf("New with a %s column: %v", col, err)
			}
		})
	}
	db, err := sqlitex.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE drafts (id INTEGER PRIMARY KEY, author_email TEXT NOT NULL, teams_note TEXT);
CREATE TABLE audit (id INTEGER PRIMARY KEY, team TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := New(context.Background(), db, m); err != nil {
		t.Errorf("New with no team column on a declared table: %v", err)
	}
}

// The README says that the kit recognises a team column only by the names
// team and tenant. A column that app.yaml once named with team: workspace
// is an ordinary column to this release, so New starts; the upgrade note
// tells the author to split the database first. If this test fails because
// New now refuses such a column, correct the README's claim to match.
func TestNewCannotRecogniseATeamColumnByAnotherName(t *testing.T) {
	m, err := manifest.Parse([]byte("name: demo\ntitle: Demo\nsubdomain: demo\ndata_class: personal\nrecords:\n  - {table: drafts, label: Drafts, owner: author_email, read: private, change: private}\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, col := range []string{"workspace", "ws", "campus"} {
		db, err := sqlitex.Open(filepath.Join(t.TempDir(), col+".db"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`CREATE TABLE drafts (id INTEGER PRIMARY KEY, author_email TEXT NOT NULL, ` + col + ` TEXT)`); err != nil {
			t.Fatal(err)
		}
		if _, err := New(context.Background(), db, m); err != nil {
			t.Errorf("New with a %s column: %v", col, err)
		}
		db.Close()
	}
}
