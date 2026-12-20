// Package jsonschema checks a document against a JSON Schema (draft
// 2020-12) that uses only the keywords listed in Keywords.
//
// It is deliberately small. Circuit validates backbar.yaml against the
// schema Machine publishes, and Machine's own test carries a validator for
// the same keywords (scripts/tests/test_backbar_yaml_spec.py). New refuses
// a schema that uses any other keyword, so a later schema cannot add a rule
// that this package would silently skip: the vendored schema's test fails
// first, and the keyword is added here with its own test.
//
// Instances are the values encoding/json produces when it decodes into an
// any, except that whole numbers may also be int or int64: map[string]any,
// []any, string, bool, nil, float64, int and int64.
package jsonschema

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// Keywords are the keywords a schema may use. Annotations are accepted and
// ignored.
var Keywords = []string{
	"$schema", "$id", "$comment", "title", "description",
	"$defs", "$ref", "type", "enum", "const", "required", "properties",
	"additionalProperties", "propertyNames", "items", "prefixItems",
	"minItems", "maxItems", "uniqueItems", "contains", "pattern", "minLength", "maxLength",
	"minimum", "maximum", "allOf", "anyOf", "not", "if", "then", "else",
}

// Schema is a parsed schema whose keywords and patterns have been checked.
type Schema struct {
	root     map[string]any
	patterns map[string]*regexp.Regexp
	// id is the schema's $id, and set holds every schema of the set New or
	// NewSet built, by $id, so that a $ref may name a sibling schema.
	id  string
	set map[string]*Schema
}

// New parses a schema. It refuses a keyword outside Keywords, a $ref that
// is not a "#/..." pointer within the schema or a sibling of its set (see
// NewSet), or that names nothing, and a pattern that Go's regexp package
// cannot compile.
func New(raw []byte) (*Schema, error) {
	set, err := NewSet(raw)
	if err != nil {
		return nil, err
	}
	return set[0], nil
}

// NewSet parses schemas that refer to each other. A $ref may name a
// sibling by a relative reference such as "other.schema.json#/$defs/x",
// which is resolved against the referring schema's $id, as Machine's
// decisions schema names the backbar.yaml schema. The schemas are returned
// in the order given.
func NewSet(raws ...[]byte) ([]*Schema, error) {
	set := map[string]*Schema{}
	out := make([]*Schema, 0, len(raws))
	for _, raw := range raws {
		var root any
		if err := json.Unmarshal(raw, &root); err != nil {
			return nil, fmt.Errorf("jsonschema: %w", err)
		}
		m, ok := root.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("jsonschema: the schema is not an object")
		}
		id, _ := m["$id"].(string)
		s := &Schema{root: m, patterns: map[string]*regexp.Regexp{}, id: id, set: set}
		if id != "" {
			if _, dup := set[id]; dup {
				return nil, fmt.Errorf("jsonschema: two schemas have the $id %s", id)
			}
			set[id] = s
		}
		out = append(out, s)
	}
	for _, s := range out {
		if err := s.check(s.root, "#"); err != nil {
			return nil, err
		}
	}
	return out, nil
}

var known = func() map[string]bool {
	k := map[string]bool{}
	for _, w := range Keywords {
		k[w] = true
	}
	return k
}()

func (s *Schema) check(node any, where string) error {
	if _, ok := node.(bool); ok {
		return nil
	}
	m, ok := node.(map[string]any)
	if !ok {
		return fmt.Errorf("jsonschema: %s: a schema must be an object or a boolean", where)
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := m[k]
		if !known[k] {
			return fmt.Errorf("jsonschema: %s: keyword %q is not supported", where, k)
		}
		switch k {
		case "$defs", "properties":
			sub, ok := v.(map[string]any)
			if !ok {
				return fmt.Errorf("jsonschema: %s/%s must be an object", where, k)
			}
			for name, child := range sub {
				if err := s.check(child, where+"/"+k+"/"+name); err != nil {
					return err
				}
			}
		case "allOf", "anyOf", "prefixItems":
			list, ok := v.([]any)
			if !ok {
				return fmt.Errorf("jsonschema: %s/%s must be a list", where, k)
			}
			for i, child := range list {
				if err := s.check(child, fmt.Sprintf("%s/%s/%d", where, k, i)); err != nil {
					return err
				}
			}
		case "additionalProperties", "propertyNames", "items", "contains", "not", "if", "then", "else":
			if err := s.check(v, where+"/"+k); err != nil {
				return err
			}
		case "$ref":
			ref, ok := v.(string)
			if !ok {
				return fmt.Errorf("jsonschema: %s/$ref must be text", where)
			}
			if _, _, err := s.resolve(ref); err != nil {
				return fmt.Errorf("jsonschema: %s: %w", where, err)
			}
		case "pattern":
			p, ok := v.(string)
			if !ok {
				return fmt.Errorf("jsonschema: %s/pattern must be text", where)
			}
			re, err := regexp.Compile(ecmaEscapes(p))
			if err != nil {
				return fmt.Errorf("jsonschema: %s/pattern: %w", where, err)
			}
			s.patterns[p] = re
		}
	}
	return nil
}

