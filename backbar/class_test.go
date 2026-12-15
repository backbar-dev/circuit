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

// a24 is revision 13's A2.4 example, which r15 refuses, and a24r is
// revision 15's rewrite of it, which r15 accepts (B15).
var (
	a24 = []Route{rt("/", get, "public"), rt("/requests/**", []string{"GET", "POST"}, "user"),
		rt("/requests/*/approve", post, "admin"), rt("/attachments/**", []string{"GET", "POST"}, "user"),
		rt("/exports/*.csv", get, "admin"), rt("/board", get, "user", "person", "network"),
		rt("/live", get, "user"), rt("/hooks/mail", post, "webhook")}
	a24r = []Route{rt("/", get, "public"), rt("/requests/**", []string{"GET", "POST"}, "user"),
		rt("/admin/requests/*/approve", post, "admin"), rt("/attachments/**", []string{"GET", "POST"}, "user"),
		rt("/exports/*.csv", get, "admin"), rt("/board", get, "user", "person", "network"),
		rt("/live", get, "user"), rt("/hooks/mail", post, "webhook")}
)

// Every copy the breaking rounds used, and the earlier tests' own files,
// with the rules revision 15 refuses each by. render15.py gives the same
// verdicts; an empty list means the copy is accepted.
var ruleCases = []struct {
	name   string
	routes []Route
	rules  []int
}{
	// Round 12's H1 to H3, and round 11's F1 and G1.
	{"sforder", []Route{rt("/", get, "public"), rt("/maps/*/edits", get, "admin"), rt("/maps/*/*.geojson", get, "user")}, []int{1}},
	{"sforder2", []Route{rt("/", get, "public"), rt("/m/edits/**", get, "admin"), rt("/m/*.geojson", get, "user")}, []int{1}},
	{"sfxstem", []Route{rt("/**", get, "public"), rt("/exports/*.csv", get, "admin")}, []int{1}},
	{"sfxrep", []Route{rt("/", get, "public"), rt("/report", []string{"GET", "POST"}, "user"), rt("/report.json", get, "admin")}, []int{2}},
	{"sfxovr", []Route{rt("/", get, "public"), rt("/report", post, "user"), rt("/report.json", []string{"GET", "DELETE"}, "admin")}, []int{2}},
	{"hookovr", []Route{rt("/", get, "public"), rt("/notes/*", post, "webhook"), rt("/notes/*", []string{"GET", "DELETE"}, "admin")}, []int{3}},
	{"g1", []Route{rt("/notes/*", post, "user"), rt("/notes/*", get, "admin")}, []int{3}},
	{"f1", []Route{rt("/notes/*", post, "user"), rt("/notes/**", []string{"DELETE"}, "admin")}, []int{1, 3}},
	{"geojson public", []Route{rt("/maps/*/edits", get, "admin"), rt("/maps/*/*.geojson", get, "public")}, []int{1}},
	// Revision 13's A2.4 example, and revision 15's rewrite of it.
	{"A2.4", a24, []int{1}},
	{"A2.4 rewritten", a24r, nil},
	{"approve inside requests", []Route{rt("/requests/*/approve", post, "admin"), rt("/requests/**", []string{"GET", "POST"}, "user")}, []int{1}},
	// Openings, which the author vouches for.
	{"public help inside admin", []Route{rt("/admin/**", get, "admin"), rt("/admin/help", get, "public")}, nil},
	{"public frame script inside user", []Route{rt("/**", get, "user"), rt("/kit-frame.js", get, "public")}, nil},
	{"public static folder inside user", []Route{rt("/**", get, "user"), rt("/static/**", get, "public")}, nil},
	{"public /** beside admin", []Route{rt("/**", get, "public"), rt("/admin/**", get, "admin")}, nil},
	{"admin folder in user", []Route{rt("/**", []string{"GET", "POST"}, "user"), rt("/admin/**", []string{"GET", "POST"}, "admin")}, nil},
	// A role changes at a wildcard, or through a suffix.
	{"wildcard admin in folder", []Route{rt("/requests/**", get, "user"), rt("/requests/*/approve", get, "admin")}, []int{1}},
	{"role ends in *", []Route{rt("/files/*", get, "user"), rt("/files/*.ics", get, "public")}, []int{1}},
	{"ics public in user folder", []Route{rt("/calendar/**", get, "user"), rt("/calendar/*.ics", get, "public")}, []int{1}},
	{"admin folder and admin.json", []Route{rt("/admin/**", get, "admin"), rt("/admin.json", get, "user")}, []int{1, 2}},
	{"report pair, same who", []Route{rt("/report", get, "user"), rt("/report.json", get, "user")}, nil},
	// A stem keeps its leading dots.
	{"dot stem", []Route{rt("/exports/.all.csv", get, "admin"), rt("/**", get, "public")}, nil},
	{"dot stem pair", []Route{rt("/exports/.all", get, "user"), rt("/exports/.all.csv", get, "admin")}, []int{2}},
	// A public POST is no more open than the folder around it.
	{"public folder post inside user", []Route{rt("/**", get, "user"), rt("/static/**", []string{"GET", "POST"}, "public")}, []int{3}},
}

