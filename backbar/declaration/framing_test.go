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

// A7 rejects an unused product grant even if the site declares a reserved
// setting. A4 still requires a grant for the setting when it has no effect.
func TestProductGrantNeedsAProductForm(t *testing.T) {
	const app = "backbar: 1\nname: notices\ntitle: Notices\nsite: {}\ndata: { class: none }\n"
	const route = "routes:\n  - { path: /calendar/updates, methods: [GET], who: user }\n"
	const second = "  - { path: /calendar/updates.json, methods: [GET], who: user, websocket: true, max_body: 1m }\n"
	decisions := readExample(t, "valid/apex.backbar-decisions.yaml")
	granted := []byte(decisions + "grants: { third_party: { why: x } }\n")
	for _, test := range []struct {
		name, routes, site string
		effective          bool
	}{
		{"ordinary", route, "", false},
		{"route only", "routes:\n" + second, "", false},
		{"disabled", route, "websocket: false", false},
		{"below default", route, "max_body: 1k", false},
		{"same default", route, "max_body: 1000k", false},
		{"overridden", "routes:\n" + second, "max_body: 2m", false},
		{"no GET", strings.Replace(route, "GET", "POST", 1), "websocket: true", false},
		{"platform", strings.Replace(route, "user", "platform", 1) + strings.Replace(second, "updates.json", "other", 1), "max_body: 2m", false},
		{"shadowed", route + second, "websocket: true", false},
		{"shadowed methods", strings.Replace(route, "GET", "any", 1) + second, "", false},
		{"opening", route + second + "  - { path: /calendar/**, methods: [GET], who: platform }\n", "websocket: true", true},
		{"other address", strings.Replace(route, "/updates", "/other", 1) + second, "max_body: 2m", true},
		{"enabled", route, "websocket: true", true},
		{"above default", route, "max_body: 1001k", true},
		{"another form", route, "websocket: false\nlogin: own", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			d := []byte(app + test.routes + test.site + "\n")
			if r := CheckFile(d); r.Verdict() != Accepted {
				t.Fatalf("declaration: %s", problems(r))
			}
			r := Check(d, granted)
			if test.effective {
				if r.Verdict() != Accepted {
					t.Errorf("product: %s", problems(r))
				}
			} else if len(r.Problems) != 1 || r.Problems[0].Stage != StagePair ||
				!strings.Contains(r.Problems[0].Message, "grants third_party, which backbar.yaml does not ask for") {
				t.Errorf("expected a single stale grant refusal: %s", problems(r))
			}
			r = Check(d, []byte(decisions))
			if test.site == "" && !strings.Contains(test.routes, "[any]") {
				if r.Verdict() != Accepted {
					t.Errorf("ordinary pair: %s", problems(r))
				}
			} else if !strings.Contains(problems(r), "the third-party form") {
				t.Errorf("missing grant: %s", problems(r))
			}
		})
	}
}

func TestProductGrantUsesWebhookDefault(t *testing.T) {
	const app = "backbar: 1\nname: notices\ntitle: Notices\nsite: {}\ndata: { class: none }\n" +
		"routes:\n  - { path: /hook, methods: [POST], who: webhook }\nwebsocket: true\nmax_body: "
	granted := []byte(readExample(t, "valid/apex.backbar-decisions.yaml") +
		"grants:\n  third_party: { why: x }\n  webhooks: [{ path: /hook, methods: [POST], check: app, why: signed }]\n")
	if r := Check([]byte(app+"256k\n"), granted); len(r.Problems) != 1 || !strings.Contains(problems(r), "grants third_party") {
		t.Errorf("webhook default: %s", problems(r))
	}
	if r := Check([]byte(app+"257k\n"), granted); r.Verdict() != Accepted {
		t.Errorf("raised webhook limit: %s", problems(r))
	}
}
