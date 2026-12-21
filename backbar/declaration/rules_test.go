package declaration

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// These cases came with Circuit's own route rules, which this package's
// port of Machine's route_rules replaces. Each verdict is unchanged.

func rt(path string, methods []string, who string, readers ...string) Route {
	if len(readers) == 0 {
		readers = []string{"person"}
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

// Revision 16 and 17's cases, by the rules that refuse each.
func TestRouteRuleCases(t *testing.T) {
	for _, c := range ruleCases {
		got := rulesOf(RouteRules(c.routes, nil))
		if fmt.Sprint(got) != fmt.Sprint(c.rules) {
			t.Errorf("%s: refused by rules %v, want %v: %v", c.name, got, c.rules, RouteRules(c.routes, nil))
		}
	}
}

func TestNeitherAdmitsTheOther(t *testing.T) {
	probs := RouteRules([]Route{rt("/team/**", get, "admin"), rt("/team/r-1", get, "porter")}, nil)
	if len(probs) != 1 || !strings.Contains(probs[0], "neither lies inside the other") {
		t.Errorf("a porter address inside an admin folder: %v", probs)
	}
}

// A webhook sits only in a public folder or outside every folder.
func TestWebhookPlacement(t *testing.T) {
	for _, c := range []struct {
		name   string
		routes []Route
		want   string
	}{
		{"inside an admin folder", []Route{rt("/admin/**", getPost, "admin"), rt("/admin/hook", post, "webhook")}, "the webhook /admin/hook lies inside /admin/** for admin"},
		{"inside the user root", []Route{rt("/**", get, "user"), rt("/hooks/mail", post, "webhook")}, "the webhook /hooks/mail lies inside /** for user"},
		{"in a public folder inside the user root", []Route{rt("/**", get, "user"), rt("/hooks/**", get, "public"), rt("/hooks/mail", post, "webhook")}, "the webhook /hooks/mail lies inside /** for user"},
		{"outside every folder", []Route{rt("/", get, "user"), rt("/hooks/mail", post, "webhook")}, ""},
		{"in a public folder", []Route{rt("/", get, "user"), rt("/hooks/**", get, "public"), rt("/hooks/mail", post, "webhook")}, ""},
	} {
		got := strings.Join(RouteRules(c.routes, nil), "\n")
		if c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// /notes and the folder /notes.json/** can name the same path, and neither
// contains the other: an admin address beside a user folder breaks rule 2
// only, and a user address beside an admin folder rules 1 and 2.
func TestRuleOneDirection(t *testing.T) {
	if got := rulesOf(RouteRules([]Route{rt("/notes.json/**", get, "user"), rt("/notes", get, "admin")}, nil)); fmt.Sprint(got) != "[2]" {
		t.Errorf("an admin address beside a user folder: rules %v, want [2]", got)
	}
	if got := rulesOf(RouteRules([]Route{rt("/notes.json/**", get, "admin"), rt("/notes", get, "user")}, nil)); fmt.Sprint(got) != "[1 2]" {
		t.Errorf("a user address beside an admin folder: rules %v, want [1 2]", got)
	}
}

func TestClassesMeet(t *testing.T) {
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
		if got := ClassesMeet(c.p, c.q); got != c.want {
			t.Errorf("%s and %s: %v, want %v", c.p, c.q, got, c.want)
		}
		if got := ClassesMeet(c.q, c.p); got != c.want {
			t.Errorf("%s and %s: %v, want %v", c.q, c.p, got, c.want)
		}
	}
}

func TestStems(t *testing.T) {
	for seg, want := range map[string]string{"report.json": "report", ".all.csv": ".all", ".well-known": ".well-known",
		"**": "**", "plain": "plain", "...": "...", "*.csv": "*"} {
		if got := stem(seg); got != want {
			t.Errorf("stem(%q) = %q, want %q", seg, got, want)
		}
	}
}

// Large files are decided quickly: deep addresses beside folders, and 300
// routes with a folder over all of them.
func TestLargeFiles(t *testing.T) {
	for n := 8; n <= 15; n++ {
		rs := []Route{
			rt(strings.Repeat("/a.b", n)+"/**", get, "admin"),
			rt(strings.Repeat("/a.b", n)+"/x", get, "admin"),
			rt(strings.Repeat("/a", n)+"/x", get, "user"),
		}
		start := time.Now()
		if probs := RouteRules(rs, nil); len(probs) != 0 {
			t.Errorf("depth %d: %v", n, probs)
		}
		if d := time.Since(start); d > time.Second {
			t.Errorf("depth %d took %v", n, d)
		}
	}
	var user, mixed []Route
	roles := []string{"user", "admin", "editor"}
	for i := range MaxRoutes - 1 {
		p := fmt.Sprintf("/l%d/m%d.e%d", i, i, i)
		user = append(user, rt(p, get, "user"))
		mixed = append(mixed, rt(p, get, roles[i%3]))
	}
	user = append(user, rt("/**", get, "user"))
	mixed = append(mixed, rt("/**", getPost, "public"))
	for name, rs := range map[string][]Route{"all user": user, "mixed": mixed} {
		start := time.Now()
		if probs := RouteRules(rs, nil); len(probs) != 0 {
			t.Errorf("300 routes, %s: %v", name, probs[:1])
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("300 routes, %s took %v", name, d)
		}
	}
}

func TestWebhookChecks(t *testing.T) {
	d := map[string]any{"data": map[string]any{"class": "none"}, "routes": []any{
		map[string]any{"path": "/hooks", "methods": []any{"POST"}, "who": "webhook"},
		map[string]any{"path": "/hooks.json", "methods": []any{"POST"}, "who": "webhook"},
		map[string]any{"path": "/about", "methods": []any{"GET"}, "who": "public"},
	}}
	routes := routesOf(d)
	hook := map[string]any{"path": "/hooks", "methods": []any{"POST"}, "check": "app", "why": "deliveries"}
	x := map[string]any{"grants": map[string]any{
		"webhooks": []any{hook, map[string]any{"path": "/hooks.json", "methods": []any{"POST"}, "check": "app", "why": "deliveries"}},
		"public":   []any{map[string]any{"path": "/about", "methods": []any{"GET"}, "why": "public page"}},
	}}
	if got := checkPair(d, x, "512m"); len(got) != 0 {
		t.Errorf("app and public grants: %v", got)
	}
	for _, decisions := range []map[string]any{nil, x} {
		if got := RouteRules(routes, decisions); len(got) != 0 {
			t.Errorf("webhooks sharing a stem: %v", got)
		}
		if got := Openings(routes, decisions); len(got) != 3 || got[0] || got[1] || got[2] {
			t.Errorf("webhook openings: %v", got)
		}
	}

	// Direct callers may supply decisions without going through the schema.
	for _, check := range []any{nil, map[string]any{"header": "X-Hook-Token"}} {
		if check == nil {
			delete(hook, "check")
		} else {
			hook["check"] = check
		}
		if got := checkPair(d, x, "512m"); len(got) != 1 || !strings.Contains(got[0], "/hooks, which must name check: app") {
			t.Errorf("grant with check %v: %v", check, got)
		}
		if got := RouteRules(routes, x); len(got) != 1 || !strings.Contains(got[0], "/hooks, which must name check: app") {
			t.Errorf("check %v: %v", check, got)
		}
		if got := Openings(routes, x); len(got) != len(routes) || got[0] || got[1] || got[2] {
			t.Errorf("openings with check %v: %v", check, got)
		}
	}
}

// Rule 3: a route that allows POST admits no more than every route on its
// pattern or on a folder around it, and a webhook admits only its own
// senders.
func TestPostIsNoMoreOpenThanAnyRouteAroundIt(t *testing.T) {
	for _, c := range []struct {
		name   string
		routes []Route
		rules  []int
	}{
		{"a user POST inside an admin POST folder", []Route{rt("/admin/**", post, "admin"), rt("/admin/x", post, "user")}, []int{3}},
		{"a public POST inside an admin POST folder", []Route{rt("/admin/**", post, "admin"), rt("/admin/x", post, "public")}, []int{3}},
		{"an admin POST inside a user POST folder", []Route{rt("/admin/**", post, "user"), rt("/admin/x", post, "admin")}, nil},
		{"a GET webhook inside a public POST folder", []Route{rt("/hooks/**", post, "public"), rt("/hooks/verify", get, "webhook")}, nil},
		{"a POST webhook inside a public folder", []Route{rt("/hooks/**", getPost, "public"), rt("/hooks/mail", post, "webhook")}, nil},
		{"a POST webhook inside a user folder", []Route{rt("/**", get, "user"), rt("/hooks/mail", post, "webhook")}, []int{3}},
	} {
		if got := rulesOf(RouteRules(c.routes, nil)); fmt.Sprint(got) != fmt.Sprint(c.rules) {
			t.Errorf("%s: refused by rules %v, want %v", c.name, got, c.rules)
		}
	}
}

// The counterexamples the Alloy model found, with the repairs of 16
// December 2026: two routes on one pattern are comparable, and a webhook's
// address carries no other route.
func TestRouteRuleRepairs(t *testing.T) {
	put, getPut := []string{"PUT"}, []string{"GET", "PUT"}
	for _, c := range []struct {
		name   string
		routes []Route
		want   string
	}{
		{"gap1-user-site", []Route{rt("/**", getPut, "user"), rt("/a", get, "admin"), rt("/a", put, "staff")}, "/a for admin and /a for staff share one pattern, and neither admits everyone"},
		{"gap1-public-folder", []Route{rt("/a/**", put, "public"), rt("/a/b", get, "admin"), rt("/a/b", put, "staff")}, "/a/b for admin and /a/b for staff share one pattern"},
		{"gap1-folder-pair", []Route{rt("/**", getPut, "user"), rt("/a/**", get, "admin"), rt("/a/**", put, "staff")}, "/a/** for admin and /a/** for staff share one pattern"},
		{"gap2-webhook-get", []Route{rt("/hooks/verify", get, "webhook"), rt("/hooks/verify", post, "admin")}, "the address of the webhook /hooks/verify carries another route, /hooks/verify for admin"},
		{"two webhooks on one address", []Route{rt("/hooks/verify", get, "webhook"), rt("/hooks/verify", post, "webhook")}, "the address of the webhook /hooks/verify carries another route, /hooks/verify for webhook"},
		{"control-comparable", []Route{rt("/**", get, "public"), rt("/a", get, "user"), rt("/a", post, "admin")}, ""},
	} {
		probs := RouteRules(c.routes, nil)
		got := strings.Join(probs, "\n")
		switch {
		case c.want == "" && len(probs) > 0:
			t.Errorf("%s: refused: %s", c.name, got)
		case c.want != "" && !strings.Contains(got, c.want):
			t.Errorf("%s: got %q, want a refusal containing %q", c.name, got, c.want)
		}
	}
}
