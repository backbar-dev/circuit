package backbar

import (
	"fmt"
	"strings"
)

// A pattern (A3) is a path of segments. A segment of * stands for exactly
// one segment, a final ** for the path itself and everything beneath it, and
// a final *.ext for one segment ending in that suffix. Every other segment
// is literal.
//
// A pattern for a role also covers a format suffix (A3, revision 10):
//   - when its final segment is literal, that segment followed by "." and
//     anything without a slash, so /requests/*/approve covers
//     /requests/1/approve.json;
//   - when it ends in ** after a literal segment, its base path followed by
//     a format suffix, so /a/b/** covers /a/b.json.
//
// A public or webhook pattern covers no suffix.
//
// The overlap rules compare the sets of paths patterns cover, so this file
// models each segment as a set of segment texts, and a pattern as one or
// more forms: the pattern as written, and for a role each format-suffix
// form, which is never the same path as the written form. Case is left
// out: a role pattern matches any case and a public one only its exact
// case, so folding could only widen a role pattern, and every literal is
// written in lower case, so the lower-case paths decide every overlap.

type segKind int

const (
	segLit    segKind = iota // one literal segment
	segStar                  // *, any one segment
	segSuffix                // a final *.ext: any segment ending in text
	segFormat                // a format-suffix form: text, ".", and anything
)

type seg struct {
	kind segKind
	text string // the literal, the suffix with its leading dot, or the base of a format form
}

type form struct {
	segs []seg
	rest bool // a final **
}

type pattern struct {
	text  string
	plain form   // the pattern as written
	forms []form // plain, then each format-suffix form of a role pattern
}

func parsePattern(p string, roleForm bool) (pattern, error) {
	out := pattern{text: p}
	if p != "/" {
		if !strings.HasPrefix(p, "/") {
			return out, fmt.Errorf("pattern %q must start with /", p)
		}
		parts := strings.Split(p[1:], "/")
		for i, s := range parts {
			last := i == len(parts)-1
			switch {
			case s == "":
				return out, fmt.Errorf("pattern %q has an empty segment", p)
			case s == "**":
				if !last {
					return out, fmt.Errorf("pattern %q may use ** only as its final segment", p)
				}
				out.plain.rest = true
			case s == "*":
				out.plain.segs = append(out.plain.segs, seg{kind: segStar})
			case strings.HasPrefix(s, "*."):
				if !last {
					return out, fmt.Errorf("pattern %q may use *.ext only as its final segment", p)
				}
				out.plain.segs = append(out.plain.segs, seg{kind: segSuffix, text: s[1:]})
			case strings.Contains(s, "*"):
				return out, fmt.Errorf("pattern %q uses * inside a segment", p)
			default:
				out.plain.segs = append(out.plain.segs, seg{kind: segLit, text: s})
			}
		}
	}
	out.forms = []form{out.plain}
	// A role pattern's final literal, or the literal before its final **,
	// also covers that segment with a format suffix. The format form ends
	// there: /a/b/** covers /a/b.json, and its ** already covers
	// everything beneath /a/b.
	if n := len(out.plain.segs); roleForm && n > 0 && out.plain.segs[n-1].kind == segLit {
		f := form{segs: append([]seg(nil), out.plain.segs...)}
		f.segs[n-1] = seg{kind: segFormat, text: f.segs[n-1].text}
		out.forms = append(out.forms, f)
	}
	return out, nil
}

// segMeets reports whether one segment text could belong to both sets.
func segMeets(a, b seg) bool {
	if a.kind > b.kind {
		a, b = b, a
	}
	switch {
	case a.kind == segStar || b.kind == segStar:
		return true
	case a.kind == segLit && b.kind == segLit:
		return a.text == b.text
	case a.kind == segLit && b.kind == segSuffix:
		return strings.HasSuffix(a.text, b.text)
	case a.kind == segLit && b.kind == segFormat:
		return strings.HasPrefix(a.text, b.text+".")
	case a.kind == segSuffix && b.kind == segSuffix:
		return strings.HasSuffix(a.text, b.text) || strings.HasSuffix(b.text, a.text)
	case a.kind == segSuffix && b.kind == segFormat:
		// base.<anything> can end in any suffix.
		return true
	}
	// Two format forms: base.x and base'.y can be equal only when one base
	// and its dot begin the other.
	x, y := a.text+".", b.text+"."
	return strings.HasPrefix(x, y) || strings.HasPrefix(y, x)
}

