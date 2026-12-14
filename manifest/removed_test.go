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
