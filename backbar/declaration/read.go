package declaration

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// MaxFileBytes caps either file (backbarlib's MAX_FILE). A declaration is a
// few kilobytes.
const MaxFileBytes = 256 << 10

// The reader's limits on nesting, as backbarlib's nesting_refusal: [ and {
// open at once and block levels, the indent, and the brackets in the whole
// text.
const (
	maxNesting = 32
	maxIndent  = 2*maxNesting + 8
	maxFlow    = 4096
)

// Read reads one file's bytes as plain values, the way Machine's backbarlib
// reads it (A7): one UTF-8 YAML document with LF line endings, no control
// character, no deep nesting, no anchor, alias or tag, no duplicate key, no
// key that is not text, whole numbers only and in plain decimal, and no text
// holding a control character, a line break or a bidirectional control. A
// plain scalar that a YAML 1.1 reader such as Machine's PyYAML would read
// differently from yaml.v3 is refused, so that both readers see one
// document. The error says why the file is refused.
func Read(b []byte) (map[string]any, error) {
	if len(b) > MaxFileBytes {
		return nil, errors.New("it is larger than 256 KiB")
	}
	if !utf8.Valid(b) {
		return nil, errors.New("it is not UTF-8 text")
	}
	text := string(b)
	if strings.Contains(text, "\r") {
		return nil, errors.New("it has Windows line endings (CR LF); save it with LF line endings")
	}
	if controlChar.MatchString(text) {
		return nil, errors.New("it holds control characters")
	}
	if why := nestingRefusal(text); why != "" {
		return nil, errors.New(why)
	}
	doc, err := decodeYAML(b)
	if err != nil {
		return nil, err
	}
	top, ok := doc.(map[string]any)
	if !ok {
		return nil, errors.New("the file is not a mapping of keys")
	}
	if err := noLineBreaks(top, "", 0); err != nil {
		return nil, err
	}
	return top, nil
}

// controlChar is a control character other than tab and line feed
// (backbarlib's TEXT).
var controlChar = regexp.MustCompile("[\x00-\x08\x0b-\x1f\x7f]")

// notText is A2.6's refusal, which every text in either file meets, keys
// included: no control character, no U+2028 or U+2029, no bidirectional
// control (backbarlib's NOT_TEXT). Go strings hold no lone surrogate.
var notText = regexp.MustCompile("[\x00-\x1f\x7f-\u009f\u2028\u2029\u202a-\u202e\u2066-\u2069]")

func nestingRefusal(text string) string {
	depth, flow := 0, 0
	for _, c := range text {
		switch c {
		case '[', '{':
			depth++
			flow++
			if depth > maxNesting {
				return fmt.Sprintf("it nests [ or { more than %d deep", maxNesting)
			}
		case ']', '}':
			depth = max(depth-1, 0)
			flow++
		}
	}
	if flow > maxFlow {
		return fmt.Sprintf("it holds more than %d brackets", maxFlow)
	}
	for _, line := range strings.Split(text, "\n") {
		if len(line)-len(strings.TrimLeft(line, " -")) > maxIndent {
			return fmt.Sprintf("it is indented more than %d columns", maxIndent)
		}
	}
	return ""
}

func noLineBreaks(node any, key string, depth int) error {
	if depth > 64 {
		return errors.New("it nests too deeply")
	}
	switch v := node.(type) {
	case map[string]any:
		for k, x := range v {
			if notText.MatchString(k) {
				return fmt.Errorf("the key %q holds a control character, a line break or a bidirectional control", clip(clean(k), 40))
			}
			if err := noLineBreaks(x, k, depth+1); err != nil {
				return err
			}
		}
	case []any:
		for _, x := range v {
			if err := noLineBreaks(x, key, depth+1); err != nil {
				return err
			}
		}
	case string:
		if notText.MatchString(v) {
			return fmt.Errorf("the value %q under %s holds a control character, a line break or a bidirectional control, which no text may hold, free text included (A2.6)", clip(clean(v), 40), clip(clean(key), 40))
		}
	}
	return nil
}

