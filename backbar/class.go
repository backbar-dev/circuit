package backbar

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
)

// The class rule (revision 13, A3, with addendum 1's J1 direction).
//
// Rails, Express and several other frameworks route a path, the same path
// with a format suffix, and either with one final slash, to one action. A
// route's class is every path its pattern reaches in that way. No path in a
// route's class, requested with a method the route allows or with POST, may
// be answered by a route that admits more than the first route: the first
// route must admit every request that the answering route admits.
//
// This file ports the file check of the bench's render13.py as addendum 2
// fixed it, which is the reference: the proxy's matching forms and order,
// and the pairwise check. The check takes the routes two at a time, builds
// probe paths from the two patterns' own literals, with no cap, in lower
// and upper case, and asks which route the proxy's order gives each probe.
// Its work is counted, each pair's probes before any is built, and a file
// whose count passes ClassBudget is refused. Addendum 3 adds three whole-
// segment spellings of case and a limit of 16 segments to a pattern.

// unreserved is the set of characters an open pattern's wildcards cover.
const unreserved = `A-Za-z0-9._~-`

// litRe is a literal for a regular expression, with each dot made literal.
func litRe(s string) string { return strings.ReplaceAll(s, ".", "[.]") }

// foldRe is a literal that matches any ASCII case.
func foldRe(s string) string {
	var b strings.Builder
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
			lo, up := strings.ToLower(string(c)), strings.ToUpper(string(c))
			b.WriteString("[" + lo + up + "]")
		case c == '.':
			b.WriteString("[.]")
		default:
			b.WriteRune(c)
		}
	}
	return b.String()
}

// segsOf splits a pattern or path into its segments; "/" has none.
func segsOf(p string) []string {
	if p == "/" {
		return nil
	}
	return strings.Split(strings.Trim(p, "/"), "/")
}

// formRe is the proxy's matching form for a route's pattern (render13.py's
// form). An open route matches its exact case, and its wildcards cover only
// unreserved characters. A role route folds ASCII case, and its final
// literal, or the base of its final **, also covers a format suffix.
func formRe(p string, open, suffix bool) string {
	const q = `([?].*)?$`
	if p == "/" {
		return "^/" + q
	}
	segs := segsOf(p)
	out := ""
	for i, s := range segs {
		last := i == len(segs)-1
		switch {
		case s == "**":
			switch {
			case open:
				return "^" + out + `(/[` + unreserved + `]+)*/?` + q
			case out != "" && suffix:
				return "^" + out + `([.][^/?]*/?|/[^?]*)?` + q
			default:
				return "^" + out + `(/[^?]*)?` + q
			}
		case s == "*":
			if open {
				out += `/[` + unreserved + `]+`
			} else {
				out += `/[^/?]+`
			}
		case strings.HasPrefix(s, "*.") && last:
			if open {
				out += `/[` + unreserved + `]*` + litRe(s[1:])
			} else {
				out += `/[^/?]*` + foldRe(s[1:])
			}
		default:
			if open {
				out += "/" + litRe(s)
			} else {
				out += "/" + foldRe(s)
				if last && suffix {
					out += `([.][^/?]*)?`
				}
			}
		}
	}
	return "^" + out + "/?" + q
}

// stemOf is the stem of a final segment: its leading dots, then the text up
// to the next dot (addendum 2, F30-4). report.json is report, .all.csv is
// .all, .well-known is itself, *.csv is *, and * and ** are themselves.
func stemOf(seg string) string {
	switch {
	case seg == "*" || seg == "**":
		return seg
	case strings.HasPrefix(seg, "*."):
		return "*"
	}
	rest := strings.TrimLeft(seg, ".")
	if rest == "" {
		return seg
	}
	lead := seg[:len(seg)-len(rest)]
	if i := strings.Index(rest, "."); i >= 0 {
		rest = rest[:i]
	}
	return lead + rest
}