func (s *Schema) resolve(ref string) (any, *Schema, error) {
	target, frag, ok := strings.Cut(ref, "#")
	if !ok {
		return nil, nil, fmt.Errorf("$ref %q has no fragment", ref)
	}
	owner := s
	if target != "" {
		if strings.Contains(target, ":") || strings.HasPrefix(target, "/") || s.id == "" {
			return nil, nil, fmt.Errorf("$ref %q is not a reference within the schema or to a sibling", ref)
		}
		base := s.id[:strings.LastIndex(s.id, "/")+1] + target
		if owner, ok = s.set[base]; !ok {
			return nil, nil, fmt.Errorf("$ref %q names a schema that is not in the set", ref)
		}
	}
	var node any = owner.root
	for _, part := range strings.Split(frag, "/") {
		if part == "" {
			continue
		}
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		m, ok := node.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf("$ref %q names nothing", ref)
		}
		if node, ok = m[part]; !ok {
			return nil, nil, fmt.Errorf("$ref %q names nothing", ref)
		}
	}
	return node, owner, nil
}

// Pattern returns the checked pattern of a schema at a JSON reference.
// A caller validating a value outside the document can reuse its exact rule.
func (s *Schema) Pattern(ref string) (*regexp.Regexp, error) {
	node, owner, err := s.resolve(ref)
	if err != nil {
		return nil, err
	}
	object, _ := node.(map[string]any)
	pattern, ok := object["pattern"].(string)
	if !ok || owner.patterns[pattern] == nil {
		return nil, fmt.Errorf("jsonschema: %s has no pattern", ref)
	}
	return owner.patterns[pattern], nil
}

// Validate returns every way instance breaks the schema, each as one line
// that starts with the path of the value, such as "$.routes[0].who". An
// empty result means the instance is valid.
func (s *Schema) Validate(instance any) []string {
	return s.errors(instance, s.root, "$")
}

