package backbar

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/backbar-dev/circuit/access"
	"github.com/backbar-dev/circuit/router"
)

// methodOrder is A2.3's order of methods, which FromRouter writes.
var methodOrder = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}

func methodRank(m string) int {
	for i, x := range methodOrder {
		if x == m {
			return i
		}
	}
	return len(methodOrder)
}

// FromRouter writes the routes a router registered in A3's form, so that an
// author can check them against backbar.yaml. cardPages maps each card
// page's path to its label, as the routes in backbar.yaml give them.
//
// A ServeMux pattern becomes an A3 pattern segment by segment: {name}
// becomes *, a final {name...} or a final slash becomes **, a final {$} is
// dropped, and / alone becomes /**. A route registered without a method
// allows all six of A2.3's methods. Each level becomes a who:
//
//	access.Public        who: public
//	access.Webhook       who: webhook
//	access.Role(r)       who: r
//	access.UserOrNetwork who: user, readers: [person, network]
//	access.CardRole(r)   who: r, readers: [person, card]
//
// A card page also admits card readers and carries its label.
//
// The router's own GET /healthz is left out: the container's health check
// calls it directly and never through the proxy (A3), so it need not be
// declared. CompareRoutes accepts a file that declares it, for public.
// Routes that come out with the same pattern, who and readers are written
// as one, with their methods together. Two registrations that come out as
// the same pattern and method with different rules, such as GET /a for a
// role and GET /a/{$} for public, are refused, because A3 cannot tell them
// apart.
func FromRouter(routes []router.Route, cardPages map[string]string) ([]Route, error) {
	type key struct{ path, who, readers, card string }
	type at struct{ path, method string }
	merged := map[key]map[string]bool{}
	seen := map[at]struct {
		k       key
		pattern string
	}{}
	var problems []string
	for _, r := range routes {
		if r.Method == "GET" && r.Path == "/healthz" && r.Level.Anonymous() && !r.Level.IsWebhook() {
			continue
		}
		p, err := a3Pattern(r.Path)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		methods, err := a3Methods(r.Method)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", r.Pattern, err))
			continue
		}
		who, readers := whoOf(r.Level)
		label, card := cardPages[p]
		if card {
			if !r.Level.AdmitsCards() {
				problems = append(problems, fmt.Sprintf("%s: %s is a card page, but its level %s does not admit cards", r.Pattern, p, r.Level))
				continue
			}
			if strings.Contains(p, "*") || len(methods) != 1 || methods[0] != "GET" {
				problems = append(problems, fmt.Sprintf("%s: a card page must be an exact GET route", r.Pattern))
				continue
			}
			if !slices.Contains(readers, ReaderCard) {
				readers = append(readers, ReaderCard)
			}
		}
		k := key{p, who, strings.Join(readers, ","), label}
		if merged[k] == nil {
			merged[k] = map[string]bool{}
		}
		for _, m := range methods {
			if prev, ok := seen[at{p, m}]; ok && prev.k != k {
				problems = append(problems, fmt.Sprintf("%s and %s both become %s %s in A3's form, with different rules (who %s and who %s); register one of them", prev.pattern, r.Pattern, m, p, prev.k.who, who))
				continue
			}
			seen[at{p, m}] = struct {
				k       key
				pattern string
			}{k, r.Pattern}
			merged[k][m] = true
		}
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("the routes cannot be written in A3's form:\n  %s", strings.Join(problems, "\n  "))
	}
	out := make([]Route, 0, len(merged))
	for k, ms := range merged {
		r := Route{Path: k.path, Who: k.who, Readers: strings.Split(k.readers, ","), CardPage: k.card}
		for m := range ms {
			r.Methods = append(r.Methods, m)
		}
		sort.Slice(r.Methods, func(i, j int) bool { return methodRank(r.Methods[i]) < methodRank(r.Methods[j]) })
		out = append(out, r)
	}
	sortRoutes(out)
	if probs := wildcardsAcrossFolders(out); len(probs) > 0 {
		return nil, fmt.Errorf("the routes cannot be written in A3's form:\n  %s", strings.Join(probs, "\n  "))
	}
	// The routes the code registers are held to the same rules as a file
	// (A3, revision 15).
	if probs := checkPatterns(out); len(probs) > 0 {
		return nil, fmt.Errorf("the routes the app registers break A3's rules:\n  %s", strings.Join(probs, "\n  "))
	}
	return out, nil
}

