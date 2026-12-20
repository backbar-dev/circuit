package backbar

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/backbar-dev/circuit/access"
	"github.com/backbar-dev/circuit/backbar/declaration"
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
// A ServeMux pattern becomes an A3 pattern, which is an address or a folder
// (A3, revision 16): literal segments stay as they are, a final {$} is
// dropped, and / alone becomes /**. A final slash, or a {name} or
// {name...} segment anywhere, makes the pattern the folder of the literal
// segments before it, so /notes/{id}/edit becomes /notes/**. A route
// containing capitals must be an exact address without a trailing slash.
// A route registered without a method allows all six of A2.3's methods. Each level
// becomes a who:
//
//	access.Public        who: public
//	access.Webhook       who: webhook
//	access.Role(r)       who: r
//	access.UserOrNetwork who: user, readers: [person, network]
//	access.CardRole(r)   who: r, on a role that FormatRoles marks card: true
//
// A card page carries its label. card is never written in readers: Machine
// adds it to the routes of a card role and to a card page (revision 17). A
// webhook must be registered on an exact path, because a webhook is an
// address.
//
// The router's own GET /healthz is left out: the container's health check
// calls it directly and never through the proxy (A3), so it need not be
// declared. CompareRoutes accepts a file that declares it, for public.
// Routes that come out with the same pattern, who and readers are written
// as one, with their methods together. Two registrations that come out as
// the same pattern and method with different rules are refused, because A3
// cannot tell them apart: GET /a for a role and GET /a/{$} for public, or
// GET /requests/{id} for user and GET /requests/{id}/approve for a role,
// which would need a wildcard. The message names the folder to register
// the stricter routes under instead.
func FromRouter(routes []router.Route, cardPages map[string]string) ([]Route, error) {
	type key struct {
		path, who, readers, card string
		cardRole                 bool
	}
	type at struct{ path, method string }
	merged := map[key]map[string]bool{}
	seen := map[at]struct {
		k       key
		pattern string
	}{}
	// A page label belongs to the explicit GET at its A3 address. Look
	// ahead so a sibling method may come first, but a lone POST still fails.
	pageGET := map[string]bool{}
	if len(cardPages) > 0 {
		for _, r := range routes {
			if r.Method == "GET" && r.Level.AdmitsCards() {
				if p, err := a3Pattern(r.Path); err == nil {
					pageGET[p] = true
				}
			}
		}
	}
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
		if who == WhoWebhook && declaration.PatternKind(p) != declaration.KindAddress {
			problems = append(problems, fmt.Sprintf("%s: a webhook is an address, so register it on an exact path, such as POST /hooks/mail, and not on a pattern that ends in a slash or holds a {name} (A3)", r.Pattern))
			continue
		}
		label, card := cardPages[p]
		if card && r.Method != "" && r.Method != "GET" && pageGET[p] {
			label, card = "", false
		}
		if card {
			if !r.Level.AdmitsCards() {
				problems = append(problems, fmt.Sprintf("%s: %s is a card page, but its level %s does not admit cards", r.Pattern, p, r.Level))
				continue
			}
			if declaration.PatternKind(p) != declaration.KindAddress || len(methods) != 1 || methods[0] != "GET" {
				problems = append(problems, fmt.Sprintf("%s: a card page must be an exact GET route", r.Pattern))
				continue
			}
		}
		k := key{p, who, strings.Join(readers, ","), label, r.Level.IsCardRole()}
		if merged[k] == nil {
			merged[k] = map[string]bool{}
		}
		for _, m := range methods {
			if prev, ok := seen[at{p, m}]; ok && prev.k != k {
				problems = append(problems, fmt.Sprintf("%s and %s both become %s %s in A3's form, with different rules (who %s and who %s), and a role may change only at a folder or an address (A3). %s",
					prev.pattern, r.Pattern, m, p, prev.k.who, who, folderAdvice(prev.pattern, prev.k.who, r.Pattern, who)))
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
		r := Route{Path: k.path, Who: k.who, Readers: strings.Split(k.readers, ","), CardPage: k.card, cardRole: k.cardRole}
		for m := range ms {
			r.Methods = append(r.Methods, m)
		}
		sort.Slice(r.Methods, func(i, j int) bool { return methodRank(r.Methods[i]) < methodRank(r.Methods[j]) })
		out = append(out, r)
	}
	sortRoutes(out)
	// The routes the code registers are held to the same rules as a file
	// (A3, revision 16).
	if probs := declaration.RouteRules(ruleRoutes(out), nil); len(probs) > 0 {
		return nil, fmt.Errorf("the routes the app registers break A3's rules:\n  %s", strings.Join(probs, "\n  "))
	}
	return out, nil
}

// ruleRoutes is routes in the form declaration.RouteRules reads.
func ruleRoutes(routes []Route) []declaration.Route {
	out := make([]declaration.Route, len(routes))
	for i, r := range routes {
		out[i] = declaration.Route{Path: r.Path, Methods: r.Methods, Who: r.Who, Readers: r.Readers}
	}
	return out
}

// folderAdvice names the folder to register in place of two registrations,
// on ServeMux patterns pa and pb, that become one A3 pattern with different
// rules. The stricter routes belong to a role, when one of the two is for
// a role, and go under a folder named for it, such as /admin/requests/.
// Otherwise the advice is to register the routes as addresses.
func folderAdvice(pa, whoA, pb, whoB string) string {
	isRole := func(w string) bool { return w != WhoPublic && w != WhoWebhook && w != WhoUser && w != WhoPlatform }
	pattern, who := pb, whoB
	if !isRole(whoB) && isRole(whoA) {
		pattern, who = pa, whoA
	}
	if !isRole(who) {
		return fmt.Sprintf("Register the routes for who %s or who %s as addresses, or under folders of their own.", whoA, whoB)
	}
	path := pattern
	if i := strings.IndexByte(path, ' '); i >= 0 {
		path = path[i+1:]
	}
	lits := []string{who}
	for _, s := range strings.Split(strings.Trim(path, "/"), "/") {
		if s == "" || strings.HasPrefix(s, "{") {
			break
		}
		lits = append(lits, s)
	}
	f := strings.Join(lits, "/")
	return fmt.Sprintf("Register the routes for who %s under a folder of their own instead, such as /%s/, which A3 writes as /%s/**.", who, f, f)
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

// a3Pattern turns a ServeMux path into an A3 pattern: an address, or the
// folder of the literal segments before the first wildcard or a final
// slash.
func a3Pattern(path string) (string, error) {
	switch path {
	case "/":
		return "/**", nil
	case "/{$}":
		return "/", nil
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	var out []string
	folder, capitals := false, false
	for i, s := range parts {
		last := i == len(parts)-1
		switch {
		case last && s == "":
			folder = true // a final slash covers the subtree
		case last && s == "{$}":
			// an exact path; A3 ignores a final slash
		case strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}") && !strings.ContainsAny(s[1:len(s)-1], "{}"):
			folder = true // a wildcard: the folder of the segments before it
		case s == "":
			return "", fmt.Errorf("%s has an empty segment", path)
		case strings.ContainsAny(s, "{}"):
			return "", fmt.Errorf("%s has a wildcard inside a segment", path)
		default:
			if s == "." || s == ".." || !a3Literal.MatchString(s) {
				return "", fmt.Errorf("%s holds a character or segment that an A3 pattern does not allow: letters, digits and - . _ ~ only, and no . or .. segment", path)
			}
			capitals = capitals || s != strings.ToLower(s)
			if !folder {
				out = append(out, s)
			}
		}
	}
	// A final /{$} matches a slash in ServeMux. The proxy would reject
	// that slash on an address with capitals.
	if capitals && (folder || strings.HasSuffix(path, "/{$}")) {
		return "", fmt.Errorf("%s has capital letters. A3 allows them only in an exact address without a final slash", path)
	}
	if folder {
		out = append(out, "**")
	}
	p := "/" + strings.Join(out, "/")
	if len(out) > 0 && strings.EqualFold(out[0], "_backbar") {
		return "", fmt.Errorf("%s is under /_backbar, which the sign-in service keeps", path)
	}
	if len(out) > 16 {
		return "", fmt.Errorf("%s exceeds the A3 limit of 16 segments", path)
	}
	return p, nil
}

// A literal Go segment cannot stand for an A3 folder. Only a subtree or
// a wildcard in the registration supplies the final **.
var a3Literal = regexp.MustCompile("^[A-Za-z0-9._~-]+$")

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

// CompareRoutes lists every difference between the routes backbar.yaml
// declares and the routes the app registers, one line each, by pattern and
// method. It compares who, readers and the card page; max_body, download
// and websocket are the proxy's, and the router does not know them.
//
// A declared GET /healthz agrees with the router's own health check when
// it is for public.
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

// CardRoles lists, in order, the roles whose routes the app registers with
// access.CardRole, which backbar.yaml marks card: true (revision 17).
func CardRoles(registered []Route) []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range registered {
		if r.cardRole && !seen[r.Who] {
			seen[r.Who] = true
			out = append(out, r.Who)
		}
	}
	sort.Strings(out)
	return out
}

// CompareCardRoles lists every route the app registers with
// access.CardRole for a role that backbar.yaml does not mark card: true,
// and every route of a role marked card: true that the app registers
// without access.CardRole. Every route of a card role is registered with
// access.CardRole, so a role whose routes mix the two is refused route by
// route.
func CompareCardRoles(f *File, registered []Route) []string {
	card := map[string]bool{}
	for _, r := range f.Roles {
		card[r.Name] = r.Card
	}
	var out []string
	for _, r := range registered {
		where := strings.Join(r.Methods, ", ") + " " + r.Path
		switch {
		case r.cardRole && !card[r.Who]:
			out = append(out, fmt.Sprintf("%s: the app registers it with access.CardRole(%q), and backbar.yaml does not mark the role %s card: true", where, r.Who, r.Who))
		case !r.cardRole && card[r.Who]:
			out = append(out, fmt.Sprintf("%s: backbar.yaml marks the role %s card: true, and the app registers this route with access.Role(%q), which refuses cards; register every route of a card role with access.CardRole(%q)", where, r.Who, r.Who, r.Who))
		}
	}
	return out
}

// FormatRoles writes backbar.yaml's roles key for the roles the routes
// name, with card: true on each card role, and each label from f when f
// declares the role, or the role's name otherwise.
func FormatRoles(f *File, registered []Route) string {
	labels := map[string]string{}
	if f != nil {
		for _, r := range f.Roles {
			labels[r.Name] = r.Label
		}
	}
	card := map[string]bool{}
	for _, r := range CardRoles(registered) {
		card[r] = true
	}
	var names []string
	seen := map[string]bool{}
	for _, r := range registered {
		switch r.Who {
		case WhoUser, WhoPublic, WhoWebhook, WhoPlatform:
			continue
		}
		if !seen[r.Who] {
			seen[r.Who] = true
			names = append(names, r.Who)
		}
	}
	if len(names) == 0 {
		return ""
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString("roles:\n")
	for _, n := range names {
		label := labels[n]
		if label == "" {
			label = n
		}
		q, _ := json.Marshal(label)
		fmt.Fprintf(&b, "  - { name: %s, label: %s", n, q)
		if card[n] {
			b.WriteString(", card: true")
		}
		b.WriteString(" }\n")
	}
	return b.String()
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
	if diff := append(CompareRoutes(f.Routes, got), CompareCardRoles(f, got)...); len(diff) > 0 {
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
