package backbar

import (
	"fmt"
	"strings"
)

// A pattern (A3) is a path of segments. A segment of * stands for exactly
// one segment, a final ** for the path itself and everything beneath it, and
// a final *.ext for one segment ending in that suffix. Every other segment
// is literal. A pattern for a role whose final segment is literal also
// covers that segment followed by a format suffix, so /requests/*/approve
// covers /requests/1/approve.json; a public or webhook pattern does not.
//
// The overlap rule compares the sets of paths two patterns cover, so this
// file models each segment as a set of segment texts. Case is left out: a
// role pattern matches any case and a public one only its exact case, so
// folding could only widen a role pattern, and every literal is written in
// lower case, so the lower-case paths decide every overlap.

type segKind int

const (
	segLit    segKind = iota // one literal segment
	segStar                  // *, any one segment
	segSuffix                // a final *.ext
)

type seg struct {
	kind segKind
	text string // the literal, or the suffix with its leading dot
	// format is set on a role pattern's final literal: the segment also
	// stands for itself followed by "." and anything without a slash.
	format bool
}

type pattern struct {
	text string
	segs []seg
	rest bool // a final **
}

func parsePattern(p string, roleForm bool) (pattern, error) {
	out := pattern{text: p}
	if p == "/" {
		return out, nil
	}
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
			out.rest = true
		case s == "*":
			out.segs = append(out.segs, seg{kind: segStar})
		case strings.HasPrefix(s, "*."):
			if !last {
				return out, fmt.Errorf("pattern %q may use *.ext only as its final segment", p)
			}
			out.segs = append(out.segs, seg{kind: segSuffix, text: s[1:]})
		case strings.Contains(s, "*"):
			return out, fmt.Errorf("pattern %q uses * inside a segment", p)
		default:
			out.segs = append(out.segs, seg{kind: segLit, text: s, format: last && roleForm})
		}
	}
	return out, nil
}

// withFormat reports whether literal text t is in the set of a final role
// literal l: l itself, or l followed by "." and more.
func withFormat(t, l string) bool { return t == l || strings.HasPrefix(t, l+".") }

// segMeets reports whether one segment text could belong to both sets.
func segMeets(a, b seg) bool {
	if a.kind == segStar || b.kind == segStar {
		return true
	}
	if a.kind == segSuffix && b.kind == segSuffix {
		return strings.HasSuffix(a.text, b.text) || strings.HasSuffix(b.text, a.text)
	}
	if b.kind == segSuffix {
		a, b = b, a
	}
	if a.kind == segSuffix { // b is a literal
		// A format literal stands for l.<anything>, which can end in any
		// suffix.
		return b.format || strings.HasSuffix(b.text, a.text)
	}
	switch {
	case a.format && b.format:
		return withFormat(a.text, b.text) || withFormat(b.text, a.text)
	case b.format:
		return withFormat(a.text, b.text)
	case a.format:
		return withFormat(b.text, a.text)
	}
	return a.text == b.text
}

// segWithin reports whether every segment text in a's set is also in b's.
func segWithin(a, b seg) bool {
	switch {
	case b.kind == segStar:
		return true
	case a.kind == segStar:
		return false
	case b.kind == segSuffix:
		if a.kind == segSuffix {
			return strings.HasSuffix(a.text, b.text)
		}
		return !a.format && strings.HasSuffix(a.text, b.text)
	case a.kind == segSuffix:
		return false
	case b.format:
		return withFormat(a.text, b.text)
	case a.format:
		return false
	}
	return a.text == b.text
}

// meets reports whether one path could match both patterns.
func meets(a, b pattern) bool {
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

// within reports whether every path a covers, b covers too.
func within(a, b pattern) bool {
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