// wildcardsAcrossFolders refuses a registered wildcard route whose who or
// readers differ from a route on the folder around it (B15). A role changes
// only at a folder or an address, so the message names the folder to
// register instead: the wildcard's literal segments as a folder of their
// own, or, when those are the enclosing folder's own, the same segments
// under the role's name.
func wildcardsAcrossFolders(rs []Route) []string {
	var out []string
	seen := map[string]bool{}
	for i := range rs {
		w := &rs[i]
		if shapeOf(w.Path) != shapeWildcard {
			continue
		}
		folder, depth := "", -1
		for j := range rs {
			f := rs[j].Path
			if shapeOf(f) == shapeFolder && f != w.Path && containsWritten(f, w.Path) && len(segsOf(f)) > depth {
				folder, depth = f, len(segsOf(f))
			}
		}
		if folder == "" {
			continue
		}
		for j := range rs {
			f := &rs[j]
			if f.Path != folder || f.Who == w.Who && superset(f.Readers, w.Readers) && superset(w.Readers, f.Readers) {
				continue
			}
			if seen[w.Path+"\x00"+folder] {
				continue
			}
			seen[w.Path+"\x00"+folder] = true
			out = append(out, fmt.Sprintf("%s (who %s) is a wildcard route inside %s (who %s), and a role may change only at a folder or an address (A3, rule 1). %s",
				w.Path, w.Who, folder, f.Who, folderAdvice(w, folder)))
		}
	}
	return out
}

// folderAdvice names the folder to register in place of wildcard route w
// inside folder.
func folderAdvice(w *Route, folder string) string {
	var lits []string
	for _, s := range segsOf(w.Path) {
		if strings.Contains(s, "*") {
			break
		}
		lits = append(lits, s)
	}
	if len(lits) > len(segsOf(folder))-1 {
		return fmt.Sprintf("Register the routes for who %s under the folder /%s/ instead, which A3 writes as /%s/**.", w.Who, strings.Join(lits, "/"), strings.Join(lits, "/"))
	}
	if w.Who != WhoPublic && w.Who != WhoWebhook && w.Who != WhoUser {
		p := strings.Join(append([]string{w.Who}, lits...), "/")
		return fmt.Sprintf("Register the routes for who %s under a folder of their own instead, such as /%s/, which A3 writes as /%s/**.", w.Who, p, p)
	}
	return fmt.Sprintf("Register the routes for who %s under a folder of their own instead, or register %s's routes as addresses in place of the folder.", w.Who, folder)
}

func sortRoutes(rs []Route) {
	sort.Slice(rs, func(i, j int) bool {
		if rs[i].Path != rs[j].Path {
			return rs[i].Path < rs[j].Path
		}
		if rs[i].Who != rs[j].Who {
			return rs[i].Who < rs[j].Who
		}
		return methodRank(rs[i].Methods[0]) < methodRank(rs[j].Methods[0])
	})
}

func whoOf(l access.Level) (who string, readers []string) {
	switch {
	case l.IsWebhook():
		return WhoWebhook, []string{ReaderPerson}
	case l.Anonymous():
		return WhoPublic, []string{ReaderPerson}
	case l.AdmitsCards() && !l.IsCardRole(): // access.UserOrNetwork
		return WhoUser, []string{ReaderPerson, ReaderNetwork}
	case l.IsCardRole():
		// The app admits the card role's cards, so the file must too.
		return l.RoleName(), []string{ReaderPerson, ReaderCard}
	}
	return l.RoleName(), []string{ReaderPerson}
}

