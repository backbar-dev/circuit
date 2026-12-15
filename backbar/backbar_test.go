package backbar

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVendoredSchemaDigest(t *testing.T) {
	sum := sha256.Sum256(schemaJSON)
	if got := hex.EncodeToString(sum[:]); got != SchemaSHA256 {
		t.Fatalf("schema/v1/backbar.schema.json has sha256 %s, want %s (Machine %s)", got, SchemaSHA256, SchemaCommit)
	}
	if schemas.err != nil {
		t.Fatal(schemas.err)
	}
}

// marking reads an invalid example's "# check:" line.
func marking(t *testing.T, b []byte) string {
	t.Helper()
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "# check:"); ok {
			return strings.TrimSpace(v)
		}
	}
	t.Fatal("no # check: line")
	return ""
}

// machineOnly are the invalid examples marked "tool" whose rule needs the
// decisions file, the server or the image, so Circuit accepts them and
// Machine refuses them.
var machineOnly = map[string]bool{
	"pair-card-without-grant":            true,
	"pair-memory-above-default":          true,
	"pair-public-method-widened":         true,
	"pair-public-without-grant":          true,
	"pair-service-without-pin":           true,
	"pair-stale-grant":                   true,
	"postgres-backup-without-postgresql": true, // needs the service's image
	"storage-names-a-file":               true, // needs the image
	// pair-outbound-any-without-grant, pair-any-without-third-party and
	// pair-site-max-body-without-grant are refused here too, because an app built on Circuit is never a
	// third-party product.
}

func TestSharedExamples(t *testing.T) {
	valid, _ := filepath.Glob("testdata/examples/valid/*.backbar.yaml")
	invalid, _ := filepath.Glob("testdata/examples/invalid/*.backbar.yaml")
	if len(valid) < 10 || len(invalid) < 80 {
		t.Fatalf("the vendored examples are missing: %d valid, %d invalid", len(valid), len(invalid))
	}
	for _, p := range valid {
		name := strings.TrimSuffix(filepath.Base(p), ".backbar.yaml")
		t.Run("valid/"+name, func(t *testing.T) {
			f, err := Load(p)
			if name == "third-party" || name == "third-party-public" {
				if err == nil {
					t.Fatal("a third-party product's coarse forms were accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(f.Routes) == 0 {
				t.Fatal("no routes")
			}
		})
	}
	for _, p := range invalid {
		name := strings.TrimSuffix(filepath.Base(p), ".backbar.yaml")
		t.Run("invalid/"+name, func(t *testing.T) {
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			check := marking(t, b)
			_, err = Parse(b)
			if check == "schema" || !machineOnly[name] {
				if err == nil {
					t.Fatalf("accepted an example marked %q", check)
				}
				return
			}
			if err != nil {
				t.Fatalf("refused an example whose rule is Machine's: %v", err)
			}
		})
	}
}

func TestSchemaVerdictIsTheSchemas(t *testing.T) {
	// An example marked schema must be refused by the schema itself, not
	// only by a later check, so the vendored validator agrees with
	// Machine's.
	invalid, _ := filepath.Glob("testdata/examples/invalid/*.backbar.yaml")
	for _, p := range invalid {
		b, _ := os.ReadFile(p)
		doc, err := decodeYAML(b)
		if err != nil {
			continue // duplicate-key, refused before the schema
		}
		probs := schemas.file.Validate(doc)
		if got, want := len(probs) > 0, marking(t, b) == "schema"; got != want {
			t.Errorf("%s: the schema refuses it: %v, but it is marked schema: %v (%v)", filepath.Base(p), got, want, probs)
		}
	}
}

const base = `backbar: 1
name: notices
title: Notices
site: { subdomain: notices, port: 8080 }
data: { class: none }
`

func parse(t *testing.T, rest string) (*File, error) {
	t.Helper()
	return Parse([]byte(base + rest))
}

func TestReadersDefaultToPerson(t *testing.T) {
	f, err := parse(t, "routes:\n  - { path: /, methods: [GET], who: user }\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Routes[0].Readers; len(got) != 1 || got[0] != ReaderPerson {
		t.Fatalf("readers %v, want [person]", got)
	}
}

func TestRefusals(t *testing.T) {
	for name, rest := range map[string]string{
		"alias":         "routes:\n  - &r { path: /, methods: [GET], who: user }\n  - *r\n",
		"tag":           "routes:\n  - { path: !!str /, methods: [GET], who: user }\n",
		"two documents": "routes:\n  - { path: /, methods: [GET], who: user }\n---\nbackbar: 1\n",
		"role twice": "roles: [{ name: a, label: A }, { name: a, label: B }]\n" +
			"routes:\n  - { path: /, methods: [GET], who: a }\n",
		"public with card readers": "routes:\n  - { path: /, methods: [GET], who: public, readers: [card] }\n",
		"undeclared service setting": "routes:\n  - { path: /, methods: [GET], who: user }\n" +
			"services:\n  - { name: db, image: postgres, environment: { P: \"${NOPE}\" } }\n",
		"circuit unknown key": "routes:\n  - { path: /, methods: [GET], who: user }\ncircuit: { teams: [] }\n",
		"circuit bad mode": "routes:\n  - { path: /, methods: [GET], who: user }\n" +
			"circuit: { records: [{ table: notes, label: Notes, read: everyone }] }\n",
		"login own": "routes:\n  - { path: /, methods: [GET], who: user }\nlogin: own\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parse(t, rest)
			if err == nil {
				t.Fatal("accepted")
			}
			var e *Error
			if name != "alias" && name != "tag" && name != "two documents" && !errors.As(err, &e) {
				t.Fatalf("not an *Error: %v", err)
			}
		})
	}
}

