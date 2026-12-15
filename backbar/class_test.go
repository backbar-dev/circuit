package backbar

import (
	"fmt"
	"os"
	"regexp"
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

// A stem keeps its leading dots (addendum 2, F30-4), and the class of a
// pattern holds its stem, each format suffix and one final slash, in any
// case.
func TestStemsAndClasses(t *testing.T) {
	for seg, want := range map[string]string{"report.json": "report", ".all.csv": ".all", ".well-known": ".well-known",
		"*.csv": "*", "*": "*", "**": "**", "plain": "plain", "...": "..."} {
		if got := stemOf(seg); got != want {
			t.Errorf("stemOf(%q) = %q, want %q", seg, got, want)
		}
	}
	stem := formRe(stemPattern("/exports/*.csv"), false, true)
	for _, x := range []string{"/exports/7", "/exports/7.json", "/EXPORTS/7.csv/"} {
		if !regexpMatch(stem, x) {
			t.Errorf("%s is not in the class of /exports/*.csv", x)
		}
	}
	w := strings.Join(witnesses("/report.json", "/report", []string{".", ".json", ".xml"}, "q0z"), " ")
	for _, want := range []string{"/report", "/report.json", "/report.", "/report/", "/REPORT.XML", "/REPORT/"} {
		if !strings.Contains(" "+w+" ", " "+want+" ") {
			t.Errorf("the probes for /report.json against /report lack %s: %s", want, w)
		}
	}
}

func regexpMatch(re, s string) bool { return regexp.MustCompile(re).MatchString(s) }

// The review's files (addendum 2): headcap hides an H2 fault behind 70
// pages, which a 64-combination cap missed; casehook reaches a webhook's
// class through an upper-case path; thirdparty-h2a is H2a, which Circuit
// refuses whatever the grant, because an app built on Circuit is never a
// third-party product. A file whose final segment begins with a dot keeps
// the dots in its stem.
func TestAddendum2Files(t *testing.T) {
	for _, name := range []string{"headcap", "casehook", "thirdparty-h2a"} {
		b, err := os.ReadFile("testdata/review/" + name + ".backbar.yaml")
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if _, err := Parse(b); err == nil || !strings.Contains(err.Error(), "the class rule") {
			t.Errorf("%s: got %v, want the class rule", name, err)
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("%s took %v", name, d)
		}
	}
	dot := []Route{rt("/exports/.all.csv", get, "admin"), rt("/**", get, "public")}
	if probs := checkClasses(dot, admitsEvery); len(probs) == 0 || !strings.Contains(probs[0], "/exports/.all") {
		t.Errorf("dot stem: %v", probs)
	}
}

// Shape a at 300 routes (addendum 2, F31-2), timed. The budget is a count,
// so the times here are generous bounds for a slow runner.
func TestClassRuleShapeA(t *testing.T) {
	var user, mixed []Route
	roles := []string{"user", "admin", "editor"}
	for i := range 299 {
		p := fmt.Sprintf("/l%d/m%d.e%d", i, i, i)
		user = append(user, rt(p, get, "user"))
		mixed = append(mixed, rt(p, get, roles[i%3]))
	}
	user = append(user, rt("/*/**", get, "user"))
	mixed = append(mixed, rt("/*/**", []string{"GET", "POST"}, "public"))
	start := time.Now()
	probs, work := classWork(user, admitsEvery, ClassBudget)
	if len(probs) != 0 {
		t.Errorf("all user: %v", probs[:1])
	}
	t.Logf("all user: work %d in %v", work, time.Since(start))
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("all user took %v", d)
	}
	start = time.Now()
	probs, work = classWork(mixed, admitsEvery, ClassBudget)
	if len(probs) == 0 || strings.Contains(strings.Join(probs, ""), "too many") {
		t.Errorf("mixed: %d problems, want the class rule's H2 faults", len(probs))
	}
	t.Logf("mixed: %d problems, work %d in %v", len(probs), work, time.Since(start))
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("mixed took %v", d)
	}
}

// A file whose work passes the budget is refused with the addendum's
// message.
func TestClassBudget(t *testing.T) {
	var routes []Route
	for i := range 40 {
		routes = append(routes, rt(fmt.Sprintf("/l%d/m%d.e%d", i, i, i), get, "admin"))
	}
	routes = append(routes, rt("/*/**", []string{"GET", "POST"}, "public"))
	probs, _ := classWork(routes, admitsEvery, 1000)
	if len(probs) == 0 || probs[len(probs)-1] != ClassBudgetMessage {
		t.Errorf("got %v", probs)
	}
	if ClassBudget != 20_000_000 || !strings.Contains(ClassBudgetMessage, "20,000,000 comparisons") {
		t.Error("the budget is not addendum 2's")
	}
}
