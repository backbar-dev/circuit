package backbar

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func rt(path string, methods []string, who string, readers ...string) Route {
	if len(readers) == 0 {
		readers = []string{ReaderPerson}
	}
	return Route{Path: path, Methods: methods, Who: who, Readers: readers}
}

var get, post = []string{"GET"}, []string{"POST"}
var getPost = []string{"GET", "POST"}

// Revision 16's cases, with the rules render16.py refuses each by; an empty
// list means the file is accepted. The breaking rounds' wildcard copies are
// refused at their syntax now (TestPatternSyntax, TestReviewFiles), so each
// shape that still matters is written here with addresses and folders.
var ruleCases = []struct {
	name   string
	routes []Route
	rules  []int
}{
	// Round 12's H1 to H3, and round 11's F1 and G1, as folders.
	{"sfxrep", []Route{rt("/", get, "public"), rt("/report", getPost, "user"), rt("/report.json", get, "admin")}, []int{2}},
	{"sfxovr", []Route{rt("/", get, "public"), rt("/report", post, "user"), rt("/report.json", []string{"GET", "DELETE"}, "admin")}, []int{2}},
	{"hookovr", []Route{rt("/", get, "public"), rt("/notes", post, "webhook"), rt("/notes", []string{"GET", "DELETE"}, "admin")}, []int{3}},
	{"g1", []Route{rt("/notes/**", post, "user"), rt("/notes/**", get, "admin")}, []int{3}},
	{"f1", []Route{rt("/notes/a", post, "user"), rt("/notes/**", []string{"DELETE"}, "admin")}, []int{3}},
	// A2.4's example: approval for managers is a folder of its own.
	{"A2.4", []Route{rt("/", get, "public"), rt("/requests/**", getPost, "user"), rt("/manage/requests/**", post, "admin"),
		rt("/attachments/**", getPost, "user"), rt("/exports/**", get, "admin"), rt("/board", get, "user", "person", "network"),
		rt("/live", get, "user"), rt("/hooks/mail", post, "webhook")}, nil},
	{"approve folder inside requests", []Route{rt("/requests/**", getPost, "user"), rt("/requests/approve/**", post, "admin")}, nil},
	// Openings, which the author vouches for, and stricter routes inside a
	// folder.
	{"public help inside admin", []Route{rt("/admin/**", get, "admin"), rt("/admin/help", get, "public")}, nil},
	{"public frame script inside user", []Route{rt("/**", get, "user"), rt("/kit-frame.js", get, "public")}, nil},
	{"public static folder inside user", []Route{rt("/**", get, "user"), rt("/static/**", get, "public")}, nil},
	{"public /** beside admin", []Route{rt("/**", get, "public"), rt("/admin/**", get, "admin")}, nil},
	{"admin folder in user", []Route{rt("/**", getPost, "user"), rt("/admin/**", getPost, "admin")}, nil},
	{"user address inside admin", []Route{rt("/admin/**", get, "admin"), rt("/admin/team", get, "user")}, nil},
	{"user folder inside admin", []Route{rt("/admin/**", get, "admin"), rt("/admin/team/**", get, "user")}, nil},
	{"public feeds inside user", []Route{rt("/**", get, "user"), rt("/calendar/feeds/**", get, "public")}, nil},
	{"network readers inside user", []Route{rt("/**", get, "user"), rt("/board/**", get, "user", "person", "network")}, nil},
	// Two nested routes neither of which admits everyone the other admits.
	// A webhook is a public route with a check (revision 17).
	{"webhook beside a user address", []Route{rt("/hooks/mail", get, "user"), rt("/hooks/mail", post, "webhook")}, []int{3}},
	{"webhook stem with a user address", []Route{rt("/report", get, "user"), rt("/report.json", post, "webhook")}, []int{2}},
	// Rule 4: an opening contains no route.
	{"an opening contains an address", []Route{rt("/admin/**", get, "admin"), rt("/admin/team/**", get, "user"), rt("/admin/team/x", get, "user")}, []int{4}},
	// The opening's own address is exempt with the folder's rule and methods.
	{"an opening's own address", []Route{rt("/admin/**", get, "admin"), rt("/admin/team/**", get, "user"), rt("/admin/team", get, "user")}, nil},
	{"an opening's own address for another who", []Route{rt("/admin/**", get, "admin"), rt("/admin/team/**", get, "user"), rt("/admin/team", get, "admin")}, []int{2}},
	{"an opening's own address with POST", []Route{rt("/admin/**", get, "admin"), rt("/admin/team/**", get, "user"), rt("/admin/team", getPost, "user")}, []int{3}},
	{"an opening's own address with other methods", []Route{rt("/admin/**", get, "admin"), rt("/admin/team/**", get, "user"), rt("/admin/team", []string{"DELETE"}, "user")}, []int{4}},
	{"a public opening contains an address", []Route{rt("/**", get, "user"), rt("/static/**", get, "public"), rt("/static/a", get, "public")}, []int{4}},
	{"editor folder inside admin folder", []Route{rt("/admin/**", get, "admin"), rt("/admin/edit/**", get, "editor")}, []int{1}},
	// Rule 4 (round 17): an opening may not lie inside a looser opening.
	{"user folder inside a public opening", []Route{rt("/admin/**", get, "admin"), rt("/admin/pub/**", get, "public"), rt("/admin/pub/team/**", get, "user")}, []int{4}},
	{"user address inside a public opening", []Route{rt("/admin/**", get, "admin"), rt("/admin/pub/**", get, "public"), rt("/admin/pub/team", get, "user")}, []int{4}},
	{"a stricter folder inside an opening", []Route{rt("/**", get, "public"), rt("/admin/**", get, "admin"), rt("/admin/team/**", get, "user")}, nil},
	{"two openings side by side", []Route{rt("/admin/**", get, "admin"), rt("/admin/pub/**", get, "public"), rt("/admin/team/**", get, "user")}, nil},
	// A role changes through a suffix.
	{"admin folder and admin.json", []Route{rt("/admin/**", get, "admin"), rt("/admin.json", get, "user")}, []int{1, 2}},
	{"report pair, same who", []Route{rt("/report", get, "user"), rt("/report.json", get, "user")}, nil},
	// A stem keeps its leading dots.
	{"dot stem", []Route{rt("/exports/.all.csv", get, "admin"), rt("/**", get, "public")}, nil},
	{"dot stem pair", []Route{rt("/exports/.all", get, "user"), rt("/exports/.all.csv", get, "admin")}, []int{2}},
	// A public POST is no more open than the folder around it.
	{"public folder post inside user", []Route{rt("/**", get, "user"), rt("/static/**", getPost, "public")}, []int{3}},
}

