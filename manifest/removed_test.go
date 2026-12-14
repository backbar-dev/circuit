package manifest

import (
	"strings"
	"testing"
)

// An app.yaml that still declares noticeboard events or their resources is
// refused with a message that says they have been removed and what to do
// instead, in an app with a site and in one without.
func TestRemovedEventKeysAreRefused(t *testing.T) {
	const head = "name: demo\ntitle: Demo\nsubdomain: demo\ndata_class: personal\n"
	for _, source := range []string{
		head + "events: [booking.made]\n",
		head + "events: []\n",
		head + "resources:\n  dinghy: a dinghy\n",
		head + "resources: {}\n",
		noSite + "events: [booking.made]\n",
	} {
		_, err := Parse([]byte(source))
		if err == nil {
			t.Fatalf("accepted:\n%s", source)
		}
		for _, want := range []string{"noticeboard events have been removed from Backbar", "ordinary HTTP POST", "setting"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%q: the message lacks %q: %v", source, want, err)
			}
		}
	}
	if _, err := Parse([]byte(head + "event: [booking.made]\n")); err == nil || strings.Contains(err.Error(), "removed") {
		t.Fatalf("a misspelt key must stay an unknown field: %v", err)
	}
}

// An app.yaml that still declares teams, or a table that still names a team
// column, a baseline or a scope, is refused with a message that says teams
// have been removed and what to do instead. tenancy and a record's tenant are
// the names teams and team had before v0.30.0.
func TestRemovedTeamKeysAreRefused(t *testing.T) {
	const head = "name: demo\ntitle: Demo\nsubdomain: demo\ndata_class: personal\n"
	const rec = "records:\n  - table: notes\n    label: Notes\n    owner: author_email\n    read: private\n    change: private\n"
	for _, c := range []struct{ source, names string }{
		{head + "teams: {label: Team}\n" + rec, "teams"},
		{head + "teams: {label: Team, storage: files}\n" + rec, "teams"},
		{head + "teams: null\n", "teams"},
		{head + "tenancy: {label: Team}\n", "tenancy"},
		{noSite + "teams:\n  label: Team\n", "teams"},
		{head + rec + "    team: team\n", "records[0] (notes) may not declare team"},
		{head + rec + "    baseline: true\n", "records[0] (notes) may not declare baseline"},
		{head + rec + "    scope: app\n", "records[0] (notes) may not declare scope"},
		{head + rec + "    tenant: ws\n", "records[0] (notes) may not declare tenant"},
		{head + "records: [{table: a, label: A, owner: o, read: private, change: private}, {table: b, label: B, owner: o, team: w, read: private, change: private}]\n", "records[1] (b) may not declare team"},
	} {
		_, err := Parse([]byte(c.source))
		if err == nil {
			t.Fatalf("accepted:\n%s", c.source)
		}
		for _, want := range []string{"teams have been removed from Backbar", c.names, "separate copy of the app for each group that needs its own records"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("the message lacks %q: %v", want, err)
			}
		}
	}
	// A misspelt key stays an unknown field, and does not read as a removed
	// one.
	for _, source := range []string{head + "teems: {label: Team}\n", head + rec + "    tennant: ws\n"} {
		if _, err := Parse([]byte(source)); err == nil || strings.Contains(err.Error(), "removed") {
			t.Errorf("%q: %v", source, err)
		}
	}
	if _, err := Parse([]byte(head + rec)); err != nil {
		t.Fatalf("the same app without teams: %v", err)
	}
}
