// Package wordfilter refuses text that contains a word from a small list of
// offensive words. It is optional: an app switches it on with the setting
// WORD_FILTER=on, and with the setting absent or off nothing is checked.
//
// The list is short and makes no attempt at completeness. Words are matched
// whole, so a longer word that happens to contain a listed one (Scunthorpe,
// class, cockpit) is never flagged. A few simple evasions are caught: repeated
// letters (fuuuck), digits and symbols used for letters (sh1t, $hit), and
// letters spread out with separators (f.u.c.k).
//
// Digits count as letters only inside a token that also holds a real letter,
// so numbers (455, 5.5) are never refused. Single letters set apart by plain
// spaces are not joined, so initials such as "Dr A S S Smith" pass.
//
// Known limits: Guard checks the values that Go's form functions deliver, and
// refuses a form that they cannot read completely. It does not check JSON or
// any other raw body, or a file's name or contents. Look-alike letters are not
// folded, precomposed accents and fullwidth forms included, because
// golang.org/x/text is not a dependency of this module and none is added for
// this. A word split over several fields, or by unusual characters, is not
// caught.
//
// Guard has read a multipart form, and the urlencoded form of a POST, PUT or
// PATCH, before the handler runs. The handler finds their values with
// FormValue, not in r.Body or through MultipartReader. Any other body is still
// in r.Body.
package wordfilter

import (
	_ "embed"
	"fmt"
	"os"
	"strings"
	"unicode"
)

// Env is the setting that switches the filter on: "on" or "off". The default,
// when it is unset or empty, is off.
const Env = "WORD_FILTER"

// Message is the sentence a refused form shows. It is a single constant so
// that the owner approves one wording (see STRINGS.md).
const Message = "This entry has not been saved, because it contains a word the demonstration does not accept. Please reword it and try again."

//go:embed words.txt
var wordList string

// maxWindow is the most single letters, set apart by separators, that are
// joined to spell one word. It is at least the length of the longest listed
// word.
const maxWindow = 24

// Filter checks text against a word list. The zero value is not usable; get
// one from New, FromEnv or Default.
type Filter struct {
	on    bool
	words map[string][]rle
}

// rle is a word in run-length form: each distinct run of one letter and how
// many times it is repeated.
type rle []run

type run struct {
	r rune
	n int
}

func toRLE(s string) rle {
	var out rle
	for _, r := range s {
		if n := len(out); n > 0 && out[n-1].r == r {
			out[n-1].n++
			continue
		}
		out = append(out, run{r, 1})
	}
	return out
}

// covers reports whether got spells the word w, allowing any letter of w to
// be repeated. "fuuuck" covers "fuck", but "as" does not cover "ass".
func (got rle) covers(w rle) bool {
	if len(got) != len(w) {
		return false
	}
	for i := range got {
		if got[i].r != w[i].r || got[i].n < w[i].n {
			return false
		}
	}
	return true
}

func build(on bool) *Filter {
	f := &Filter{on: on, words: map[string][]rle{}}
	for _, w := range strings.Fields(wordList) {
		w = strings.ToLower(w)
		// Index by the first letter and the number of runs, so that a check
		// compares a handful of words, not the whole list.
		k := key(toRLE(w))
		f.words[k] = append(f.words[k], toRLE(w))
	}
	return f
}

func key(r rle) string { return fmt.Sprintf("%c%d", r[0].r, len(r)) }

// Words returns how many words the list holds.
func Words() int { return len(strings.Fields(wordList)) }

// New returns a filter that is on or off.
func New(on bool) *Filter { return build(on) }

// FromEnv reads WORD_FILTER ("on" or "off"; default off). Any other value is
// an error, so that a misspelt setting cannot leave the filter silently off.
func FromEnv() (*Filter, error) {
	switch v := strings.ToLower(strings.TrimSpace(os.Getenv(Env))); v {
	case "", "off":
		return build(false), nil
	case "on":
		return build(true), nil
	default:
		return nil, fmt.Errorf("wordfilter: %s must be on or off, not %q", Env, v)
	}
}

// On reports whether the filter is switched on. A nil Filter is off.
func (f *Filter) On() bool { return f != nil && f.on }

// Check reports whether text contains a listed word. It does so whether or
// not the filter is switched on; use Refuses to honour the setting.
func Check(text string) bool { return defaultFilter.Check(text) }

var defaultFilter = build(true)

// Check reports whether text contains a listed word, whether or not the
// filter is on.
func (f *Filter) Check(text string) bool {
	if f == nil {
		f = defaultFilter
	}
	var (
		cur     []rune   // characters of the token being read
		hasLet  bool     // the token holds a real letter, not only digits or symbols
		runs    []string // tokens that hold letters, in order, substitutions applied
		gapOK   []bool   // gapOK[i]: the gap before runs[i] is short enough, and not only spaces
		gap     int      // runes since the last token
		sep     bool     // the gap holds something other than plain spaces
		started bool
	)
	flush := func() {
		if len(cur) == 0 {
			return
		}
		if !hasLet {
			// A number, or symbols alone, spells nothing: it is a separator.
			gap += len(cur)
			sep = true
		} else {
			for i, r := range cur {
				switch r {
				case '0':
					cur[i] = 'o'
				case '1':
					cur[i] = 'i'
				case '3':
					cur[i] = 'e'
				case '4', '@':
					cur[i] = 'a'
				case '5', '$':
					cur[i] = 's'
				}
			}
			runs = append(runs, string(cur))
			gapOK = append(gapOK, started && gap <= 2 && sep)
			started = true
			gap, sep = 0, false
		}
		cur = cur[:0]
		hasLet = false
	}
	for _, r := range text {
		if unicode.In(r, unicode.Mn, unicode.Cf) {
			continue // combining marks and zero-width characters are ignored
		}
		r = unicode.ToLower(r)
		if unicode.IsLetter(r) {
			cur = append(cur, r)
			hasLet = true
			continue
		}
		if (r >= '0' && r <= '9') || r == '@' || r == '$' {
			cur = append(cur, r)
			continue
		}
		flush()
		gap++
		if r != ' ' {
			sep = true
		}
	}
	flush()
	// A run of letters is checked on its own, and so is every window of
	// consecutive one-letter runs, which is how f.u.c.k and f u c k are spelt.
	for i, w := range runs {
		if f.hit(w) {
			return true
		}
		if len([]rune(w)) != 1 {
			continue
		}
		joined := w
		for j := i + 1; j < len(runs) && j-i < maxWindow; j++ {
			if len([]rune(runs[j])) != 1 || !gapOK[j] {
				break
			}
			joined += runs[j]
			if f.hit(joined) {
				return true
			}
		}
	}
	return false
}

func (f *Filter) hit(w string) bool {
	g := toRLE(w)
	for _, cand := range f.words[key(g)] {
		if g.covers(cand) {
			return true
		}
	}
	return false
}
