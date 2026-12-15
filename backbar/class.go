package backbar

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// The route rules of revision 15 (A3, option C).
//
// A request's owner is the address it names, if a route declares that
// address; otherwise the deepest folder it falls under; otherwise a
// wildcard route in no folder. The owner's routes decide its role, so the
// file check needs no probes and no budget. It compares patterns segment by
// segment, with three rules:
//
//  1. A role changes only at a folder or an address. Two routes whose
//     patterns can name the same path have the same who, readers and check,
//     unless both are folders, or one is an address that admits no more
//     than the other route or that the other route contains as written.
//  2. Addresses and folders in one folder whose names have the same stem
//     share one who, readers and check.
//  3. A route that allows POST admits no more than any route on its
//     pattern, or on a folder that contains it, which allows another
//     method.
//
// This file ports the file check of the bench's render15.py, which is the
// reference.

// MaxSegments is the most segments a pattern may have (A3).
const MaxSegments = 16

// segText is a literal segment: lower case, from letters, digits and
// - . _ ~.
var segText = regexp.MustCompile(`^[a-z0-9._~-]+$`)

// segsOf splits a pattern or path into its segments; "/" has none.
func segsOf(p string) []string {
	if p == "/" {
		return nil
	}
	return strings.Split(strings.Trim(p, "/"), "/")
}

// The three shapes of a pattern.
const (
	shapeAddress  = "address"  // literal segments, or / itself
	shapeFolder   = "folder"   // literal segments, then /**
	shapeWildcard = "wildcard" // any other pattern with * in it
)

// shapeOf is a pattern's shape (render15.py's kind).
func shapeOf(p string) string {
	ss := segsOf(p)
	literal := func(ss []string) bool {
		for _, s := range ss {
			if !segText.MatchString(s) {
				return false
			}
		}
		return true
	}
	if len(ss) > 0 && ss[len(ss)-1] == "**" && literal(ss[:len(ss)-1]) {
		return shapeFolder
	}
	if literal(ss) {
		return shapeAddress
	}
	return shapeWildcard
}

// checkPatternSyntax refuses a pattern that is not an address, a folder or
// a wildcard route: a wildcard is a whole segment *, a final **, or a final
// *.ext, and every other segment is a literal.
func checkPatternSyntax(p string) error {
	if p == "/" {
		return nil
	}
	if !strings.HasPrefix(p, "/") {
		return fmt.Errorf("%s: a pattern starts with / (A3)", p)
	}
	parts := strings.Split(p[1:], "/")
	if len(parts) > MaxSegments {
		return fmt.Errorf("%s: a pattern has %d segments, and at most %d are allowed (A3)", p, len(parts), MaxSegments)
	}
	for i, s := range parts {
		last := i == len(parts)-1
		switch {
		case s == "":
			return fmt.Errorf("%s: a pattern has no empty segment (A3)", p)
		case segText.MatchString(s), s == "*", last && s == "**":
		case last && strings.HasPrefix(s, "*.") && segText.MatchString(s[2:]):
		case s == "**":
			return fmt.Errorf("%s: ** may be only the final segment, which makes the pattern a folder (A3)", p)
		case strings.Contains(s, "*"):
			return fmt.Errorf("%s: a wildcard is a whole segment *, a final /**, or a final *.ext, so %s is refused (A3)", p, s)
		default:
			return fmt.Errorf("%s: the segment %s is not written in lower case from letters, digits and - . _ ~ (A3)", p, s)
		}
	}
	return nil
}

// stemOf is the stem of a final segment: its leading dots, then the text up
// to the next dot. report.json is report, .all.csv is .all, .well-known is
// itself, *.csv is *, and * and ** are themselves.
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
// has at least b's readers. Checks are compared as render15.py's
// admits_all compares them, raw (see webhookCheck).
func admitsEvery(a, b *Route) bool {
	switch {
	case b.Who == WhoPlatform || a.Who == WhoPublic:
		return true
	case a.Who == WhoPlatform:
		return false
	case a.Who == b.Who:
		return superset(a.Readers, b.Readers) && webhookCheck(a) == webhookCheck(b)
	}
	return a.Who == WhoUser && b.Who != WhoPublic && b.Who != WhoWebhook && b.Who != WhoUser && superset(a.Readers, b.Readers)
}

