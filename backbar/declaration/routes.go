package declaration

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// This file ports A3's route rules (revision 17) from Machine's
// backbarlib.py: route_rules, openings and the comparisons they make. Each
// compares patterns, with no probes. A pattern is an address, of literal
// segments, or a folder, of literal segments then /**. A webhook is a
// public route with a check: an address, counted as public.
//
//   - A webhook sits only inside a public folder or outside every folder,
//     and its address carries no other route.
//     1. A role changes only at a folder or an address.
//     2. Addresses and folders in the same folder whose names share a stem
//     share one rule.
//     3. A route that allows POST admits no more than every other route on
//     its pattern, or on a folder that contains it; here a webhook admits
//     only its own senders.
//     4. An opening contains no route, apart from the opening folder's own
//     address with the same rule, readers and methods. It is judged once
//     the rules above hold.

// Route is one route as the rules read it.
type Route struct {
	Path    string
	Methods []string
	Who     string
	// Readers is the route's readers, or nil for the default, [person].
	Readers []string
}

func routesOf(d map[string]any) []Route {
	var out []Route
	for _, r := range maps(d["routes"]) {
		rt := Route{Path: strOf(r["path"]), Methods: strs(r["methods"]), Who: strOf(r["who"])}
		if has(r, "readers") {
			rt.Readers = strs(r["readers"])
			if rt.Readers == nil {
				rt.Readers = []string{}
			}
		}
		out = append(out, rt)
	}
	return out
}

func (r *Route) readers() []string {
	if r.Readers == nil {
		return []string{"person"}
	}
	return slices.Sorted(slices.Values(r.Readers))
}

func (r *Route) name() string { return r.Path + " for " + r.Who }

var literalSegment = regexp.MustCompile(`^[A-Za-z0-9._~-]+$`)

func segs(p string) []string {
	if p == "/" {
		return nil
	}
	return strings.Split(strings.Trim(p, "/"), "/")
}

// Pattern kinds (A3).
const (
	KindAddress  = "address"
	KindFolder   = "folder"
	KindWildcard = "wildcard"
)

// PatternKind is a pattern's kind: an address of literal segments, a
// folder of literal segments then /**, or a wildcard, any other pattern.
func PatternKind(p string) string {
	ss := segs(p)
	lit := func(xs []string) bool {
		for _, x := range xs {
			if !literalSegment.MatchString(x) {
				return false
			}
		}
		return true
	}
	if len(ss) > 0 && ss[len(ss)-1] == "**" && p == strings.ToLower(p) && lit(ss[:len(ss)-1]) {
		return KindFolder
	}
	if lit(ss) {
		return KindAddress
	}
	return KindWildcard
}

// stem is the stem of a final segment: its leading dots, then the text up
// to the next dot (A3). report.json is report, .all.csv is .all,
// .well-known is itself, and *.csv is *.
func stem(seg string) string {
	if seg == "*" || seg == "**" {
		return seg
	}
	if strings.HasPrefix(seg, "*.") {
		return "*"
	}
	rest := strings.TrimLeft(seg, ".")
	lead := len(seg) - len(rest)
	if rest == "" {
		return seg
	}
	first, _, _ := strings.Cut(rest, ".")
	return seg[:lead] + first
}

func stemPattern(p string) string {
	if p == "/" {
		return p
	}
	ss := strings.Split(strings.Trim(p, "/"), "/")
	ss[len(ss)-1] = stem(ss[len(ss)-1])
	return "/" + strings.Join(ss, "/")
}

// containsWritten reports whether every path of pattern small, as written,
// is a path of pattern big, as written.
func containsWritten(big, small string) bool {
	b, t := segs(big), segs(small)
	for i, x := range b {
		if x == "**" {
			return len(t) >= i
		}
		if i >= len(t) || t[i] == "**" {
			return false
		}
		y := t[i]
		if x == y || x == "*" {
			continue
		}
		if strings.HasPrefix(x, "*.") && i == len(b)-1 && (strings.HasSuffix(y, x[1:]) && !strings.HasPrefix(y, "*") || y == x) {
			continue
		}
		return false
	}
	return len(t) == len(b)
}

// classSeg is one segment of a pattern's class: a literal, folded to lower
// case, with a format suffix allowed when suffix is set, or any segment.
type classSeg struct {
	any    bool
	text   string
	suffix bool
}

type classAlt struct {
	segs []classSeg
	tail bool // one or more segments follow
}

