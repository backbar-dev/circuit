package declaration

import (
	"strings"
	"testing"
)

func TestPrintedAddress(t *testing.T) {
	d := readExample(t, "valid/printed-link.backbar.yaml")
	x := readExample(t, "valid/printed-link.backbar-decisions.yaml")
	if r := Check([]byte(d), []byte(x)); r.Verdict() == Refused || PatternKind("/Q/Ab7") != KindAddress {
		t.Fatalf("exact grant should be valid: %+v", r.Problems)
	}
	for _, alt := range []string{"/q/Ab7", "/Q/ab7", "/Q/Ab7.pdf"} {
		r := Check([]byte(d), []byte(strings.Replace(x, "/Q/Ab7", alt, 1)))
		if r.Verdict() != Refused || !hasStage(r, StagePair) {
			t.Errorf("nonmatching grant %s: %+v", alt, r.Problems)
		}
		other := d + "  - { path: " + alt + ", methods: [GET], who: public }\n"
		r = CheckFile([]byte(other))
		if r.Verdict() != Refused || !strings.Contains(problems(r), "reserves its whole class") {
			t.Errorf("overlap %s: %+v", alt, r.Problems)
		}
	}
	for _, bad := range []string{"/Q/**", "/Q/Ab7/**", "/_Backbar/ping"} {
		if r := CheckFile([]byte(strings.Replace(d, "/Q/Ab7", bad, 1))); r.Verdict() != Refused {
			t.Errorf("accepted %s", bad)
		}
	}
}