func TestCircuitKey(t *testing.T) {
	f, err := parse(t, `roles: [{ name: admin, label: Administrator }]
routes:
  - { path: /, methods: [GET], who: user }
circuit:
  records:
    - { table: notes, label: Notes, owner: owner_email, read: private, change: managed:admin }
  libraries:
    - { module: gopkg.in/yaml.v3, purpose: Reads the brand file }
`)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Circuit.Records) != 1 || f.Circuit.Records[0].Change != "managed:admin" || len(f.Circuit.Libraries) != 1 {
		t.Fatalf("circuit %+v", f.Circuit)
	}
}

func TestPatternOverlap(t *testing.T) {
	type tc struct {
		a, b         string
		roleA, roleB bool
		ok           bool
	}
	for _, c := range []tc{
		{"/a/*/c", "/a/b/*", true, true, false},
		{"/a/*", "/a/**", true, true, true},
		{"/**", "/static/**", true, false, true},
		{"/", "/static/**", true, false, true},
		{"/maps/*/edits", "/maps/*/*.geojson", true, false, false},
		{"/maps/*/edits", "/maps/*/*.geojson", false, false, true},
		{"/calendar/*.ics", "/calendar/team.ics", false, false, true},
		{"/x/a", "/x/a.json", true, true, true},
		{"/x/*.gz", "/x/*.tar.gz", false, false, true},
		{"/x/*.gz", "/x/*.zip", false, false, true},
		{"/a/b", "/a/c", true, true, true},
		{"/a/**", "/b/**", true, true, true},
		{"/a/*/x", "/a/b/**", true, true, false},
	} {
		a, err := parsePattern(c.a, c.roleA)
		if err != nil {
			t.Fatal(err)
		}
		b, err := parsePattern(c.b, c.roleB)
		if err != nil {
			t.Fatal(err)
		}
		ok := !meets(a, b) || within(a, b) || within(b, a)
		if ok != c.ok {
			t.Errorf("%s (role %v) and %s (role %v): allowed %v, want %v", c.a, c.roleA, c.b, c.roleB, ok, c.ok)
		}
	}
}