func classAlternatives(p string) []classAlt {
	ss := segs(stemPattern(p))
	if len(ss) > 0 && ss[len(ss)-1] == "**" {
		var pre []classSeg
		for _, x := range ss[:len(ss)-1] {
			if x == "*" {
				pre = append(pre, classSeg{any: true})
			} else {
				pre = append(pre, classSeg{text: strings.ToLower(x)})
			}
		}
		alts := []classAlt{{pre, true}, {pre, false}}
		if n := len(pre); n > 0 && !pre[n-1].any {
			last := append(slices.Clone(pre[:n-1]), classSeg{text: pre[n-1].text, suffix: true})
			alts = append(alts, classAlt{last, false})
		}
		return alts
	}
	var out []classSeg
	for i, x := range ss {
		if x == "*" {
			out = append(out, classSeg{any: true})
		} else {
			out = append(out, classSeg{text: strings.ToLower(x), suffix: i == len(ss)-1})
		}
	}
	return []classAlt{{out, false}}
}

func segmentsMeet(a, b classSeg) bool {
	if a.any || b.any {
		return true
	}
	return a.text == b.text || a.suffix && strings.HasPrefix(b.text, a.text+".") || b.suffix && strings.HasPrefix(a.text, b.text+".")
}

func alternativesMeet(a, b classAlt) bool {
	switch {
	case !a.tail && !b.tail && len(a.segs) != len(b.segs):
		return false
	case a.tail && !b.tail && len(b.segs) < len(a.segs)+1:
		return false
	case b.tail && !a.tail && len(a.segs) < len(b.segs)+1:
		return false
	}
	for i := 0; i < len(a.segs) && i < len(b.segs); i++ {
		if !segmentsMeet(a.segs[i], b.segs[i]) {
			return false
		}
	}
	return true
}

// ClassesMeet reports A3's rule 1 question: whether two patterns can name
// the same path, segment by segment, final segments compared by stem, in
// any case.
func ClassesMeet(p, q string) bool {
	for _, a := range classAlternatives(p) {
		for _, b := range classAlternatives(q) {
			if alternativesMeet(a, b) {
				return true
			}
		}
	}
	return false
}

// ruleContext is backbarlib's _route_context: the webhook checks the
// decisions file grants, by path and method.
type ruleContext struct {
	checks map[[2]string]string
}

func newRuleContext(x map[string]any) ruleContext {
	c := ruleContext{checks: map[[2]string]string{}}
	for _, e := range maps(mapOf(x["grants"])["webhooks"]) {
		check := canonical(e["check"])
		for _, m := range expandMethods(strs(e["methods"])) {
			c.checks[[2]string{strOf(e["path"]), m}] = check
		}
	}
	return c
}

// canonical is a value as JSON with its keys sorted, to compare two checks.
func canonical(v any) string {
	b, _ := json.Marshal(v) // encoding/json sorts the keys of a map
	return string(b)
}

var appCheck = canonical("app")

// checkOf is the check as written, or "" with ok false when the route is
// not a webhook or no grant names it, as when backbar.yaml is read alone.
func (c ruleContext) checkOf(r *Route) (string, bool) {
	if r.Who != "webhook" {
		return "", false
	}
	found := map[string]bool{}
	known := false
	for _, m := range expandMethods(r.Methods) {
		v, ok := c.checks[[2]string{r.Path, m}]
		found[v] = true
		known = known || ok
	}
	if !known {
		return "", false
	}
	out := make([]string, 0, len(found))
	for v := range found {
		out = append(out, v)
	}
	sort.Strings(out)
	return strings.Join(out, "\x00"), true
}

// ruleOf is what two overlapping routes must share: who, readers and the
// check. A header check holds a secret of its own for each grant, so its
// path is part of it; check: app is compared alone.
func (c ruleContext) ruleOf(r *Route) string {
	check, ok := c.checkOf(r)
	rule := "\x01"
	if ok {
		rule = check
		if check != appCheck {
			rule = r.Path + "\x02" + check
		}
	}
	return r.Who + "\x00" + strings.Join(r.readers(), ",") + "\x00" + rule
}

func superset(a, b []string) bool {
	for _, x := range b {
		if !slices.Contains(a, x) {
			return false
		}
	}
	return true
}

// admitsAll reports whether route a admits every request that route b
// admits (A3). A webhook counts as public here.
func (c ruleContext) admitsAll(a, b *Route) bool {
	aw, bw := a.Who, b.Who
	if aw == "webhook" {
		aw = "public"
	}
	if bw == "webhook" {
		bw = "public"
	}
	if bw == "platform" || aw == "public" {
		return true
	}
	if aw == "platform" {
		return false
	}
	wider := superset(a.readers(), b.readers())
	if aw == bw {
		// Neither is a webhook here, so neither has a check.
		return wider
	}
	return aw == "user" && bw != "public" && bw != "user" && wider
}

