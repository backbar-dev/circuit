package backbar

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// The route rules of revision 17 (A3).
//
// A pattern is an address, of literal segments, or a folder, of literal
// segments then /**; version 1 has no wildcard routes. A request's owner is
// the address it names, if a route declares that address, and otherwise the
// deepest folder it falls under. The owner's routes decide its role, so the
// file check needs no probes and no budget. It compares patterns segment by
// segment, with three rules:
//
//  1. A role changes only at a folder or an address. Two routes whose
//     patterns can name the same path have the same who, readers and check,
//     unless one lies inside the other and one of the two admits everyone
//     the other admits, or one is an address that admits no more than the
//     other. Two nested routes neither of which admits everyone the other
//     admits are refused.
//     Two routes on the same pattern must be comparable too: one admits
//     everyone the other admits (repair of 16 December 2026).
//  2. Addresses and folders in one folder whose names have the same stem
//     share one who, readers and check.
//  3. A POST is no more open than any route around it. A route that
//     allows POST admits no more than every other route on the same
//     pattern or on a folder that contains its pattern, whatever methods
//     that route allows. A framework may keep actions for methods the file
//     does not declare, and a POST body can name any of them with _method.
//     In this comparison a webhook admits only its own senders, not
//     everyone (repair 4, 16 December 2026).
//  4. An opening contains no route. An opening answers only to its exact
//     spelling, so a route inside an opening folder would see its own loose
//     spellings answered by the opening (revision 17). The folder's own
//     address, such as /admin/team beside /admin/team/**, is exempt when its
//     who, readers, check and methods are the folder's.
//
// A webhook is a public route with a check: its pattern is an address, and
// the rules count it as public wherever one route is asked to admit
// everyone another admits.
//
// This file ports the file check of the bench's render17.py, which is the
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

// The shapes of a pattern. A pattern of any other shape is refused by
// checkPatternSyntax before the rules run.
const (
	shapeAddress = "address" // literal segments, or / itself
	shapeFolder  = "folder"  // literal segments, then /**
	shapeOther   = "other"
)

// shapeOf is a pattern's shape (render17.py's kind).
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
	return shapeOther
}

// checkPatternSyntax refuses a pattern that is neither an address nor a
// folder: every segment is a literal, and only the final one may be **.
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
		case segText.MatchString(s), last && s == "**":
		case strings.Contains(s, "*"):
			return fmt.Errorf("%s: a pattern is an address or a folder, and only a final /** may hold *, so %s is refused; declare a folder in its place (A3)", p, s)
		default:
			return fmt.Errorf("%s: the segment %s is not written in lower case from letters, digits and - . _ ~ (A3)", p, s)
		}
	}
	return nil
}