func a3Methods(m string) ([]string, error) {
	switch m {
	case "":
		return append([]string(nil), methodOrder...), nil
	case "GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS":
		return []string{m}, nil
	case "HEAD":
		return nil, fmt.Errorf("register GET, which A3 counts as GET and HEAD, rather than HEAD alone")
	}
	return nil, fmt.Errorf("A3 has no method %s", m)
}

// a3Pattern turns a ServeMux path into an A3 pattern.
func a3Pattern(path string) (string, error) {
	switch path {
	case "/":
		return "/**", nil
	case "/{$}":
		return "/", nil
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	var out []string
	for i, s := range parts {
		last := i == len(parts)-1
		switch {
		case last && s == "":
			out = append(out, "**") // a final slash covers the subtree
		case last && s == "{$}":
			// an exact path; A3 ignores a final slash
		case strings.HasPrefix(s, "{") && strings.HasSuffix(s, "...}"):
			out = append(out, "**")
		case strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}"):
			out = append(out, "*")
		case s == "":
			return "", fmt.Errorf("%s has an empty segment", path)
		case strings.ContainsAny(s, "{}"):
			return "", fmt.Errorf("%s has a wildcard inside a segment", path)
		case s != strings.ToLower(s):
			return "", fmt.Errorf("%s has capital letters; A3 writes every literal segment in lower case", path)
		default:
			out = append(out, s)
		}
	}
	p := "/" + strings.Join(out, "/")
	if strings.HasPrefix(p, "/_backbar/") || p == "/_backbar" {
		return "", fmt.Errorf("%s is under /_backbar, which the sign-in service keeps", path)
	}
	if !a3PatternRe.MatchString(p) {
		return "", fmt.Errorf("%s holds a character or segment that an A3 pattern does not allow: letters, digits and - . _ ~ only, and no . or .. segment", path)
	}
	return p, nil
}

// a3PatternRe is the schema's $defs/pattern.
var a3PatternRe = regexp.MustCompile(`^/$|^(/([a-z0-9_~-][a-z0-9._~-]*|\.[a-z0-9_~-][a-z0-9._~-]*|\.\.[a-z0-9._~-]+|\*))*(/\*\*|/\*(\.[a-z0-9_~-]+)+)?$`)

// CardPages returns the card page labels the file declares, by path, for
// FromRouter.
func (f *File) CardPages() map[string]string {
	out := map[string]string{}
	for _, r := range f.Routes {
		if r.CardPage != "" {
			out[r.Path] = r.CardPage
		}
	}
	return out
}

// HealthPath is the router's own health check, which it serves to anyone.
const HealthPath = "/healthz"

// suffixRoute matches a pattern whose final segment is *.ext.
var suffixRoute = regexp.MustCompile(`^(.*/)\*(\.[a-z0-9_~-]+)+$`)

