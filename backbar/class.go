package backbar

import (
	"fmt"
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
// This file ports the file check of the bench's render13.py, which is the
// reference: the proxy's matching forms, its order, the sample paths of each
// class, and the comparison. The check works on sample paths, as the bench
// does, because the classes are infinite.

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

// stemOf is the stem of a final segment: report.json is report, *.csv is *,
// and any other segment is itself.
func stemOf(seg string) string {
	switch {
	case strings.HasPrefix(seg, "*."):
		return "*"
	case seg == "*" || seg == "**":
		return seg
	}
	if i := strings.Index(seg, "."); i > 0 {
		return seg[:i]
	}
	return seg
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

// chosen is the route the proxy answers a request with: the first pattern in
// order that one of its routes matches, then the route on it that allows the
// method and matches. It is nil for 405 or the fallback, which reach no route.
func (t *classTable) chosen(path, method string) *classRoute {
	for _, p := range t.order {
		rs := t.by[p]
		hit := false
		for _, r := range rs {
			if r.form.MatchString(path) {
				hit = true
				break
			}
		}
		if !hit {
			continue
		}
		for _, r := range rs {
			if r.methods[method] && r.form.MatchString(path) {
				return r
			}
		}
		return nil
	}
	return nil
}

// classPaths samples the request paths of pattern p's class: its stem, the
// stem with each format suffix, and each with and without one final slash.
// Wildcards take "x" and the literals other patterns place there; suffixes
// are .json, an empty one, and every suffix a pattern names.
func (t *classTable) classPaths(p string) []string {
	segs := segsOf(p)
	if len(segs) == 0 {
		return []string{"/"}
	}
	exts := map[string]bool{".json": true, ".": true}
	for _, q := range t.order {
		qs := segsOf(q)
		last := ""
		if len(qs) > 0 {
			last = qs[len(qs)-1]
		}
		if i := strings.Index(last, "."); i >= 0 {
			exts[last[i:]] = true
			exts[last[strings.LastIndex(last, "."):]] = true
		}
	}
	extList := sortedKeys(exts)
	choices := func(i int, s string) []string {
		if !(s == "*" || s == "**" || strings.HasPrefix(s, "*.")) {
			return []string{s}
		}
		lits := map[string]bool{"x": true}
		for _, q := range t.order {
			qs := segsOf(q)
			if len(qs) > i && !strings.Contains(qs[i], "*") {
				lits[qs[i]] = true
				lits[stemOf(qs[i])] = true
			}
		}
		return sortedKeys(lits)
	}
	// The heads are the product of the choices for every segment but the
	// last, in order, at most 64 of them.
	heads := [][]string{{}}
	for i, s := range segs[:len(segs)-1] {
		var next [][]string
		for _, h := range heads {
			for _, c := range choices(i, s) {
				next = append(next, append(append([]string{}, h...), c))
			}
		}
		heads = next
	}
	if len(heads) > 64 {
		heads = heads[:64]
	}
	last := segs[len(segs)-1]
	out := map[string]bool{}
	for _, h := range heads {
		base := "/" + strings.Join(h, "/")
		if len(h) > 0 {
			base += "/"
		}
		var tails []string
		if last == "**" {
			b := strings.TrimRight(base, "/")
			root := b
			if root == "" {
				root = "/"
			}
			tails = append(tails, root)
			for _, e := range extList {
				tails = append(tails, b+e)
			}
			cs := choices(len(segs)-1, "**")
			for _, c := range cs {
				tails = append(tails, b+"/"+c)
			}
			for _, c := range cs {
				for _, e := range extList {
					tails = append(tails, b+"/"+c+e)
				}
			}
		} else {
			names := []string{stemOf(last)}
			if names[0] == "*" {
				names = choices(len(segs)-1, "*")
			}
			for _, n := range names {
				tails = append(tails, base+n)
			}
			for _, n := range names {
				for _, e := range extList {
					tails = append(tails, base+n+e)
				}
			}
		}
		for _, x := range tails {
			out[x] = true
			if x != "/" {
				out[x+"/"] = true
			}
		}
	}
	return sortedKeys(out)
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// checkClasses applies the class rule. admits is admitsEvery; a test passes
// the comparison reversed, to show that the shared examples would catch the
// reversal.
func checkClasses(routes []Route, admits func(a, b *Route) bool) []string {
	t, err := newClassTable(routes)
	if err != nil {
		return []string{err.Error()}
	}
	every := map[string]bool{}
	for _, q := range t.order {
		for _, x := range t.classPaths(q) {
			every[x] = true
		}
	}
	paths := sortedKeys(every)
	stems := map[string]*regexp.Regexp{}
	var probs []string
	seen := map[string]bool{}
	for _, r := range t.all {
		stem, ok := stems[r.Path]
		if !ok {
			stem = regexp.MustCompile(formRe(stemPattern(r.Path), false, true))
			stems[r.Path] = stem
		}
		methods := map[string]bool{"POST": true}
		others := false
		for m := range r.methods {
			methods[m] = true
			if m != "POST" {
				others = true
			}
		}
		ms := sortedKeys(methods)
		for _, x := range paths {
			if !stem.MatchString(x) {
				continue
			}
			own := writtenPath(r.Path, x)
			for _, m := range ms {
				c := t.chosen(x, m)
				carve := c != nil && (own || containsWritten(r.Path, c.Path))
				// Under the route's own method, a pattern the route contains
				// as written is the author's carve-out. A POST there still
				// names the route's other methods, so it is checked unless
				// the route allows none.
				if carve && r.methods[m] && (m != "POST" || !others) {
					continue
				}
				if c == nil || c == r || admits(r.Route, c.Route) {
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
		}
	}
	return probs
}