// stemOf is the stem of a final segment: its leading dots, then the text up
// to the next dot. report.json is report, .all.csv is .all, .well-known is
// itself, and ** is itself.
func stemOf(seg string) string {
	if seg == "**" {
		return seg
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
		if x != t[i] {
			return false
		}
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

// sameMethods reports whether two routes allow the same methods, with
// [any] and GET expanded as expandMethods expands them.
func sameMethods(a, b []string) bool {
	x, y := expandMethods(a), expandMethods(b)
	if len(x) != len(y) {
		return false
	}
	for m := range x {
		if !y[m] {
			return false
		}
	}
	return true
}

// admitsEvery reports whether route a admits every request that route b
// admits (A3), with a webhook counted as public, because a webhook is a
// public route with a check (revision 17, render17.py's adm): a is public;
// or b is platform; or a has b's who and at least b's readers; or a is for
// user, b is for a role, and a has at least b's readers.
//
// It does not ask whether a role is a card role, and compares a card role
// as it compares any other role. The review of 16 December 2026 (Low 3)
// found that this errs on the side of refusing: the rules may refuse a
// file that a card-aware comparison would accept, and never accept one
// that it would refuse.
func admitsEvery(a, b *Route) bool {
	aw, bw := publicWho(a.Who), publicWho(b.Who)
	switch {
	case bw == WhoPlatform || aw == WhoPublic:
		return true
	case aw == WhoPlatform:
		return false
	case aw == bw:
		return superset(a.Readers, b.Readers)
	}
	return aw == WhoUser && bw != WhoPublic && bw != WhoUser && superset(a.Readers, b.Readers)
}

// publicWho is who, with webhook read as public.
func publicWho(who string) string {
	if who == WhoWebhook {
		return WhoPublic
	}
	return who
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
// (render17.py's req). A header check is compared together with its path,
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
// final one, or any one segment, beneath a folder.
type segMatcher struct {
	kind   byte // 'l' literal, '*' any one segment
	text   string
	suffix bool
}

func (m segMatcher) match(v string) bool {
	if m.kind == '*' {
		return v != "" && !strings.ContainsAny(v, "/?")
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
	if len(ss) > 0 && ss[len(ss)-1] == "**" {
		pre := ss[:len(ss)-1]
		ms := make([]segMatcher, len(pre))
		for i, s := range pre {
			ms[i] = segMatcher{kind: 'l', text: s}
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
		ms[i] = segMatcher{kind: 'l', text: s, suffix: i == len(ss)-1}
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
// position meet (cexact.candidates): each literal, with and without a
// format suffix, in lower and upper case, and a value no pattern names.
func candidates(ms []segMatcher) []string {
	c := map[string]bool{"q0z": true, "Q0Z": true, "q0z%20": true}
	up := strings.ToUpper
	for _, m := range ms {
		if m.kind == 'l' {
			s := m.text
			c[s], c[up(s)], c[s+".q0z"], c[up(s)+".Q0Z"] = true, true, true, true
		}
	}
	out := make([]string, 0, len(c))
	for v := range c {
		out = append(out, v)
	}
	return out
}

// canNameSamePath reports whether patterns p and q can name the same path
// (render17.py's overlap): segment by segment, a literal meets an equal
// literal in any case and /** any rest, with final segments compared by
// stem.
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

	// Rule 1, on one pattern: two routes on the same address or folder
	// with different rules are comparable, so that one admits everyone the
	// other admits. Otherwise each counts as an opening against the other,
	// and a loose spelling of the path falls to a looser route around them.
	for _, p := range pats {
		rs := by[p]
		for i, r := range rs {
			for _, c := range rs[i+1:] {
				if ruleOf(r) != ruleOf(c) && !admits(r, c) && !admits(c, r) {
					add(fmt.Sprintf("%s has a route for who %s and a route for who %s, and neither admits everyone the other admits: two routes on one address or folder must be comparable, so give one of them a who that admits everyone the other admits, or move one to an address or folder of its own (A3, rule 1)",
						p, r.Who, c.Who))
				}
			}
		}
	}

	// Rule 1. Route a lies inside route b when b's pattern contains a's as
	// written and the two differ. The pair is allowed when a is an address
	// or lies inside b, and b admits everyone a admits, so that a is
	// stricter; or when a lies inside b and admits everyone b admits, so
	// that a is an opening. Two nested routes neither of which admits
	// everyone the other admits are refused, because no spelling of the
	// path can be given safely to either.
	for i, p := range pats {
		for _, q := range pats[i+1:] {
			if !canNameSamePath(p, q) {
				continue
			}
			for _, r := range by[p] {
				for _, c := range by[q] {
					if ruleOf(r) == ruleOf(c) {
						continue
					}
					ok, nested := false, false
					for _, ab := range [2][2]*Route{{r, c}, {c, r}} {
						a, b := ab[0], ab[1]
						inside := a.Path != b.Path && containsWritten(b.Path, a.Path)
						nested = nested || inside
						if (shapeOf(a.Path) == shapeAddress || inside) && admits(b, a) || inside && admits(a, b) {
							ok = true
						}
					}
					switch {
					case ok:
					case nested:
						add(fmt.Sprintf("%s (who %s) and %s (who %s) lie one inside the other, and neither admits everyone the other admits, so no spelling of the path can be given safely to either: give the inner route the outer route's who, or one that admits everyone the outer route admits (A3, rule 1)",
							p, r.Who, q, c.Who))
					default:
						add(fmt.Sprintf("%s (who %s) and %s (who %s) can name the same path, and a role may change only at a folder or an address: give the two the same who, readers and check, or make the address one that admits no more than the other route (A3, rule 1)",
							p, r.Who, q, c.Who))
					}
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
		if k == shapeOther || len(ss) == 0 || k == shapeFolder && len(ss) == 1 {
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
			if !postAdmits(q, r) {
				add(fmt.Sprintf("%s (who %s) allows POST and admits more than %s (who %s), and a POST body can name any method with _method, including one the file does not declare: give %s a who that admits no more than %s (A3, rule 3)",
					r.Path, r.Who, q.Path, q.Who, r.Path, q.Path))
			}
		}
	}
	// Rule 4, once the other rules pass: an opening contains no route. An
	// opening answers only to its exact spelling, so a route declared inside
	// an opening folder would see its own loose spellings answered by the
	// opening (revision 17).
	if len(probs) == 0 {
		for i := range routes {
			o := &routes[i]
			if shapeOf(o.Path) != shapeFolder || !isOpening(routes, i) {
				continue
			}
			own := strings.TrimSuffix(o.Path, "/**")
			if own == "" {
				own = "/"
			}
			for j := range routes {
				r := &routes[j]
				if r.Path == own && ruleOf(r) == ruleOf(o) && sameMethods(r.Methods, o.Methods) {
					continue // the opening's own address, with the folder's rule and methods
				}
				if r.Path != o.Path && containsWritten(o.Path, r.Path) {
					add(fmt.Sprintf("%s (who %s) lies inside the opening %s (who %s), and an opening contains no route, because a route inside it would see its own loose spellings answered by the opening: declare %s outside %s, or give %s the rule of the folder around it (A3, rule 4)",
						r.Path, r.Who, o.Path, o.Who, r.Path, o.Path, o.Path))
				}
			}
		}
	}
	return probs
}

// postAdmits reports whether route q admits everyone the POST route r
// admits, as rule 3 compares them (repair 4): a webhook admits only its own
// senders, not everyone. A public route admits a webhook's senders, and so
// does a webhook with the same check. Without a webhook, it is admitsEvery.
// Machine's _admits_all_for_post is the reference.
func postAdmits(q, r *Route) bool {
	if q.Who != WhoWebhook && r.Who != WhoWebhook {
		return admitsEvery(q, r)
	}
	if r.Who == WhoPlatform {
		return true
	}
	if q.Who == WhoWebhook {
		return r.Who == WhoWebhook && webhookCheck(q) == webhookCheck(r)
	}
	return q.Who == WhoPublic
}

// isOpening reports whether routes[i] admits someone that a route on its
// pattern, or on a folder that contains it as written, does not admit
// (render17.py's is_opening).
func isOpening(routes []Route, i int) bool {
	r := &routes[i]
	for j := range routes {
		c := &routes[j]
		if j == i || !(c.Path == r.Path || containsWritten(c.Path, r.Path)) || admitsEvery(c, r) || ruleOf(c) == ruleOf(r) {
			continue
		}
		if canNameSamePath(r.Path, c.Path) {
			return true
		}
	}
	return false
}