// admitsAllForPost is rule 3's comparison, where a webhook admits only its
// own senders: a public route admits them, and so does a webhook with the
// same check.
func (c ruleContext) admitsAllForPost(a, b *Route) bool {
	if a.Who != "webhook" && b.Who != "webhook" {
		return c.admitsAll(a, b)
	}
	if b.Who == "platform" {
		return true
	}
	if a.Who == "webhook" {
		if b.Who != "webhook" {
			return false
		}
		ca, oka := c.checkOf(a)
		cb, okb := c.checkOf(b)
		return oka == okb && ca == cb
	}
	return a.Who == "public"
}

func (c ruleContext) isOpening(routes []Route, i int) bool {
	r := &routes[i]
	for j := range routes {
		o := &routes[j]
		if j != i && c.ruleOf(o) != c.ruleOf(r) && ClassesMeet(r.Path, o.Path) &&
			(o.Path == r.Path || containsWritten(o.Path, r.Path)) && !c.admitsAll(o, r) {
			return true
		}
	}
	return false
}

// servingRoutes excludes platform denials and addresses that never reach
// the app. Among literal addresses with one stem, the first non-opening
// owns all remaining spellings, even for methods that receive a 405.
func servingRoutes(d map[string]any) []map[string]any {
	if len(listOf(d["routes"])) > MaxRoutes {
		return nil // already refused by the file check
	}
	routes := routesOf(d)
	// Rule 2 gives siblings a common access rule. Keep one index per
	// address even when its methods are split across several routes.
	addresses := make(map[string]int)
	for i, r := range routes {
		if r.Who != "platform" && r.Who != "public" && r.Who != "webhook" &&
			r.Path == strings.ToLower(r.Path) && PatternKind(r.Path) == KindAddress {
			addresses[r.Path] = i
		}
	}
	siblings := make(map[string][]string)
	for path := range addresses {
		key := stemPattern(path)
		siblings[key] = append(siblings[key], path)
	}
	c := newRuleContext(nil)
	hidden := make(map[string]bool)
	for _, paths := range siblings {
		if len(paths) < 2 {
			continue
		}
		// Machine orders literal addresses longest first, then lexically.
		sort.Slice(paths, func(i, j int) bool {
			if len(paths[i]) != len(paths[j]) {
				return len(paths[i]) > len(paths[j])
			}
			return paths[i] < paths[j]
		})
		for i, path := range paths {
			if !c.isOpening(routes, addresses[path]) {
				for _, later := range paths[i+1:] {
					hidden[later] = true
				}
				break
			}
		}
	}
	return slices.DeleteFunc(maps(d["routes"]), func(r map[string]any) bool {
		return r["who"] == "platform" || hidden[strOf(r["path"])]
	})
}

// Openings reports, for each route of a declaration, whether it is an
// opening (A3): it admits someone that a route on its pattern, or on a
// folder that contains it, does not admit. decisions may be nil.
func Openings(routes []Route, decisions map[string]any) []bool {
	c := newRuleContext(decisions)
	out := make([]bool, len(routes))
	for i := range routes {
		out[i] = c.isOpening(routes, i)
	}
	return out
}