// decodeYAML reads exactly one YAML document into the values encoding/json
// would give, refusing anything a declaration has no use for.
func decodeYAML(b []byte) (any, error) {
	dec := yaml.NewDecoder(bytes.NewReader(b))
	var root yaml.Node
	if err := dec.Decode(&root); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("the file is empty")
		}
		return nil, fmt.Errorf("it is not valid YAML (%s)", clip(clean(err.Error()), 120))
	}
	var extra yaml.Node
	switch err := dec.Decode(&extra); {
	case err == nil:
		return nil, errors.New("it holds more than one YAML document")
	case !errors.Is(err, io.EOF):
		return nil, fmt.Errorf("after the first YAML document: %w", err)
	}
	if root.Kind != yaml.DocumentNode || len(root.Content) != 1 {
		return nil, errors.New("the file is empty")
	}
	return nodeValue(root.Content[0])
}

func nodeValue(n *yaml.Node) (any, error) {
	where := func() string { return fmt.Sprintf("line %d", n.Line) }
	if n.Anchor != "" {
		return nil, fmt.Errorf("%s: it uses a YAML anchor or alias; write each value out in full", where())
	}
	if tagged(n) {
		return nil, fmt.Errorf("%s: it uses the YAML tag %s; write plain values", where(), clip(clean(n.Tag), 40))
	}
	switch n.Kind {
	case yaml.AliasNode:
		return nil, fmt.Errorf("%s: it uses a YAML anchor or alias; write each value out in full", where())
	case yaml.MappingNode:
		out := make(map[string]any, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			// A key is held to the rules of a value: no anchor, alias or
			// tag, which Machine's reader refuses on a key as on a value.
			if k.Anchor != "" || k.Kind == yaml.AliasNode {
				return nil, fmt.Errorf("line %d: it uses a YAML anchor or alias; write each value out in full", k.Line)
			}
			if tagged(k) {
				return nil, fmt.Errorf("line %d: it uses the YAML tag %s; write plain values", k.Line, clip(clean(k.Tag), 40))
			}
			if k.Kind != yaml.ScalarNode || k.Tag != "!!str" {
				return nil, fmt.Errorf("line %d: the key %q is not text", k.Line, clip(clean(k.Value), 40))
			}
			// A YAML 1.1 reader, such as Machine's PyYAML, reads a plain
			// key such as ON or YES as a boolean, where yaml.v3 reads text,
			// so the two would see different keys. Quoted, they agree.
			if plainStyle(k) && (yaml11Key.MatchString(k.Value) || yaml11Plain.MatchString(k.Value) || yaml11Timestamp.MatchString(k.Value)) {
				return nil, fmt.Errorf("line %d: the key %q reads as a boolean or a number to a YAML 1.1 reader such as Machine's; quote it if it is text", k.Line, k.Value)
			}
			if plainStyle(k) && noConstructor[k.Value] {
				return nil, fmt.Errorf("line %d: the plain key %q has no meaning to a YAML 1.1 reader such as Machine's; quote it", k.Line, k.Value)
			}
			if _, dup := out[k.Value]; dup {
				return nil, fmt.Errorf("line %d: the key '%s' appears twice", k.Line, clean(k.Value))
			}
			val, err := nodeValue(v)
			if err != nil {
				return nil, err
			}
			out[k.Value] = val
		}
		return out, nil
	case yaml.SequenceNode:
		out := make([]any, 0, len(n.Content))
		for _, c := range n.Content {
			val, err := nodeValue(c)
			if err != nil {
				return nil, err
			}
			out = append(out, val)
		}
		return out, nil
	case yaml.ScalarNode:
		switch n.Tag {
		case "!!str":
			// A YAML 1.1 reader, such as Machine's PyYAML, reads these
			// plain words and sexagesimal numbers as a boolean or a number,
			// where yaml.v3 reads text. Quoted, they are text to both.
			if plainStyle(n) && (yaml11Plain.MatchString(n.Value) || yaml11Timestamp.MatchString(n.Value)) {
				return nil, fmt.Errorf("%s: %q reads as a boolean or a number to some YAML readers; quote it if it is text", where(), n.Value)
			}
			// PyYAML resolves a plain = or << to a tag it cannot
			// construct, and refuses the file.
			if plainStyle(n) && noConstructor[n.Value] {
				return nil, fmt.Errorf("%s: a plain %q has no meaning to a YAML 1.1 reader such as Machine's; quote it if it is text", where(), n.Value)
			}
			return n.Value, nil
		case "!!null":
			return nil, nil
		case "!!int":
			// Only plain decimal of at most 18 digits, which fits a signed
			// 64-bit field, as backbarlib's PLAIN_INT.
			if !plainInt.MatchString(n.Value) {
				return nil, fmt.Errorf("%s: the number %s is not written in plain decimal", where(), clip(clean(n.Value), 40))
			}
			var v int64
			if err := n.Decode(&v); err != nil {
				return nil, fmt.Errorf("%s: %w", where(), err)
			}
			return v, nil
		case "!!float":
			return nil, fmt.Errorf("%s: the value %s is read as a decimal number, which no key takes; put it in quotes if it is text", where(), clip(clean(n.Value), 40))
		case "!!bool":
			var v bool
			if err := n.Decode(&v); err != nil {
				return nil, fmt.Errorf("%s: %w", where(), err)
			}
			return v, nil
		}
		return nil, fmt.Errorf("%s: it uses the YAML tag %s; write plain values", where(), clip(clean(n.Tag), 40))
	}
	return nil, fmt.Errorf("%s: unexpected YAML", where())
}