func rulesOf(probs []string) []int {
	var out []int
	for n := 1; n <= 3; n++ {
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

// Rule 1's address exception lets an address differ from the route around
// it when the address admits no more than that route. Reversing that one
// comparison accepts an admin wildcard beside a user address and refuses
// the opposite, so this test fails if the comparison is reversed, whether
// in checkRules or in the function checkPatterns passes.
func TestRuleOneDirection(t *testing.T) {
	stricter := []Route{rt("/notes/*.json", get, "user"), rt("/notes/a", get, "admin")}
	looser := []Route{rt("/notes/*.json", get, "admin"), rt("/notes/a", get, "user")}
	reversed := func(a, b *Route) bool { return admitsEvery(b, a) }
	if probs := checkRules(stricter, admitsEvery); len(probs) != 0 {
		t.Errorf("an admin address beside a user wildcard: %v", probs)
	}
	if probs := checkRules(looser, admitsEvery); fmt.Sprint(rulesOf(probs)) != "[1]" {
		t.Errorf("a user address beside an admin wildcard: %v", probs)
	}
	if len(checkRules(stricter, reversed)) == 0 || len(checkRules(looser, reversed)) != 0 {
		t.Error("the reversed comparison gives the same verdicts; the test no longer tells the directions apart")
	}
	if probs := checkPatterns(append([]Route(nil), stricter...)); len(probs) != 0 {
		t.Errorf("through checkPatterns, an admin address beside a user wildcard: %v", probs)
	}
	if probs := checkPatterns(append([]Route(nil), looser...)); fmt.Sprint(rulesOf(probs)) != "[1]" {
		t.Errorf("through checkPatterns, a user address beside an admin wildcard: %v", probs)
	}
}

// Two patterns can name the same path when their classes meet: final
// segments by stem, literals in any case, * one segment, *.ext a segment
// with that suffix, and /** any rest, including the folder's own address
// with a format suffix.
func TestCanNameSamePath(t *testing.T) {
	for _, c := range []struct {
		p, q string
		want bool
	}{
		{"/a/*/c", "/a/b/*", true},
		{"/a/*", "/a/**", true},
		{"/a/**", "/b/**", false},
		{"/a/b", "/a/c", false},
		{"/report", "/report.json", true},
		{"/report/**", "/report.json", true},
		{"/notes/a", "/notes/*.json", true},
		{"/x/*.gz", "/x/*.zip", true},
		{"/maps/*/edits", "/maps/*/*.geojson", true},
		{"/a/b/c", "/a/*", false},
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
		"*.csv": "*", "*": "*", "**": "**", "plain": "plain", "...": "..."} {
		if got := stemOf(seg); got != want {
			t.Errorf("stemOf(%q) = %q, want %q", seg, got, want)
		}
	}
}

func TestPatternSyntax(t *testing.T) {
	for p, ok := range map[string]bool{
		"/": true, "/a": true, "/a/**": true, "/**": true, "/a/*/b": true, "/calendar/*.ics": true,
		"/.well-known/x": true, strings.Repeat("/a", 16): true,
		strings.Repeat("/a", 17): false, "/page*": false, "/a/**/b": false, "/*.ics/a": false,
		"/Admin": false, "/a//b": false, "a": false, "/a/*.": false, "/a/*.*": false,
	} {
		if err := checkPatternSyntax(p); (err == nil) != ok {
			t.Errorf("%s: %v, want accepted %v", p, err, ok)
		}
	}
}

// The review files of revision 13's addenda, with r15's verdicts: headcap,
// casehook, thirdparty-h2a and mixcase each change a role at a wildcard,
// and widepair's public address lies inside the admin wildcard as written,
// which makes it an opening. Each is decided in well under a second.
func TestReviewFiles(t *testing.T) {
	for name, refused := range map[string]bool{"headcap": true, "casehook": true, "thirdparty-h2a": true, "mixcase": true, "widepair": false} {
		b, err := os.ReadFile("testdata/review/" + name + ".backbar.yaml")
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		_, err = Parse(b)
		if refused && (err == nil || !strings.Contains(err.Error(), "(A3, rule 1)")) {
			t.Errorf("%s: got %v, want rule 1", name, err)
		}
		if !refused && err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if d := time.Since(start); d > time.Second {
			t.Errorf("%s took %v", name, d)
		}
	}
}

// The files that needed a budget under revision 13 are decided quickly:
// the reviewer's depth test, a wildcard pattern n deep for admin beside a
// literal pattern n deep for user, and shape a at 300 routes.
func TestLargeFiles(t *testing.T) {
	for n := 8; n <= 15; n++ {
		rs := []Route{
			rt(strings.Repeat("/*", n)+"/x", get, "admin"),
			rt(strings.Repeat("/a.b", n)+"/x", get, "user"),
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
	user = append(user, rt("/*/**", get, "user"))
	mixed = append(mixed, rt("/*/**", []string{"GET", "POST"}, "public"))
	for name, rs := range map[string][]Route{"all user": user, "mixed": mixed} {
		start := time.Now()
		if probs := checkPatterns(rs); len(probs) != 0 {
			t.Errorf("shape a, %s: %v", name, probs[:1])
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("shape a, %s took %v", name, d)
		}
		t.Logf("shape a, %s: %v", name, time.Since(start))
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
	gp := []string{"GET", "POST"}
	const header = "header:X-Hook-Token\x00S"
	for _, c := range []struct {
		name           string
		routes         []Route
		given, unknown []int
	}{
		// An address inside a webhook folder is an opening when the two
		// share a check, so the POST names nothing the folder's GET keeps.
		{"L1 case 1, header checks", []Route{hook("/hooks/**", gp, header), hook("/hooks/mail", post, header)}, nil, nil},
		{"L1 case 2, check: app", []Route{hook("/hooks", post, "app"), hook("/hooks.json", post, "app")}, nil, nil},
		{"stem siblings, header checks", []Route{hook("/hooks", post, header), hook("/hooks.json", post, header)}, []int{2}, nil},
		{"folder and address, check: app", []Route{hook("/hooks/**", gp, "app"), hook("/hooks/mail", post, "app")}, nil, nil},
		// Different headers on a folder and an address inside it.
		{"folder and address, two headers", []Route{hook("/hooks/**", gp, "header:X-A"), hook("/hooks/mail", post, "header:X-B")}, []int{3}, nil},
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
