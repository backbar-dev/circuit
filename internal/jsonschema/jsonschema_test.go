package jsonschema

import "testing"

func TestRefusesAnUnsupportedKeyword(t *testing.T) {
	for _, s := range []string{
		`{"type": "string", "format": "email"}`,
		`{"properties": {"a": {"oneOf": []}}}`,
		`{"$ref": "other.json#/x"}`,
		`{"$ref": "#/$defs/missing"}`,
		`{"pattern": "(?=a)"}`,
	} {
		if _, err := New([]byte(s)); err == nil {
			t.Errorf("accepted %s", s)
		}
	}
}

func TestPattern(t *testing.T) {
	s, err := New([]byte(`{"$defs":{"name":{"pattern":"^a\\u002db$"},"any":true}}`))
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Pattern("#/$defs/name")
	if err != nil || !p.MatchString("a-b") || p.MatchString("ab") {
		t.Fatalf("compiled pattern %v, error %v", p, err)
	}
	for _, ref := range []string{"#/$defs/missing", "#/$defs/any", "#/$defs", "#/$defs/name/pattern"} {
		if _, err := s.Pattern(ref); err == nil {
			t.Errorf("accepted %q without a pattern", ref)
		}
	}
}

func TestKeywords(t *testing.T) {
	s, err := New([]byte(`{
		"type": "object", "additionalProperties": false, "required": ["n"],
		"properties": {
			"n": {"type": "integer", "minimum": 1, "maximum": 3},
			"s": {"type": "string", "minLength": 2, "pattern": "^a", "not": {"const": "ab"}},
			"l": {"type": "array", "uniqueItems": true, "minItems": 1, "maxItems": 2,
			      "prefixItems": [{"const": "x"}], "items": {"enum": ["y", "z"]}, "contains": {"const": "x"}},
			"e": {"type": "object", "propertyNames": {"pattern": "^[A-Z]+$"}, "additionalProperties": {"type": "string"}},
			"c": {"if": {"const": 1}, "then": {"type": "integer"}, "else": {"type": "string"}},
			"r": {"$ref": "#/$defs/one"},
			"a": {"anyOf": [{"type": "boolean"}, {"allOf": [{"type": "string"}, {"minLength": 3}]}]}
		},
		"$defs": {"one": {"const": 1}}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	good := map[string]any{"n": int64(2), "s": "abc", "l": []any{"x", "y"}, "e": map[string]any{"AB": "v"},
		"c": "text", "r": float64(1), "a": true}
	if p := s.Validate(good); len(p) != 0 {
		t.Fatalf("good: %v", p)
	}
	for name, v := range map[string]map[string]any{
		"missing n":      {},
		"unknown key":    {"n": 1, "x": 1},
		"not integer":    {"n": 1.5},
		"below minimum":  {"n": 0},
		"short":          {"n": 1, "s": "a"},
		"pattern":        {"n": 1, "s": "bb"},
		"not":            {"n": 1, "s": "ab"},
		"repeated":       {"n": 1, "l": []any{"x", "x"}},
		"prefix":         {"n": 1, "l": []any{"y"}},
		"too many":       {"n": 1, "l": []any{"x", "y", "z"}},
		"property name":  {"n": 1, "e": map[string]any{"ab": "v"}},
		"else":           {"n": 1, "c": 2},
		"ref":            {"n": 1, "r": 2},
		"any of":         {"n": 1, "a": "ab"},
		"bool is no int": {"n": true},
	} {
		if p := s.Validate(v); len(p) == 0 {
			t.Errorf("%s: accepted %v", name, v)
		}
	}
}

// A pattern may use ECMA-262's \uXXXX escapes, as A2.6's text form does.
func TestPatternTakesUnicodeEscapes(t *testing.T) {
	s, err := New([]byte(`{"type":"string","pattern":"^[^\\u0000-\\u001f\\u2028]+$"}`))
	if err != nil {
		t.Fatal(err)
	}
	for v, ok := range map[string]bool{"Ward 4": true, "a\tb": false, "a b": false} {
		if err := s.Validate(v); (err == nil) != ok {
			t.Errorf("%q: %v", v, err)
		}
	}
	if got := ecmaEscapes(`\\u0041\u0041`); got != `\\u0041\x{0041}` {
		t.Errorf("ecmaEscapes: %s", got)
	}
}

// A schema may name a sibling of its set by a relative reference, as
// Machine's decisions schema names the backbar.yaml schema, and a
// reference to a schema outside the set is refused.
func TestSiblingReference(t *testing.T) {
	a := []byte(`{"$id": "https://example.org/v1/a.json", "$defs": {"name": {"type": "string", "pattern": "^[a-z]+$"}}}`)
	b := []byte(`{"$id": "https://example.org/v1/b.json", "type": "object", "properties": {"n": {"$ref": "a.json#/$defs/name"}}}`)
	set, err := NewSet(a, b)
	if err != nil {
		t.Fatal(err)
	}
	if probs := set[1].Validate(map[string]any{"n": "ok"}); len(probs) != 0 {
		t.Errorf("a valid value: %v", probs)
	}
	if probs := set[1].Validate(map[string]any{"n": "Not"}); len(probs) != 1 {
		t.Errorf("a value the sibling refuses: %v", probs)
	}
	if _, err := NewSet(b); err == nil {
		t.Error("a reference to a schema outside the set was accepted")
	}
	if _, err := New([]byte(`{"$ref": "https://example.org/x.json#/a"}`)); err == nil {
		t.Error("an absolute reference was accepted")
	}
}

func TestMaxLengthCountsCodePoints(t *testing.T) {
	s, err := New([]byte(`{"type":"string","maxLength":2}`))
	if err != nil {
		t.Fatal(err)
	}
	for v, ok := range map[string]bool{"": true, "é⚓": true, "é⚓a": false, "aaa": false} {
		if problems := s.Validate(v); (len(problems) == 0) != ok {
			t.Errorf("%q: %v", v, problems)
		}
	}
}