// stemPattern is p with its final segment replaced by that segment's stem.
func stemPattern(p string) string {
	segs := segsOf(p)
	if len(segs) == 0 {
		return p
	}
	segs[len(segs)-1] = stemOf(segs[len(segs)-1])
	return "/" + strings.Join(segs, "/")
}

// writtenPath reports whether x is a path of pattern p as written: lower
// case, * one segment, ** the rest, *.ext one segment with that suffix, and
// one final slash ignored, with no case folding and no format suffix.
func writtenPath(p, x string) bool {
	if x != "/" && strings.HasSuffix(x, "/") {
		x = x[:len(x)-1]
	}
	ps, xs := segsOf(p), segsOf(x)
	for i, s := range ps {
		if s == "**" {
			return len(xs) >= i
		}
		if i >= len(xs) {
			return false
		}
		switch {
		case s == "*":
		case strings.HasPrefix(s, "*.") && i == len(ps)-1:
			if !strings.HasSuffix(xs[i], s[1:]) || len(xs[i]) <= len(s)-1 {
				return false
			}
		case xs[i] != s:
			return false
		}
	}
	return len(xs) == len(ps)
}

// containsWritten reports whether every path of pattern small, as written,
// is a path of pattern big, as written.
func containsWritten(big, small string) bool {
	b, t := segsOf(big), segsOf(small)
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

// everyMethod is what [any] stands for.
var everyMethod = []string{"DELETE", "GET", "HEAD", "OPTIONS", "PATCH", "POST", "PUT"}

// expandMethods is the set of methods a route allows: [any] is every method,
// and GET includes HEAD.
func expandMethods(ms []string) map[string]bool {
	out := map[string]bool{}
	if len(ms) == 1 && ms[0] == "any" {
		for _, m := range everyMethod {
			out[m] = true
		}
		return out
	}
	for _, m := range ms {
		out[m] = true
		if m == "GET" {
			out["HEAD"] = true
		}
	}
	return out
}

// admitsEvery reports whether route a admits every request that route b
// admits (A3): a is public; or b is platform; or a has b's who, at least
// b's readers and the same check; or a is for user, b is for a role, and a
// has at least b's readers. Two webhook routes on different patterns never
// have the same check, because each holds its own secret. The grant holds
// the check, so Circuit takes two webhook routes on one pattern to share it,
// and Machine compares the grant.
func admitsEvery(a, b *Route) bool {
	switch {
	case b.Who == WhoPlatform || a.Who == WhoPublic:
		return true
	case a.Who == WhoPlatform:
		return false
	case a.Who == b.Who:
		return superset(a.Readers, b.Readers) && (a.Who != WhoWebhook || a.Path == b.Path)
	}
	return a.Who == WhoUser && b.Who != WhoPublic && b.Who != WhoWebhook && b.Who != WhoUser && superset(a.Readers, b.Readers)
}

// superset reports whether a holds every member of b. An empty list stands
// for [person], the default.
func superset(a, b []string) bool {
	if len(a) == 0 {
		a = []string{ReaderPerson}
	}
	if len(b) == 0 {
		b = []string{ReaderPerson}
	}
	seen := map[string]bool{}
	for _, x := range a {
		seen[x] = true
	}
	for _, x := range b {
		if !seen[x] {
			return false
		}
	}
	return true
}

// ClassBudget is the most work the class rule may do for one file: the
// pairs it considers, the probes it builds, and each comparison of a probe
// with a route while finding the probe's answer (addendum 2, F31-2).
const ClassBudget = 20_000_000

// ClassBudgetMessage is the refusal of a file that passes ClassBudget.
const ClassBudgetMessage = "The routes are too many or too intricate to check: the class rule's work passed its limit of 20,000,000 comparisons."

// classRoute is a route with its compiled matching form.
type classRoute struct {
	*Route
	form    *regexp.Regexp
	methods map[string]bool
}

// classTable is an app's routes, grouped by pattern in the proxy's order.
type classTable struct {
	order []string
	by    map[string][]*classRoute
	all   []*classRoute
}

func openWho(who string) bool { return who == WhoPublic || who == WhoWebhook }

func newClassTable(routes []Route) (*classTable, error) {
	t := &classTable{by: map[string][]*classRoute{}}
	for i := range routes {
		r := &routes[i]
		re, err := regexp.Compile(formRe(r.Path, openWho(r.Who), true))
		if err != nil {
			return nil, fmt.Errorf("%s: %v", r.Path, err)
		}
		cr := &classRoute{r, re, expandMethods(r.Methods)}
		if _, ok := t.by[r.Path]; !ok {
			t.order = append(t.order, r.Path)
		}
		t.by[r.Path] = append(t.by[r.Path], cr)
		t.all = append(t.all, cr)
	}
	// The proxy's order (A3, "Order"): exact paths first, then more literal
	// characters, then a pattern without ** before one with it, then by text.
	// No pattern is moved for a format suffix.
	sort.SliceStable(t.order, func(i, j int) bool {
		a, b := t.order[i], t.order[j]
		if x, y := strings.Contains(a, "*"), strings.Contains(b, "*"); x != y {
			return !x
		}
		if x, y := literalChars(a), literalChars(b); x != y {
			return x > y
		}
		if x, y := strings.Contains(a, "**"), strings.Contains(b, "**"); x != y {
			return !x
		}
		return a < b
	})
	return t, nil
}

// answer is the route the proxy answers a request with: the first pattern in
// order that one of its routes matches, then the route on it that allows the
// method. It is nil for 405 or the fallback, which reach no route. Each
// comparison of the path with a route counts as one unit of work.
func (t *classTable) answer(path, method string, work *int) *classRoute {
	for _, p := range t.order {
		hit := false
		for _, r := range t.by[p] {
			*work++
			if r.form.MatchString(path) {
				hit = true
				if r.methods[method] {
					return r
				}
			}
		}
		if hit {
			return nil
		}
	}
	return nil
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// mayMeet is a cheap test that pattern c can reach a path of r's class: no
// index where both are literal with different stems, ignoring case, and
// lengths that a ** can bridge. A false is exact; a true is checked.
func mayMeet(r, c string) bool {
	rs, cs := segsOf(stemPattern(r)), segsOf(c)
	for i := 0; i < len(rs) && i < len(cs); i++ {
		a, b := rs[i], cs[i]
		if a == "**" || b == "**" {
			return true
		}
		if strings.Contains(a, "*") || strings.Contains(b, "*") {
			continue
		}
		last := i == len(rs)-1 || i == len(cs)-1
		if last {
			if !strings.EqualFold(stemOf(a), stemOf(b)) {
				return false
			}
		} else if !strings.EqualFold(a, b) {
			return false
		}
	}
	return len(rs) == len(cs) || (len(rs) > 0 && rs[len(rs)-1] == "**") || (len(cs) > 0 && cs[len(cs)-1] == "**")
}

// MaxSegments is the most segments a pattern may have (addendum 3, G-2).
const MaxSegments = 16

// probePlan holds the choices that make up a pair's probes, and their
// count, without building any.
type probePlan struct {
	rs, cs []string
	heads  [][]string
	lasts  [][]string // nil stands for no last segment, under a final **
	exts   []string
	n      int
}

// planProbes is render13.py's _plan: a wildcard of r's stem pattern takes
// c's literal at that index, that literal's stem, or fresh, a value no
// pattern names; a final ** takes each prefix of c's remaining segments,
// and fresh. The count is the product of the choices, times the tails, the
// suffixes plus one, the two slash forms and the three case spellings.
func planProbes(r, c string, exts []string, fresh string) probePlan {
	pl := probePlan{rs: segsOf(stemPattern(r)), cs: segsOf(c), exts: exts}
	if len(pl.rs) == 0 {
		pl.n = 1
		return pl
	}
	at := func(i int, s string) []string {
		if s != "*" {
			return []string{s}
		}
		vals := map[string]bool{fresh: true}
		if i < len(pl.cs) {
			o := pl.cs[i]
			switch {
			case !strings.Contains(o, "*"):
				vals[o] = true
				vals[stemOf(o)] = true
			case strings.HasPrefix(o, "*."):
				vals[fresh+o[1:]] = true
			}
		}
		return sortedKeys(vals)
	}
	for i, s := range pl.rs[:len(pl.rs)-1] {
		pl.heads = append(pl.heads, at(i, s))
	}
	last := pl.rs[len(pl.rs)-1]
	if last == "**" {
		var tail []string
		for i := len(pl.rs) - 1; i < len(pl.cs); i++ {
			o := pl.cs[i]
			switch {
			case strings.HasPrefix(o, "*."):
				tail = append(tail, fresh+o[1:])
			case strings.Contains(o, "*"):
				tail = append(tail, fresh)
			default:
				tail = append(tail, o)
			}
		}
		pl.lasts = append(pl.lasts, nil)
		for k := 1; k <= len(tail); k++ {
			pl.lasts = append(pl.lasts, tail[:k])
		}
		pl.lasts = append(pl.lasts, []string{fresh})
	} else {
		for _, n := range at(len(pl.rs)-1, last) {
			pl.lasts = append(pl.lasts, []string{n})
		}
	}
	pl.n = len(pl.lasts) * (1 + len(exts)) * 2 * 3
	for _, h := range pl.heads {
		pl.n = satMul(pl.n, len(h))
	}
	return pl
}

// satAdd adds without passing the largest int.
func satAdd(a, b int) int {
	if b > math.MaxInt-a {
		return math.MaxInt
	}
	return a + b
}

// satMul multiplies without passing the largest int.
func satMul(a, b int) int {
	if a != 0 && b > math.MaxInt/a {
		return math.MaxInt
	}
	return a * b
}

// eachProbe yields a plan's probes one at a time, in render13.py's order,
// and stops when yield returns false. Case is applied by whole segments in
// three spellings (addendum 3, G-1): as written; every segment in upper
// case; and upper case wherever c has a bare wildcard, or lies beyond c's
// final **, and as written elsewhere.
func (pl probePlan) eachProbe(yield func(string) bool) {
	if len(pl.rs) == 0 {
		yield("/")
		return
	}
	cWild := func(i int) bool {
		if i < len(pl.cs) {
			return pl.cs[i] == "*" || pl.cs[i] == "**"
		}
		return len(pl.cs) > 0 && pl.cs[len(pl.cs)-1] == "**"
	}
	idx := make([]int, len(pl.heads))
	for {
		h := make([]string, len(pl.heads))
		for i := range pl.heads {
			h[i] = pl.heads[i][idx[i]]
		}
		for _, t := range pl.lasts {
			parts := append(append([]string{}, h...), t...)
			if len(parts) == 0 {
				if !yield("/") {
					return
				}
				continue
			}
			for _, e := range append([]string{""}, pl.exts...) {
				for _, shape := range []byte{'w', 'U', 'C'} {
					q := make([]string, len(parts))
					for i, x := range parts {
						if shape == 'U' || (shape == 'C' && cWild(i)) {
							q[i] = strings.ToUpper(x)
						} else {
							q[i] = x
						}
					}
					suffix := e
					if shape == 'U' {
						suffix = strings.ToUpper(e)
					}
					v := "/" + strings.Join(q, "/") + suffix
					if !yield(v) || !yield(v+"/") {
						return
					}
				}
			}
		}
		// The next combination, the last head varying fastest, as
		// itertools.product does.
		i := len(idx) - 1
		for ; i >= 0; i-- {
			idx[i]++
			if idx[i] < len(pl.heads[i]) {
				break
			}
			idx[i] = 0
		}
		if i < 0 {
			return
		}
	}
}

// lastSeg is a pattern's final segment, "" for /.
func lastSeg(p string) string { return p[strings.LastIndex(p, "/")+1:] }

// checkClasses applies the class rule pair by pair. admits is admitsEvery; a
// test passes the comparison reversed, to show that the tests would catch
// the reversal.
func checkClasses(routes []Route, admits func(a, b *Route) bool) []string {
	probs, _ := classWork(routes, admits, ClassBudget)
	return probs
}

// classWork is checkClasses with its budget given, returning the work done.
func classWork(routes []Route, admits func(a, b *Route) bool, budget int) ([]string, int) {
	for _, r := range routes {
		if n := len(segsOf(r.Path)); n > MaxSegments {
			return []string{fmt.Sprintf("%s: a pattern has %d segments, and at most %d are allowed (A3)", r.Path, n, MaxSegments)}, 0
		}
	}
	t, err := newClassTable(routes)
	if err != nil {
		return []string{err.Error()}, 0
	}
	// The suffixes: .json, an empty one, and each suffix a pattern names,
	// from its first dot after any leading dots and from its last.
	extSet := map[string]bool{".json": true, ".": true}
	lits := map[string]bool{}
	for _, q := range t.order {
		l := lastSeg(q)
		if strings.Contains(strings.TrimLeft(l, "."), ".") {
			extSet["."+strings.SplitN(l, ".", 2)[1]] = true
			extSet[l[strings.LastIndex(l, "."):]] = true
		}
		for _, x := range segsOf(q) {
			lits[strings.ToUpper(x)] = true
		}
	}
	exts := sortedKeys(extSet)
	fresh := "q0z"
	for lits[strings.ToUpper(fresh)] {
		fresh += "z"
	}
	// The form keyed by pattern is that of the last route declared on it,
	// as in the reference.
	forms := map[string]*regexp.Regexp{}
	for _, r := range t.all {
		forms[r.Path] = r.form
	}
	work := 0
	var probs []string
	seen := map[string]bool{}
	for _, r := range t.all {
		rcls := regexp.MustCompile(formRe(stemPattern(r.Path), false, true))
		methods := map[string]bool{"POST": true}
		others := false
		for m := range r.methods {
			methods[m] = true
			if m != "POST" {
				others = true
			}
		}
		ms := sortedKeys(methods)
		for _, c := range t.all {
			work++
			if c == r || admits(r.Route, c.Route) || !mayMeet(r.Path, c.Path) {
				continue
			}
			ends := []string{lastSeg(r.Path), lastSeg(c.Path)}
			pex := map[string]bool{".json": true, ".": true}
			for _, e := range exts {
				for _, end := range ends {
					if strings.HasSuffix(strings.ToLower(end), strings.ToLower(e)) {
						pex[e] = true
					}
				}
			}
			cf := forms[c.Path]
			plan := planProbes(r.Path, c.Path, sortedKeys(pex), fresh)
			// Counted before any probe is built (addendum 3, G-2).
			work = satAdd(work, plan.n)
			if work > budget {
				return append(probs, ClassBudgetMessage), work
			}
			over := false
			plan.eachProbe(func(x string) bool {
				if work > budget {
					over = true
					return false
				}
				if !cf.MatchString(x) || !rcls.MatchString(x) {
					return true
				}
				own := writtenPath(r.Path, x)
				for _, m := range ms {
					if t.answer(x, m, &work) != c {
						continue
					}
					// Under the route's own method, a pattern the route
					// contains as written is the author's carve-out. A POST
					// there still names the route's other methods, so it is
					// checked unless the route allows none.
					carve := own || containsWritten(r.Path, c.Path)
					if carve && r.methods[m] && (m != "POST" || !others) {
						continue
					}
					key := r.Path + "\x00" + c.Path + "\x00" + c.Who
					if seen[key] {
						continue
					}
					seen[key] = true
					probs = append(probs, fmt.Sprintf("%s (who %s): %s %s is in its class and is answered by %s (who %s), which admits requests that %s does not; a path a framework routes to the same action, with a format suffix or a final slash, or a POST that names another method, must not reach a route that admits more (A3, the class rule)",
						r.Path, r.Who, m, x, c.Path, c.Who, r.Path))
				}
				return true
			})
			if over {
				return append(probs, ClassBudgetMessage), work
			}
		}
	}
	return probs, work
}
