package declaration

import (
	"strings"
	"testing"
)

func TestOnlyTheServerCanGrantALocalPort(t *testing.T) {
	d := []byte(readExample(t, "valid/local-publishers.backbar.yaml"))
	x := readExample(t, "valid/local-publishers.backbar-decisions.yaml")
	if r := CheckFile(d); r.Verdict() != Accepted {
		t.Errorf("the app requests nothing from the server: %+v", r)
	}
	for _, name := range []string{"", "local-publishers", "other"} {
		r := CheckCopy(d, []byte(x), Options{Copy: name})
		if name == "other" {
			if r.Verdict() != Refused || !hasStage(r, StagePair) || len(r.Server) > 0 {
				t.Errorf("wrong copy: %+v", r)
			}
			continue
		}
		questions := strings.Join(r.Server, " ")
		if r.Verdict() != NeedsServer || !strings.Contains(questions, "18090") ||
			!strings.Contains(questions, "no other copy") || strings.Contains(questions, "apps/local-publishers") != (name == "") {
			t.Errorf("copy %q: %+v", name, r)
		}
	}
	if r := CheckDecisions([]byte(x + "\ndeploy: { strategy: blue-green }\n")); r.Verdict() != Refused {
		t.Errorf("two versions sharing one fixed web address: %+v", r)
	}
	for _, bad := range []string{"1023", "65536", "true", "18090, service: other", "18090, host: 0.0.0.0"} {
		if r := CheckDecisions([]byte(strings.Replace(x, "18090", bad, 1))); r.Verdict() != Refused {
			t.Errorf("accepted malformed grant %q", bad)
		}
	}
}