// segWithin reports whether every segment text in a's set is also in b's.
func segWithin(a, b seg) bool {
	switch {
	case b.kind == segStar:
		return true
	case a.kind == segStar:
		return false
	case b.kind == segLit:
		return a.kind == segLit && a.text == b.text
	case b.kind == segSuffix:
		return (a.kind == segLit || a.kind == segSuffix) && strings.HasSuffix(a.text, b.text)
	}
	// b is a format form.
	switch a.kind {
	case segLit, segFormat:
		return strings.HasPrefix(a.text+".", b.text+".") && (a.kind == segFormat || a.text != b.text)
	}
	return false
}

// formsMeet reports whether one path could match both forms.
func formsMeet(a, b form) bool {
	if a.rest && !b.rest {
		a, b = b, a
	}
	// Now b.rest, or neither.
	if !b.rest {
		if len(a.segs) != len(b.segs) {
			return false
		}
	} else if !a.rest && len(a.segs) < len(b.segs) {
		return false
	}
	n := min(len(a.segs), len(b.segs))
	for i := 0; i < n; i++ {
		if !segMeets(a.segs[i], b.segs[i]) {
			return false
		}
	}
	return true
}

// formWithin reports whether every path a covers, b covers too.
func formWithin(a, b form) bool {
	if !b.rest {
		if a.rest || len(a.segs) != len(b.segs) {
			return false
		}
	} else if len(a.segs) < len(b.segs) {
		return false
	}
	for i := range b.segs {
		if !segWithin(a.segs[i], b.segs[i]) {
			return false
		}
	}
	return true
}

// meets reports whether one request path matches both patterns as written:
// lower-case literals, *, ** and *.ext, with no case folding and no format
// suffix (revision 11, addendum 1). Format suffixes count only in the
// open-pattern rule (coveredBySuffix) and the method rule (coveredByForms).
func meets(a, b pattern) bool { return formsMeet(a.plain, b.plain) }

// within reports whether a's pattern, as written, lies within b's.
// Revision 11 judges containment on the patterns as written, before case
// folding and format suffixes (A3, "Overlap"), so a role /calendar/team.ics
// lies within a role /calendar/*.ics.
func within(a, b pattern) bool { return formWithin(a.plain, b.plain) }

// coveredByForms reports whether every path of p, as written, lies within
// one of q's forms, its written form or, for a role pattern, a format-suffix
// form. The method rule judges coverage this way (revision 12, A3).
func coveredByForms(p, q pattern) bool {
	for _, f := range q.forms {
		if formWithin(p.plain, f) {
			return true
		}
	}
	return false
}

// literalChars counts a pattern's characters other than its wildcards,
// which A3's order compares.
func literalChars(p string) int { return len(strings.ReplaceAll(p, "*", "")) }

// triedBefore reports whether the proxy tries a before b (A3, "Order"):
// exact paths first, then the pattern with more literal characters, and on
// a tie the pattern the other contains.
func triedBefore(a, b pattern) bool {
	ae, be := !strings.Contains(a.text, "*"), !strings.Contains(b.text, "*")
	if ae != be {
		return ae
	}
	if la, lb := literalChars(a.text), literalChars(b.text); la != lb {
		return la > lb
	}
	return within(a, b) && !within(b, a)
}

// coveredBySuffix reports whether a path of the public or webhook pattern
// p is matched by the role pattern r only through one of r's format-suffix
// forms (A3, "Overlap"). The format forms never share a path with r's
// written form, so meeting one is enough. Revision 11 refuses the pair only
// when p is also tried before r; the caller checks that.
func coveredBySuffix(p, r pattern) bool {
	for _, f := range r.forms[1:] {
		if formsMeet(p.plain, f) {
			return true
		}
	}
	return false
}