func (s *Schema) errors(inst any, schema any, path string) []string {
	if b, ok := schema.(bool); ok {
		if b {
			return nil
		}
		return []string{path + ": no value is allowed here"}
	}
	sc := schema.(map[string]any)
	var out []string
	if ref, ok := sc["$ref"].(string); ok {
		target, owner, _ := s.resolve(ref)
		out = append(out, owner.errors(inst, target, path)...)
	}
	if t, ok := sc["type"]; ok && !isType(inst, t) {
		return append(out, fmt.Sprintf("%s: expected %v", path, t))
	}
	if e, ok := sc["enum"].([]any); ok {
		found := false
		for _, v := range e {
			if same(inst, v) {
				found = true
				break
			}
		}
		if !found {
			out = append(out, fmt.Sprintf("%s: %s is not one of %s", path, show(inst), show(e)))
		}
	}
	if c, ok := sc["const"]; ok && !same(inst, c) {
		out = append(out, fmt.Sprintf("%s: expected %s", path, show(c)))
	}
	if str, ok := inst.(string); ok {
		if n, ok := number(sc["minLength"]); ok && float64(utf8.RuneCountInString(str)) < n {
			out = append(out, path+": too short")
		}
		if n, ok := number(sc["maxLength"]); ok && float64(utf8.RuneCountInString(str)) > n {
			out = append(out, fmt.Sprintf("%s: longer than %v characters", path, n))
		}
		if p, ok := sc["pattern"].(string); ok && !s.patterns[p].MatchString(str) {
			out = append(out, fmt.Sprintf("%s: %q does not have the required form", path, str))
		}
	}
	if n, ok := number(inst); ok {
		if lo, ok := number(sc["minimum"]); ok && n < lo {
			out = append(out, fmt.Sprintf("%s: below %v", path, lo))
		}
		if hi, ok := number(sc["maximum"]); ok && n > hi {
			out = append(out, fmt.Sprintf("%s: above %v", path, hi))
		}
	}
	if obj, ok := inst.(map[string]any); ok {
		if req, ok := sc["required"].([]any); ok {
			for _, k := range req {
				if _, ok := obj[k.(string)]; !ok {
					out = append(out, fmt.Sprintf("%s: %q is required", path, k))
				}
			}
		}
		props, _ := sc["properties"].(map[string]any)
		keys := make([]string, 0, len(obj))
		for k := range obj {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			where := path + "." + k
			if pn, ok := sc["propertyNames"]; ok {
				out = append(out, s.errors(k, pn, where+" (name)")...)
			}
			if p, ok := props[k]; ok {
				out = append(out, s.errors(obj[k], p, where)...)
			} else if extra, ok := sc["additionalProperties"]; ok {
				if b, ok := extra.(bool); ok && !b {
					out = append(out, fmt.Sprintf("%s: unknown key %q", path, k))
				} else {
					out = append(out, s.errors(obj[k], extra, where)...)
				}
			}
		}
	}
	if list, ok := inst.([]any); ok {
		if n, ok := number(sc["minItems"]); ok && float64(len(list)) < n {
			out = append(out, fmt.Sprintf("%s: needs at least %v items", path, n))
		}
		if n, ok := number(sc["maxItems"]); ok && float64(len(list)) > n {
			out = append(out, fmt.Sprintf("%s: has more than %v items", path, n))
		}
		if u, _ := sc["uniqueItems"].(bool); u {
			for i := range list {
				for j := i + 1; j < len(list); j++ {
					if same(list[i], list[j]) {
						out = append(out, path+": items are not unique")
						i, j = len(list), len(list)
					}
				}
			}
		}
		prefix, _ := sc["prefixItems"].([]any)
		for i := 0; i < len(list) && i < len(prefix); i++ {
			out = append(out, s.errors(list[i], prefix[i], fmt.Sprintf("%s[%d]", path, i))...)
		}
		if items, ok := sc["items"]; ok {
			for i := len(prefix); i < len(list); i++ {
				out = append(out, s.errors(list[i], items, fmt.Sprintf("%s[%d]", path, i))...)
			}
		}
		if c, ok := sc["contains"]; ok {
			found := false
			for _, item := range list {
				if len(s.errors(item, c, path)) == 0 {
					found = true
					break
				}
			}
			if !found {
				out = append(out, path+": contains no matching item")
			}
		}
	}
	if all, ok := sc["allOf"].([]any); ok {
		for _, sub := range all {
			out = append(out, s.errors(inst, sub, path)...)
		}
	}
	if anyOf, ok := sc["anyOf"].([]any); ok {
		matched := false
		for _, sub := range anyOf {
			if len(s.errors(inst, sub, path)) == 0 {
				matched = true
				break
			}
		}
		if !matched {
			out = append(out, path+": matches none of the allowed forms")
		}
	}
	if not, ok := sc["not"]; ok && len(s.errors(inst, not, path)) == 0 {
		out = append(out, path+": matches a form that is refused")
	}
	if cond, ok := sc["if"]; ok {
		if len(s.errors(inst, cond, path)) == 0 {
			if then, ok := sc["then"]; ok {
				out = append(out, s.errors(inst, then, path)...)
			}
		} else if els, ok := sc["else"]; ok {
			out = append(out, s.errors(inst, els, path)...)
		}
	}
	return out
}

func number(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	}
	return 0, false
}

func isType(v any, t any) bool {
	if list, ok := t.([]any); ok {
		for _, one := range list {
			if isType(v, one) {
				return true
			}
		}
		return false
	}
	switch t {
	case "integer":
		n, ok := number(v)
		return ok && n == math.Trunc(n) && !math.IsInf(n, 0)
	case "number":
		_, ok := number(v)
		return ok
	case "string":
		_, ok := v.(string)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "null":
		return v == nil
	}
	return false
}

// same is JSON equality: numbers compare by value whatever their Go type,
// and a boolean never equals a number.
func same(a, b any) bool {
	if x, ok := number(a); ok {
		y, ok := number(b)
		return ok && x == y
	}
	switch av := a.(type) {
	case []any:
		bv, ok := b.([]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for i := range av {
			if !same(av[i], bv[i]) {
				return false
			}
		}
		return true
	case map[string]any:
		bv, ok := b.(map[string]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for k, v := range av {
			w, ok := bv[k]
			if !ok || !same(v, w) {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(a, b)
}

func show(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

// reECMAEscape is an ECMA-262 \uXXXX escape, which a JSON Schema pattern may
// use and Go's regular expressions spell \x{XXXX}. An escaped backslash
// before it is kept, so \\u0041 stays a backslash and the letter u.
var reECMAEscape = regexp.MustCompile(`\\(\\|u[0-9A-Fa-f]{4})`)

// ecmaEscapes rewrites each \uXXXX escape in a pattern as \x{XXXX}.
func ecmaEscapes(p string) string {
	return reECMAEscape.ReplaceAllStringFunc(p, func(m string) string {
		if m == `\\` {
			return m
		}
		return `\x{` + m[2:] + `}`
	})
}