func rulesOf(probs []string) []int {
	var out []int
	for n := 1; n <= 4; n++ {
		for _, p := range probs {
			if strings.Contains(p, fmt.Sprintf("(A3, rule %d)", n)) {
				out = append(out, n)
				break
			}
		}
	}
	return out
}

func TestRules(t *testing.T) {
	for _, c := range ruleCases {
		routes := append([]Route(nil), c.routes...)
		got := rulesOf(checkPatterns(routes))
		if fmt.Sprint(got) != fmt.Sprint(c.rules) {
			t.Errorf("%s: refused by rules %v, want %v: %v", c.name, got, c.rules, checkRules(routes, admitsEvery))
		}
	}
}

// Two nested routes neither of which admits everyone the other admits get
// a message of their own, which says why no spelling can be given to either.
func TestNeitherAdmitsTheOther(t *testing.T) {
	probs := checkRules([]Route{rt("/team/**", get, "admin"), rt("/team/r-1", get, "porter")}, admitsEvery)
	if len(probs) != 1 || !strings.Contains(probs[0], "neither admits everyone the other admits") {
		t.Errorf("a porter address inside an admin folder: %v", probs)
	}
}

// A webhook is an address, and sits only in a public folder or outside
// every folder (revision 17, round 19). The verdicts are render17.py's.
func TestWebhookPlacement(t *testing.T) {
	for _, c := range []struct {
		name   string
		routes []Route
		want   string
	}{
		{"a webhook folder", []Route{rt("/hooks/**", post, "webhook")}, "a webhook is an address, never a folder"},
		{"inside an admin folder", []Route{rt("/admin/**", getPost, "admin"), rt("/admin/hook", post, "webhook")}, "lies inside /admin/** (who admin)"},
		{"inside the user root", []Route{rt("/**", get, "user"), rt("/hooks/mail", post, "webhook")}, "lies inside /** (who user)"},
		{"in a public folder inside the user root", []Route{rt("/**", get, "user"), rt("/hooks/**", get, "public"), rt("/hooks/mail", post, "webhook")}, "lies inside /** (who user)"},
		{"outside every folder", []Route{rt("/", get, "user"), rt("/hooks/mail", post, "webhook")}, ""},
		{"in a public folder", []Route{rt("/", get, "user"), rt("/hooks/**", get, "public"), rt("/hooks/mail", post, "webhook")}, ""},
	} {
		got := strings.Join(checkPatterns(append([]Route(nil), c.routes...)), "\n")
		if c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// Rule 1 lets an address that is not inside the other route differ from it
// when the address admits no more than that route. /notes and the folder
// /notes.json/** can name the same path, and neither contains the other.
// Reversing that one comparison accepts the user address beside an admin
// folder and refuses the admin address beside a user folder, so this test
// fails if the comparison is reversed, whether in checkRules or in the
// function checkPatterns passes. Rule 2 refuses both, for the stem.
func TestRuleOneDirection(t *testing.T) {
	stricter := []Route{rt("/notes.json/**", get, "user"), rt("/notes", get, "admin")}
	looser := []Route{rt("/notes.json/**", get, "admin"), rt("/notes", get, "user")}
	reversed := func(a, b *Route) bool { return admitsEvery(b, a) }
	if got := rulesOf(checkRules(stricter, admitsEvery)); fmt.Sprint(got) != "[2]" {
		t.Errorf("an admin address beside a user folder: rules %v, want [2]", got)
	}
	if got := rulesOf(checkRules(looser, admitsEvery)); fmt.Sprint(got) != "[1 2]" {
		t.Errorf("a user address beside an admin folder: rules %v, want [1 2]", got)
	}
	if fmt.Sprint(rulesOf(checkRules(stricter, reversed))) != "[1 2]" || fmt.Sprint(rulesOf(checkRules(looser, reversed))) != "[2]" {
		t.Error("the reversed comparison gives the same verdicts; the test no longer tells the directions apart")
	}
	if got := rulesOf(checkPatterns(append([]Route(nil), stricter...))); fmt.Sprint(got) != "[2]" {
		t.Errorf("through checkPatterns, an admin address beside a user folder: rules %v", got)
	}
	if got := rulesOf(checkPatterns(append([]Route(nil), looser...))); fmt.Sprint(got) != "[1 2]" {
		t.Errorf("through checkPatterns, a user address beside an admin folder: rules %v", got)
	}
}

// Two patterns can name the same path when their classes meet: final
// segments by stem, literals in any case, and /** any rest, including the
// folder's own address with a format suffix.
func TestCanNameSamePath(t *testing.T) {
	for _, c := range []struct {
		p, q string
		want bool
	}{
		{"/a/**", "/a/b", true},
		{"/a/**", "/a/b/**", true},
		{"/a/**", "/b/**", false},
		{"/a/b", "/a/c", false},
		{"/report", "/report.json", true},
		{"/report/**", "/report.json", true},
		{"/notes", "/notes.json/**", true},
		{"/a/b/c", "/a/b", false},
		{"/", "/**", true},
		{"/", "/a", false},
		{"/exports/.all", "/exports/.all.csv", true},
		{"/exports/.all", "/exports/all", false},
	} {
		if got := canNameSamePath(c.p, c.q); got != c.want {
			t.Errorf("%s and %s: %v, want %v", c.p, c.q, got, c.want)
		}
		if got := canNameSamePath(c.q, c.p); got != c.want {
			t.Errorf("%s and %s: %v, want %v", c.q, c.p, got, c.want)
		}
	}
}

func TestStems(t *testing.T) {
	for seg, want := range map[string]string{"report.json": "report", ".all.csv": ".all", ".well-known": ".well-known",
		"**": "**", "plain": "plain", "...": "..."} {
		if got := stemOf(seg); got != want {
			t.Errorf("stemOf(%q) = %q, want %q", seg, got, want)
		}
	}
}

// A pattern is an address or a folder: the wildcard routes of earlier
// revisions are refused, with a message that says to declare a folder.
func TestPatternSyntax(t *testing.T) {
	for p, ok := range map[string]bool{
		"/": true, "/a": true, "/a/**": true, "/**": true, "/.well-known/x": true, strings.Repeat("/a", 16): true,
		"/a/*/b": false, "/calendar/*.ics": false, "/*/**": false, "/a/*": false,
		strings.Repeat("/a", 17): false, "/page*": false, "/a/**/b": false, "/*.ics/a": false,
		"/Admin": false, "/a//b": false, "a": false,
	} {
		err := checkPatternSyntax(p)
		if (err == nil) != ok {
			t.Errorf("%s: %v, want accepted %v", p, err, ok)
		}
		if err != nil && strings.Contains(p, "*") && !strings.Contains(p, "**/") && len(p) < 20 && !strings.Contains(err.Error(), "declare a folder") {
			t.Errorf("%s: %v does not say to declare a folder", p, err)
		}
	}
}

// The review files of revision 13's addenda each hold a wildcard route, so
// revision 16 refuses each quickly: the schema refuses the pattern, or,
// under a schema that allows it, the file check does.
func TestReviewFiles(t *testing.T) {
	for _, name := range []string{"headcap", "casehook", "thirdparty-h2a", "mixcase", "widepair"} {
		b, err := os.ReadFile("testdata/review/" + name + ".backbar.yaml")
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		_, err = Parse(b)
		if err == nil || !strings.Contains(err.Error(), "a pattern is an address or a folder") && !strings.Contains(err.Error(), "path: ") {
			t.Errorf("%s: got %v, want a wildcard refused", name, err)
		}
		if d := time.Since(start); d > time.Second {
			t.Errorf("%s took %v", name, d)
		}
	}
}

// Large files are decided quickly: 16-segment addresses beside folders,
// and 300 routes with a folder over all of them.
func TestLargeFiles(t *testing.T) {
	for n := 8; n <= 15; n++ {
		rs := []Route{
			rt(strings.Repeat("/a.b", n)+"/**", get, "admin"),
			rt(strings.Repeat("/a.b", n)+"/x", get, "admin"),
			rt(strings.Repeat("/a", n)+"/x", get, "user"),
		}
		start := time.Now()
		if probs := checkPatterns(rs); len(probs) != 0 {
			t.Errorf("depth %d: %v", n, probs)
		}
		if d := time.Since(start); d > time.Second {
			t.Errorf("depth %d took %v", n, d)
		}
	}
	var user, mixed []Route
	roles := []string{"user", "admin", "editor"}
	for i := range 299 {
		p := fmt.Sprintf("/l%d/m%d.e%d", i, i, i)
		user = append(user, rt(p, get, "user"))
		mixed = append(mixed, rt(p, get, roles[i%3]))
	}
	user = append(user, rt("/**", get, "user"))
	mixed = append(mixed, rt("/**", getPost, "public"))
	for name, rs := range map[string][]Route{"all user": user, "mixed": mixed} {
		start := time.Now()
		if probs := checkPatterns(rs); len(probs) != 0 {
			t.Errorf("300 routes, %s: %v", name, probs[:1])
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("300 routes, %s took %v", name, d)
		}
	}
}

// The lead's ruling on webhook checks (16 December 2026): a header check is
// compared together with its path, and check: app alone, as render15.py's
// req does, while admitsEvery compares the checks themselves. Each case
// runs with the checks the decisions file would give, and with the checks
// unknown, as Parse reads a backbar.yaml alone: every webhook then has
// check: app, so Circuit refuses only what every grant would refuse.
func TestWebhookChecks(t *testing.T) {
	hook := func(path string, methods []string, check string) Route {
		r := rt(path, methods, WhoWebhook)
		r.check = check
		return r
	}
	const header = "header:X-Hook-Token\x00S"
	for _, c := range []struct {
		name           string
		routes         []Route
		given, unknown []int
	}{
		{"L1 case 2, check: app", []Route{hook("/hooks", post, "app"), hook("/hooks.json", post, "app")}, nil, nil},
		{"stem siblings, header checks", []Route{hook("/hooks", post, header), hook("/hooks.json", post, header)}, []int{2}, nil},
		// Two headers on one address: in rule 3 a webhook admits only its
		// own senders, so the POST webhook admits more than the GET one
		// (repair 4). With the checks unknown, both are check: app, and
		// rule 3 compares them as one rule.
		{"one address, two headers", []Route{hook("/hooks/mail", []string{"GET"}, "header:X-A"), hook("/hooks/mail", post, "header:X-B")}, []int{3}, nil},
	} {
		if got := rulesOf(checkRules(append([]Route(nil), c.routes...), admitsEvery)); fmt.Sprint(got) != fmt.Sprint(c.given) {
			t.Errorf("%s, checks given: rules %v, want %v", c.name, got, c.given)
		}
		unknown := append([]Route(nil), c.routes...)
		for i := range unknown {
			unknown[i].check = ""
		}
		if got := rulesOf(checkRules(unknown, admitsEvery)); fmt.Sprint(got) != fmt.Sprint(c.unknown) {
			t.Errorf("%s, checks unknown: rules %v, want %v", c.name, got, c.unknown)
		}
	}
}

// Repair 4: a route that allows POST admits no more than every route on its
// pattern or on a folder around it, whatever methods that route allows,
// and in that comparison a webhook admits only its own senders.
func TestPostIsNoMoreOpenThanAnyRouteAroundIt(t *testing.T) {
	hook := func(path string, methods []string, check string) Route {
		r := rt(path, methods, WhoWebhook)
		r.check = check
		return r
	}
	for _, c := range []struct {
		name   string
		routes []Route
		rules  []int
	}{
		{"a user POST inside an admin POST folder", []Route{rt("/admin/**", post, "admin"), rt("/admin/x", post, "user")}, []int{3}},
		{"a public POST inside an admin POST folder", []Route{rt("/admin/**", post, "admin"), rt("/admin/x", post, "public")}, []int{3}},
		{"an admin POST inside a user POST folder", []Route{rt("/admin/**", post, "user"), rt("/admin/x", post, "admin")}, nil},
		{"a webhook POST beside a header webhook's GET", []Route{hook("/hooks/v", get, "header:X-A"), hook("/hooks/v", post, "header:X-B")}, []int{3}},
		// Machine's valid example webhook-get-in-public-post-folder: no rule
		// refuses it, and every POST spelling is answered 405 at the
		// webhook's address or 404 by its shadow.
		{"a GET webhook inside a public POST folder", []Route{rt("/hooks/**", post, "public"), hook("/hooks/verify", get, "app")}, nil},
		{"a POST webhook inside a public folder", []Route{rt("/hooks/**", getPost, "public"), hook("/hooks/mail", post, "app")}, nil},
		{"a POST webhook inside a user folder", []Route{rt("/**", get, "user"), hook("/hooks/mail", post, "app")}, []int{3}},
	} {
		got := rulesOf(checkRules(append([]Route(nil), c.routes...), admitsEvery))
		if fmt.Sprint(got) != fmt.Sprint(c.rules) {
			t.Errorf("%s: refused by rules %v, want %v", c.name, got, c.rules)
		}
	}
}

// The counterexamples to revision 17's route rule that the Alloy model
// found (round 17's proof, gaps.log), with the two repairs the owner
// approved on 16 December 2026: two routes on one address or folder are
// comparable, and a webhook's address carries no other route. Each gap
// was accepted before the repairs; the control is accepted still. Two
// webhooks may not share an address either.
func TestRouteRuleRepairs(t *testing.T) {
	put := []string{"PUT"}
	getPut := []string{"GET", "PUT"}
	for _, c := range []struct {
		name   string
		routes []Route
		want   string // a refusal must contain this, or "" for none
	}{
		{"gap1-user-site", []Route{rt("/**", getPut, "user"), rt("/a", get, "admin"), rt("/a", put, "staff")},
			"/a has a route for who admin and a route for who staff, and neither admits everyone the other admits"},
		{"gap1-public-folder", []Route{rt("/a/**", put, "public"), rt("/a/b", get, "admin"), rt("/a/b", put, "staff")},
			"/a/b has a route for who admin and a route for who staff, and neither admits everyone the other admits"},
		{"gap1-folder-pair", []Route{rt("/**", getPut, "user"), rt("/a/**", get, "admin"), rt("/a/**", put, "staff")},
			"/a/** has a route for who admin and a route for who staff, and neither admits everyone the other admits"},
		{"gap2-webhook-get", []Route{rt("/hooks/verify", get, "webhook"), rt("/hooks/verify", post, "admin")},
			"/hooks/verify: the webhook's address also carries a route for who admin, and a webhook's address carries no other route"},
		{"two webhooks on one address", []Route{rt("/hooks/verify", get, "webhook"), rt("/hooks/verify", post, "webhook")},
			"/hooks/verify: the webhook's address also carries a route for who webhook, and a webhook's address carries no other route"},
		{"control-comparable", []Route{rt("/**", get, "public"), rt("/a", get, "user"), rt("/a", post, "admin")}, ""},
	} {
		probs := checkPatterns(append([]Route(nil), c.routes...))
		got := strings.Join(probs, "\n")
		switch {
		case c.want == "" && len(probs) > 0:
			t.Errorf("%s: refused: %s", c.name, got)
		case c.want != "" && !strings.Contains(got, c.want):
			t.Errorf("%s: got %q, want a refusal containing %q", c.name, got, c.want)
		}
	}
}

// The same counterexamples, written as files, are refused by Parse, which
// is what kitlint, kitgate and circuit routes read.
func TestRouteRuleRepairsInAFile(t *testing.T) {
	for name, routes := range map[string]string{
		"same pattern":    "roles:\n  - { name: admin, label: Admin }\n  - { name: staff, label: Staff }\nroutes:\n  - { path: /**, methods: [GET, PUT], who: user }\n  - { path: /a, methods: [GET], who: admin }\n  - { path: /a, methods: [PUT], who: staff }\n",
		"webhook address": "roles:\n  - { name: admin, label: Admin }\nroutes:\n  - { path: /hooks/verify, methods: [GET], who: webhook }\n  - { path: /hooks/verify, methods: [POST], who: admin }\n",
	} {
		_, err := parse(t, routes)
		if err == nil || !strings.Contains(err.Error(), "(A3") {
			t.Errorf("%s: got %v, want a refusal under A3", name, err)
		}
	}
}