// CompareRoutes lists every difference between the routes backbar.yaml
// declares and the routes the app registers, one line each, by pattern and
// method. It compares who, readers and the card page; max_body, download
// and websocket are the proxy's, and the router does not know them.
//
// Two declarations have no ServeMux form, and are compared as follows:
//   - A declared final *.ext, such as /c/*.ics, agrees with a registered
//     final {name}, /c/*, with the same rules, when the file does not
//     declare /c/* for that method. The proxy sends the app only the paths
//     the file declares, so the wider registration serves no more.
//   - A declared GET /healthz agrees with the router's own health check
//     when it is for public.
func CompareRoutes(declared, registered []Route) []string {
	type at struct{ path, method string }
	type rule struct{ who, readers, card string }
	index := func(rs []Route) map[at]rule {
		m := map[at]rule{}
		for _, r := range rs {
			readers := append([]string(nil), r.Readers...)
			if len(readers) == 0 {
				readers = []string{ReaderPerson}
			}
			sort.Strings(readers)
			for _, meth := range r.Methods {
				m[at{r.Path, meth}] = rule{r.Who, strings.Join(readers, ","), r.CardPage}
			}
		}
		return m
	}
	d, g := index(declared), index(registered)
	if _, ok := g[at{HealthPath, "GET"}]; !ok {
		if _, ok := d[at{HealthPath, "GET"}]; ok {
			g[at{HealthPath, "GET"}] = rule{WhoPublic, ReaderPerson, ""}
		}
	}
	// A declared suffix route takes its rule from the registered wildcard
	// it narrows; that wildcard is then not reported as undeclared.
	narrowed := map[at]bool{}
	for k := range d {
		m := suffixRoute.FindStringSubmatch(k.path)
		if m == nil {
			continue
		}
		if _, ok := g[k]; ok {
			continue
		}
		w := at{m[1] + "*", k.method}
		if _, declaredWide := d[w]; declaredWide {
			continue
		}
		if gr, ok := g[w]; ok {
			g[k] = gr
			narrowed[w] = true
		}
	}
	for w := range narrowed {
		delete(g, w)
	}
	var keys []at
	for k := range d {
		keys = append(keys, k)
	}
	for k := range g {
		if _, ok := d[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].path != keys[j].path {
			return keys[i].path < keys[j].path
		}
		return methodRank(keys[i].method) < methodRank(keys[j].method)
	})
	var out []string
	for _, k := range keys {
		dr, inD := d[k]
		gr, inG := g[k]
		switch {
		case !inG:
			out = append(out, fmt.Sprintf("%s %s: backbar.yaml declares it for %s, and the app registers no such route", k.method, k.path, dr.who))
		case !inD:
			out = append(out, fmt.Sprintf("%s %s: the app registers it for %s, and backbar.yaml does not declare it", k.method, k.path, gr.who))
		case dr != gr:
			out = append(out, fmt.Sprintf("%s %s: backbar.yaml says who %s, readers [%s]%s; the app says who %s, readers [%s]%s",
				k.method, k.path, dr.who, dr.readers, cardNote(dr.card), gr.who, gr.readers, cardNote(gr.card)))
		}
	}
	return out
}

func cardNote(label string) string {
	if label == "" {
		return ""
	}
	return ", card page " + label
}

// CheckRouter compares the routes rt registers with the routes f declares,
// and returns an error that lists every difference. An app's test calls it,
// so that a route added in code and not in backbar.yaml, or the other way
// round, fails the build:
//
//	f, err := backbar.LoadDir("../..")
//	...
//	if err := backbar.CheckRouter(srv.Routes(), f); err != nil {
//		t.Fatal(err)
//	}
func CheckRouter(rt *router.Router, f *File) error {
	got, err := FromRouter(rt.Routes(), f.CardPages())
	if err != nil {
		return err
	}
	if diff := CompareRoutes(f.Routes, got); len(diff) > 0 {
		return fmt.Errorf("the app's routes differ from backbar.yaml:\n  %s", strings.Join(diff, "\n  "))
	}
	return nil
}

// FormatRoutes writes routes as backbar.yaml's routes key, one route to a
// line in YAML's flow form, as A2.4 writes them. readers is left out when
// it is [person], the default.
func FormatRoutes(routes []Route) string {
	var b strings.Builder
	b.WriteString("routes:\n")
	for _, r := range routes {
		fmt.Fprintf(&b, "  - { path: %s, methods: [%s], who: %s", r.Path, strings.Join(r.Methods, ", "), r.Who)
		if !(len(r.Readers) == 1 && r.Readers[0] == ReaderPerson) && len(r.Readers) > 0 {
			fmt.Fprintf(&b, ", readers: [%s]", strings.Join(r.Readers, ", "))
		}
		if r.CardPage != "" {
			q, _ := json.Marshal(r.CardPage)
			fmt.Fprintf(&b, ", card_page: %s", q)
		}
		if r.MaxBody != "" {
			fmt.Fprintf(&b, ", max_body: %s", r.MaxBody)
		}
		if r.Download {
			b.WriteString(", download: true")
		}
		if r.WebSocket {
			b.WriteString(", websocket: true")
		}
		b.WriteString(" }\n")
	}
	return b.String()
}