// RouteRules applies A3's rules to routes, with the webhook checks the
// decisions file grants, which may be nil. Each problem is one line.
func RouteRules(routes []Route, decisions map[string]any) []string {
	c := newRuleContext(decisions)
	var out []string
	bad := func(format string, a ...any) { out = append(out, fmt.Sprintf(format, a...)) }

	var order []string
	by := map[string][]int{}
	for i := range routes {
		p := routes[i].Path
		if _, ok := by[p]; !ok {
			order = append(order, p)
		}
		by[p] = append(by[p], i)
	}
	for i := range routes {
		r := &routes[i]
		if r.Who != "webhook" {
			continue
		}
		for j := range routes {
			o := &routes[j]
			if PatternKind(o.Path) == KindFolder && o.Who != "public" && containsWritten(o.Path, r.Path) {
				bad("routes: the webhook %s lies inside %s; a webhook sits only inside a public folder or outside every folder, because a POST to it can name, through _method, any action the framework keeps on that path (A3).", r.Path, o.name())
				break
			}
		}
	}
	for _, p := range order {
		rs := by[p]
		hook := -1
		for _, i := range rs {
			if routes[i].Who == "webhook" {
				hook = i
				break
			}
		}
		if hook >= 0 && len(rs) > 1 {
			var others []string
			for _, i := range rs {
				if i != hook {
					others = append(others, routes[i].name())
				}
			}
			bad("routes: the address of the webhook %s carries another route, %s; a webhook's address carries no other route, because a POST to the address can name the webhook's method through _method without the webhook's secret (A3).", p, strings.Join(others, ", "))
		}
		for x, i := range rs {
			for _, j := range rs[x+1:] {
				r, o := &routes[i], &routes[j]
				if r.Who == "webhook" || o.Who == "webhook" || c.ruleOf(r) == c.ruleOf(o) {
					continue
				}
				if !c.admitsAll(r, o) && !c.admitsAll(o, r) {
					bad("routes: %s and %s share one pattern, and neither admits everyone the other admits, so each would count as an opening against the other (A3, rule 1).", r.name(), o.name())
				}
			}
		}
	}
	pats := slices.Sorted(slices.Values(order))
	for x, p := range pats {
		for _, q := range pats[x+1:] {
			kp, kq := PatternKind(p), PatternKind(q)
			if !ClassesMeet(p, q) {
				continue
			}
			// The proxy must refuse every other spelling before trying a folder.
			if kp == KindAddress && kq == KindAddress && (p != strings.ToLower(p) || q != strings.ToLower(q)) {
				bad("routes: %s and %s overlap. An address with capitals reserves its whole class (A3).", p, q)
				continue
			}
			for _, i := range by[p] {
				for _, j := range by[q] {
					r, o := &routes[i], &routes[j]
					if c.ruleOf(r) == c.ruleOf(o) {
						continue
					}
					ok := false
					for _, pair := range []struct {
						a, b *Route
						k    string
					}{{r, o, kp}, {o, r, kq}} {
						a, b := pair.a, pair.b
						inside := a.Path != b.Path && containsWritten(b.Path, a.Path)
						if (pair.k == KindAddress || inside) && c.admitsAll(b, a) {
							ok = true // a admits no more than b
						}
						if inside && c.admitsAll(a, b) {
							ok = true // a is an opening in b
						}
					}
					if !ok {
						bad("routes: %s and %s can name the same path, and neither lies inside the other as a stricter route or an opening; a role changes only at a folder or an address (A3, rule 1).", r.name(), o.name())
					}
				}
			}
		}
	}
	type groupKey struct{ parent, stem string }
	var groupOrder []groupKey
	groups := map[groupKey][]string{}
	for _, p := range order {
		ss := segs(p)
		kind := PatternKind(p)
		if kind == KindWildcard || len(ss) == 0 || kind == KindFolder && len(ss) == 1 {
			continue
		}
		leaf, parent := ss[len(ss)-1], ss[:len(ss)-1]
		if kind == KindFolder {
			leaf, parent = ss[len(ss)-2], ss[:len(ss)-2]
		}
		k := groupKey{strings.Join(parent, "\x00"), stem(leaf)}
		if _, ok := groups[k]; !ok {
			groupOrder = append(groupOrder, k)
		}
		groups[k] = append(groups[k], p)
	}
	for _, k := range groupOrder {
		ps := groups[k]
		rules := map[string]bool{}
		for _, p := range ps {
			for _, i := range by[p] {
				rules[c.ruleOf(&routes[i])] = true
			}
		}
		if len(ps) > 1 && len(rules) > 1 {
			bad("routes: %s differ only in a suffix, so they share one who, readers and check (A3, rule 2).", strings.Join(slices.Sorted(slices.Values(ps)), ", "))
		}
	}
	for i := range routes {
		r := &routes[i]
		if !slices.Contains(expandMethods(r.Methods), "POST") {
			continue
		}
		for j := range routes {
			q := &routes[j]
			if j == i || !(q.Path == r.Path || PatternKind(q.Path) == KindFolder && containsWritten(q.Path, r.Path)) {
				continue
			}
			if !c.admitsAllForPost(q, r) {
				bad("routes: %s allows POST and admits more than %s, which covers it, and a POST can name through _method any action the framework keeps there (A3, rule 3).", r.name(), q.name())
			}
		}
	}
	if len(out) > 0 {
		return out
	}

	for i := range routes {
		o := &routes[i]
		if PatternKind(o.Path) != KindFolder || !c.isOpening(routes, i) {
			continue
		}
		own := strings.TrimSuffix(o.Path, "/**")
		if own == "" {
			own = "/"
		}
		for j := range routes {
			r := &routes[j]
			if r.Path == own && c.ruleOf(r) == c.ruleOf(o) && sameSet(expandMethods(r.Methods), expandMethods(o.Methods)) {
				continue // the opening folder's own address, with its rule and methods
			}
			if r.Path != o.Path && containsWritten(o.Path, r.Path) {
				bad("routes: %s lies inside %s, an opening, and an opening contains no route, because the route's loose spellings would be answered by the opening (A3, rule 4).", r.name(), o.name())
			}
		}
	}
	return out
}

func sameSet(a, b []string) bool {
	return superset(a, b) && superset(b, a)
}