// webhookCheck is a route's check as the rules compare it. A route that is
// not a webhook has none. A webhook whose check the caller gave has that
// check. A webhook whose check is unknown, as in a backbar.yaml read alone,
// is taken to have check: app, the grant under which the rules refuse
// least: the same routes may be valid or refused according to the decisions
// file alone (Machine's webhook-checks and webhook-header-stems examples), so
// Circuit refuses only what every grant would refuse, and Machine, which
// reads the grants, refuses the rest.
func webhookCheck(r *Route) string {
	switch {
	case r.Who != WhoWebhook:
		return ""
	case r.check != "":
		return r.check
	}
	return "app"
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

// ruleOf is a route's who, readers and check, which rules 1 and 2 compare
// (render15.py's req). A header check is compared together with its path,
// because each grant holds its own secret; check: app is compared alone.
func ruleOf(r *Route) string {
	rd := append([]string(nil), r.Readers...)
	if len(rd) == 0 {
		rd = []string{ReaderPerson}
	}
	sort.Strings(rd)
	check := webhookCheck(r)
	if check != "" && check != "app" {
		check = r.Path + "\x00" + check
	}
	return r.Who + "\x00" + strings.Join(rd, ",") + "\x00" + check
}

// A segMatcher is one segment of a pattern's class, as cexact.py models
// it: a literal in any ASCII case, with a format suffix when it is the
// final one; any one segment; or a segment ending in a suffix.
type segMatcher struct {
	kind   byte // 'l' literal, '*' any one segment, 'e' a suffix
	text   string
	suffix bool
}

func (m segMatcher) match(v string) bool {
	switch m.kind {
	case '*':
		return v != "" && !strings.ContainsAny(v, "/?")
	case 'e':
		return len(v) >= len(m.text) && asciiFold(v[len(v)-len(m.text):], m.text) && !strings.ContainsAny(v, "/?")
	}
	if asciiFold(v, m.text) {
		return true
	}
	return m.suffix && len(v) > len(m.text) && asciiFold(v[:len(m.text)], m.text) && v[len(m.text)] == '.' && !strings.ContainsAny(v, "/?")
}

// asciiFold compares two strings, folding ASCII letters only.
func asciiFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

// A classAlt is one alternative of a pattern's class: fixed segments, then,
// with tail, one or more further segments of any kind.
type classAlt struct {
	segs []segMatcher
	tail bool
}

// classOf is the class of a pattern, as cexact.lang gives it with cls: the
// stem pattern, folded, with a format suffix on its final literal. A folder
// stands for its own address, that address with a format suffix, and
// everything beneath it.
func classOf(p string) []classAlt {
	ss := segsOf(stemPattern(p))
	one := func(s string, suffix bool) segMatcher {
		switch {
		case s == "*":
			return segMatcher{kind: '*'}
		case strings.HasPrefix(s, "*."):
			return segMatcher{kind: 'e', text: s[1:]}
		}
		return segMatcher{kind: 'l', text: s, suffix: suffix}
	}
	if len(ss) > 0 && ss[len(ss)-1] == "**" {
		pre := ss[:len(ss)-1]
		ms := make([]segMatcher, len(pre))
		for i, s := range pre {
			if s == "*" {
				ms[i] = segMatcher{kind: '*'}
			} else {
				ms[i] = segMatcher{kind: 'l', text: s}
			}
		}
		out := []classAlt{{segs: ms, tail: true}}
		if n := len(ms); n > 0 && ms[n-1].kind == 'l' {
			sfx := append([]segMatcher(nil), ms...)
			sfx[n-1].suffix = true
			out = append(out, classAlt{segs: sfx})
		}
		return append(out, classAlt{segs: ms})
	}
	ms := make([]segMatcher, len(ss))
	for i, s := range ss {
		ms[i] = one(s, i == len(ss)-1)
	}
	return []classAlt{{segs: ms}}
}

// at is the matcher of alternative a at segment i of an n-segment path, or
// false when a cannot have n segments.
func (a classAlt) at(n, i int) (segMatcher, bool) {
	if !a.tail {
		if n != len(a.segs) {
			return segMatcher{}, false
		}
		return a.segs[i], true
	}
	if n < len(a.segs)+1 {
		return segMatcher{}, false
	}
	if i < len(a.segs) {
		return a.segs[i], true
	}
	return segMatcher{kind: '*'}, true
}

// candidates are the segment texts that decide whether the matchers at one
// position meet (cexact.candidates): each literal and suffix, combined, in
// lower and upper case, and a value no pattern names.
func candidates(ms []segMatcher) []string {
	c := map[string]bool{"q0z": true, "Q0Z": true, "q0z%20": true}
	var lits, exts []string
	for _, m := range ms {
		switch m.kind {
		case 'l':
			lits = append(lits, m.text)
		case 'e':
			exts = append(exts, m.text)
		}
	}
	up := strings.ToUpper
	for _, s := range lits {
		c[s], c[up(s)], c[s+".q0z"], c[up(s)+".Q0Z"] = true, true, true, true
		for _, e := range exts {
			c[s+e], c[up(s)+up(e)], c[s+".q0z"+e] = true, true, true
		}
	}
	for _, e := range exts {
		c["q0z"+e], c["Q0Z"+up(e)], c["q0z"+e+".q0z"] = true, true, true
		for _, f := range exts {
			c["q0z"+e+f] = true
		}
	}
	out := make([]string, 0, len(c))
	for v := range c {
		out = append(out, v)
	}
	return out
}

// canNameSamePath reports whether patterns p and q can name the same path
// (render15.py's overlap): segment by segment, a literal meets an equal
// literal in any case, * meets any segment, *.ext any segment with that
// suffix and /** any rest, with final segments compared by stem.
func canNameSamePath(p, q string) bool {
	as, bs := classOf(p), classOf(q)
	all := append(append([]classAlt(nil), as...), bs...)
	maxL := 0
	for _, a := range all {
		n := len(a.segs)
		if a.tail {
			n++
		}
		maxL = max(maxL, n)
	}
	maxL++
	for n := 0; n <= maxL; n++ {
		for _, a := range as {
			for _, b := range bs {
				if meetAt(a, b, all, n) {
					return true
				}
			}
		}
	}
	return false
}

// meetAt reports whether alternatives a and b share a path of n segments,
// trying at each position the candidates of every alternative there.
func meetAt(a, b classAlt, all []classAlt, n int) bool {
	if n == 0 {
		return !a.tail && len(a.segs) == 0 && !b.tail && len(b.segs) == 0
	}
	if _, ok := a.at(n, 0); !ok {
		return false
	}
	if _, ok := b.at(n, 0); !ok {
		return false
	}
	for i := 0; i < n; i++ {
		ma, _ := a.at(n, i)
		mb, _ := b.at(n, i)
		var here []segMatcher
		for _, c := range all {
			if m, ok := c.at(n, i); ok {
				here = append(here, m)
			}
		}
		met := false
		for _, v := range candidates(here) {
			if ma.match(v) && mb.match(v) {
				met = true
				break
			}
		}
		if !met {
			return false
		}
	}
	return true
}

// checkRules applies A3's three rules to routes whose patterns are already
// valid. admits is admitsEvery; a test passes it reversed to show that
// rule 1's address exception depends on its direction.
func checkRules(routes []Route, admits func(a, b *Route) bool) []string {
	var probs []string
	seen := map[string]bool{}
	add := func(s string) {
		if !seen[s] {
			seen[s] = true
			probs = append(probs, s)
		}
	}
	by := map[string][]*Route{}
	for i := range routes {
		by[routes[i].Path] = append(by[routes[i].Path], &routes[i])
	}
	pats := make([]string, 0, len(by))
	for p := range by {
		pats = append(pats, p)
	}
	sort.Strings(pats)

	// Rule 1.
	for i, p := range pats {
		for _, q := range pats[i+1:] {
			kp, kq := shapeOf(p), shapeOf(q)
			if kp == shapeFolder && kq == shapeFolder || !canNameSamePath(p, q) {
				continue
			}
			for _, r := range by[p] {
				for _, c := range by[q] {
					if ruleOf(r) == ruleOf(c) {
						continue
					}
					// An address may differ from the route around it if it
					// admits no more than that route, or if that route
					// contains it as written, which makes it an opening.
					if kp == shapeAddress && (admits(c, r) || containsWritten(q, p)) ||
						kq == shapeAddress && (admits(r, c) || containsWritten(p, q)) {
						continue
					}
					add(fmt.Sprintf("%s (who %s) and %s (who %s) can name the same path, and a role may change only at a folder or an address: declare the stricter routes as a folder of their own, or list the other routes in place of the folder (A3, rule 1)",
						p, r.Who, q, c.Who))
				}
			}
		}
	}

	// Rule 2.
	type key struct{ parent, stem string }
	groups := map[key][]string{}
	for _, p := range pats {
		ss := segsOf(p)
		k := shapeOf(p)
		if k == shapeWildcard || len(ss) == 0 || k == shapeFolder && len(ss) == 1 {
			continue
		}
		name, parent := ss[len(ss)-1], ss[:len(ss)-1]
		if k == shapeFolder {
			name, parent = ss[len(ss)-2], ss[:len(ss)-2]
		}
		g := key{strings.Join(parent, "/"), stemOf(name)}
		groups[g] = append(groups[g], p)
	}
	for _, ps := range groups {
		if len(ps) < 2 {
			continue
		}
		rules := map[string]bool{}
		for _, p := range ps {
			for _, r := range by[p] {
				rules[ruleOf(r)] = true
			}
		}
		if len(rules) > 1 {
			sort.Strings(ps)
			add(fmt.Sprintf("%s differ only in a suffix, so they must have the same who, readers and check (A3, rule 2)", strings.Join(ps, " and ")))
		}
	}

	// Rule 3.
	for i := range routes {
		r := &routes[i]
		if !expandMethods(r.Methods)["POST"] {
			continue
		}
		for j := range routes {
			q := &routes[j]
			if i == j || !(q.Path == r.Path || shapeOf(q.Path) == shapeFolder && containsWritten(q.Path, r.Path)) {
				continue
			}
			others := expandMethods(q.Methods)
			delete(others, "POST")
			if len(others) > 0 && !admitsEvery(q, r) {
				add(fmt.Sprintf("%s (who %s) allows POST and admits more than %s (who %s), and a POST can name that route's other methods (A3, rule 3)",
					r.Path, r.Who, q.Path, q.Who))
			}
		}
	}
	return probs
}
