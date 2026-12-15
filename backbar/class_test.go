package backbar

import (
	"regexp"
	"strings"
	"testing"
)

func rt(path string, methods []string, who string, readers ...string) Route {
	if len(readers) == 0 {
		readers = []string{ReaderPerson}
	}
	return Route{Path: path, Methods: methods, Who: who, Readers: readers}
}

var get, post = []string{"GET"}, []string{"POST"}

// The copies the breaking rounds used (round 12's H1 to H3, round 11's F1
// and G1), each of which the class rule refuses, and revision 13's A2.4
// example, which it accepts. render13.py gives the same verdicts.
var (
	refusedByClass = map[string][]Route{
		// H1: a weaker role pattern takes a role pattern's suffixed path.
		"sforder":  {rt("/", get, "public"), rt("/maps/*/edits", get, "admin"), rt("/maps/*/*.geojson", get, "user")},
		"sforder2": {rt("/", get, "public"), rt("/m/edits/**", get, "admin"), rt("/m/*.geojson", get, "user")},
		// H2a: a role pattern that names a suffix stands for its stem.
		"sfxstem": {rt("/**", get, "public"), rt("/exports/*.csv", get, "admin")},
		// H2b: /report and /report.json with different who.
		"sfxrep": {rt("/", get, "public"), rt("/report", []string{"GET", "POST"}, "user"), rt("/report.json", get, "admin")},
		// H2c: a POST through the stem names the suffixed route's DELETE.
		"sfxovr": {rt("/", get, "public"), rt("/report", post, "user"), rt("/report.json", []string{"GET", "DELETE"}, "admin")},
		// H3: a checked webhook POST has no exemption.
		"hookovr": {rt("/", get, "public"), rt("/notes/*", post, "webhook"), rt("/notes/*", []string{"GET", "DELETE"}, "admin")},
		// G1: a POST body names GET.
		"g1": {rt("/notes/*", post, "user"), rt("/notes/*", get, "admin")},
		// F1: a POST on a narrower pattern names a broader pattern's DELETE.
		"f1": {rt("/notes/*", post, "user"), rt("/notes/**", []string{"DELETE"}, "admin")},
		// An open pattern in a role pattern's suffix.
		"geojson public": {rt("/maps/*/edits", get, "admin"), rt("/maps/*/*.geojson", get, "public")},
	}
	a24 = []Route{rt("/", get, "public"), rt("/requests/**", []string{"GET", "POST"}, "user"),
		rt("/requests/*/approve", post, "admin"), rt("/attachments/**", []string{"GET", "POST"}, "user"),
		rt("/exports/*.csv", get, "admin"), rt("/board", get, "user", "person", "network"),
		rt("/live", get, "user"), rt("/hooks/mail", post, "webhook")}
	acceptedByClass = map[string][]Route{
		"A2.4": a24,
		// The author's carve-outs, under the route's own method.
		"public help inside admin":        {rt("/admin/**", get, "admin"), rt("/admin/help", get, "public")},
		"public frame script inside user": {rt("/**", get, "user"), rt("/kit-frame.js", get, "public")},
		// The same rules on /report and /report.json.
		"report pair, same who": {rt("/report", get, "user"), rt("/report.json", get, "user")},
		// A role pattern is tried first and keeps its suffixed paths.
		"public /** beside admin": {rt("/**", get, "public"), rt("/admin/**", get, "admin")},
		"approve inside requests": {rt("/requests/*/approve", post, "admin"), rt("/requests/**", []string{"GET", "POST"}, "user")},
	}
)

func TestClassRule(t *testing.T) {
	for name, routes := range refusedByClass {
		if probs := checkClasses(routes, admitsEvery); len(probs) == 0 {
			t.Errorf("%s: accepted", name)
		} else if !strings.Contains(probs[0], "the class rule") {
			t.Errorf("%s: %v", name, probs)
		}
	}
	for name, routes := range acceptedByClass {
		if probs := checkClasses(routes, admitsEvery); len(probs) != 0 {
			t.Errorf("%s: %v", name, probs)
		}
	}
}

// Addendum 1 (J1): the first route must admit every request the answering
// route admits. Reversing that one comparison accepts the copies above and
// refuses A2.4's example. This test fails if the comparison is reversed,
// whether in checkClasses or in admitsEvery's use.
func TestClassRuleDirection(t *testing.T) {
	reversed := func(a, b *Route) bool { return admitsEvery(b, a) }
	accepted := 0
	for _, name := range []string{"sfxstem", "sfxovr", "g1", "f1"} {
		if len(checkClasses(refusedByClass[name], reversed)) == 0 {
			accepted++
		}
		if len(checkClasses(refusedByClass[name], admitsEvery)) == 0 {
			t.Errorf("%s: the rule as stated accepts it", name)
		}
	}
	if accepted != 4 {
		t.Errorf("the reversed comparison accepts %d of the four copies; the test no longer tells the directions apart", accepted)
	}
	if len(checkClasses(a24, reversed)) == 0 {
		t.Error("the reversed comparison accepts A2.4's example; the test no longer tells the directions apart")
	}
	if probs := checkClasses(a24, admitsEvery); len(probs) != 0 {
		t.Errorf("A2.4: %v", probs)
	}
	// The same verdicts through checkPatterns, the path Parse and FromRouter
	// take, so that reversing the function checkPatterns passes, or the
	// comparison inside checkClasses, fails here too.
	for _, name := range []string{"sfxstem", "sfxovr", "g1", "f1"} {
		routes := append([]Route(nil), refusedByClass[name]...)
		if probs := checkPatterns(routes); !strings.Contains(strings.Join(probs, "\n"), "the class rule") {
			t.Errorf("%s: checkPatterns gives %v, want the class rule", name, probs)
		}
	}
	if probs := checkPatterns(append([]Route(nil), a24...)); len(probs) != 0 {
		t.Errorf("A2.4 through checkPatterns: %v", probs)
	}
}

// The class of a pattern holds its stem, each format suffix and one final
// slash, in any case; the samples come from the app's own patterns.
func TestClassPaths(t *testing.T) {
	tab, err := newClassTable([]Route{rt("/exports/*.csv", get, "admin"), rt("/report.json", get, "user")})
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(tab.classPaths("/report.json"), " ")
	for _, want := range []string{"/report", "/report.json", "/report.csv", "/report.", "/report/"} {
		if !strings.Contains(" "+got+" ", " "+want+" ") {
			t.Errorf("the class of /report.json lacks %s: %s", want, got)
		}
	}
	stem := formRe(stemPattern("/exports/*.csv"), false, true)
	for _, x := range []string{"/exports/7", "/exports/7.json", "/EXPORTS/7.csv/"} {
		if !regexpMatch(stem, x) {
			t.Errorf("%s is not in the class of /exports/*.csv", x)
		}
	}
}

func regexpMatch(re, s string) bool { return regexp.MustCompile(re).MatchString(s) }