// tagged reports whether a node is written with an explicit tag. The
// non-specific tag ! is not one: yaml.v3 and Machine's PyYAML both read it
// as no tag at all, and both accept it.
func tagged(n *yaml.Node) bool { return n.Style&yaml.TaggedStyle != 0 }

var plainInt = regexp.MustCompile(`^-?(0|[1-9][0-9]{0,17})$`)

// yaml11Key is every YAML 1.1 boolean spelling, in any case, which a key
// may not be unquoted.
var yaml11Key = regexp.MustCompile(`(?i)^(?:y|n|yes|no|on|off|true|false)$`)

// yaml11Timestamp is PyYAML's timestamp pattern.
var yaml11Timestamp = regexp.MustCompile(`^(?:[0-9]{4}-[0-9]{2}-[0-9]{2}|[0-9]{4}-[0-9]{1,2}-[0-9]{1,2}(?:[Tt]|[ \t]+)[0-9]{1,2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]*)?(?:[ \t]*(?:Z|[-+][0-9]{1,2}(?::[0-9]{2})?))?)$`)

// yaml11Plain is the plain words and sexagesimal numbers PyYAML reads as a
// boolean or a number.
var yaml11Plain = regexp.MustCompile(`^(?:yes|Yes|YES|no|No|NO|on|On|ON|off|Off|OFF|[-+]?[0-9][0-9_]*(?::[0-5]?[0-9])+(?:\.[0-9_]*)?)$`)

// noConstructor holds the plain scalars that PyYAML resolves to a tag it
// cannot construct: = is the value tag, and << is the merge key.
var noConstructor = map[string]bool{"=": true, "<<": true}

func plainStyle(n *yaml.Node) bool {
	return n.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle|yaml.LiteralStyle|yaml.FoldedStyle) == 0
}

// clean is printable ASCII, so that nothing from a file can forge a line
// of output (backbarlib's clean).
func clean(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 0x20 && r <= 0x7e {
			b.WriteRune(r)
		} else {
			b.WriteByte('?')
		}
	}
	return b.String()
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
