package declaration

import (
	"strings"
	"testing"
)

// A backbar.yaml that uses a form of A4 and asks browser.framable is
// refused from the file alone, because no grant can allow it (A2.5), and
// the pair does not report the refusal a second time.
func TestFramableProductIsRefusedFromTheFile(t *testing.T) {
	const base = "backbar: 1\nname: pf\ntitle: Product framed\ndata: { class: none }\n" +
		"site:\n  health: { command: [CMD, /bin/true] }\n"
	const decisions = "backbar-decisions: 1\nimage: ghcr.io/example-org/pf:main@sha256:8d8cddd5de713a9add23847bea904512eb20261335c6507f14dcb20216ffd586\n"
	const tp = "grants:\n  third_party: { why: x }\n"
	const grant = tp + "  browser:\n    framable: { copies: [frontdesk], why: x }\n"
	count := func(r Report) int {
		n := 0
		for _, p := range r.Problems {
			if p.Message == framableProduct {
				n++
			}
		}
		return n
	}
	for _, form := range []string{
		"routes:\n  - { path: /**, methods: [any], who: user }\n",
		"routes:\n  - { path: /**, methods: [GET], who: user }\nlogin: own\n",
		"routes:\n  - { path: /**, methods: [GET], who: user }\noutbound: any\n",
		"routes:\n  - { path: /**, methods: [GET], who: user }\nwebsocket: true\n",
		"routes:\n  - { path: /**, methods: [GET], who: user }\nmax_body: 25m\n",
	} {
		app := []byte(base + form + "browser:\n  framable: true\n")
		r := CheckFile(app)
		if r.Verdict() != Refused || count(r) != 1 || !hasStage(r, StageFile) {
			t.Errorf("%s: CheckFile does not refuse it once from the file:\n%s", form, problems(r))
		}
		for _, x := range []string{decisions + tp, decisions + grant, decisions} {
			p := Check(app, []byte(x))
			if count(p) != 1 {
				t.Errorf("%s with\n%s: the refusal is reported %d times:\n%s", form, x, count(p), problems(p))
			}
			for _, pr := range p.Problems {
				if pr.Message != framableProduct && strings.Contains(pr.Message, "browser.framable") {
					t.Errorf("%s with\n%s: a second framable problem: %s", form, x, pr.Message)
				}
			}
		}
	}
	// GET alone, or framable: false, passes the file check.
	for _, app := range []string{
		base + "routes:\n  - { path: /**, methods: [GET], who: user }\nbrowser:\n  framable: true\n",
		base + "routes:\n  - { path: /**, methods: [any], who: user }\nbrowser:\n  framable: false\n",
	} {
		if r := CheckFile([]byte(app)); r.Verdict() != Accepted {
			t.Errorf("CheckFile refuses a control:\n%s\n%s", app, problems(r))
		}
	}
}
