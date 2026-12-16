package backbar

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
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
// TestSharedExamples judges Machine's shared examples by the mark on each
// (B16). An example marked tool needs the decisions file or the server, so
// only Machine can judge it, and Circuit skips it, valid or invalid. An
// invalid example marked schema or file is refused from backbar.yaml alone.
// A valid example not marked tool is accepted.
func TestSharedExamples(t *testing.T) {
	valid, _ := filepath.Glob("testdata/examples/valid/*.backbar.yaml")
	invalid, _ := filepath.Glob("testdata/examples/invalid/*.backbar.yaml")
	if len(valid) < 10 || len(invalid) < 20 {
		t.Fatalf("the vendored examples are missing: %d valid, %d invalid", len(valid), len(invalid))
	}
	judged := 0
	for _, p := range append(valid, invalid...) {
		isValid := strings.Contains(p, "/valid/")
		name := strings.TrimSuffix(filepath.Base(p), ".backbar.yaml")
		kind := map[bool]string{true: "valid/", false: "invalid/"}[isValid]
		t.Run(kind+name, func(t *testing.T) {
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			check, marked := marking(b)
			switch {
			case check == "tool":
				t.Skip("marked tool: only Machine can judge it")
			case isValid:
				if _, err := Parse(b); err != nil {
					t.Fatal(err)
				}
			case !marked:
				t.Fatal("an invalid example with no # check: line")
			case check != "schema" && check != "file":
				t.Fatalf("an unknown mark %q", check)
			default:
				if _, err := Parse(b); err == nil {
					t.Fatalf("accepted an example marked %s", check)
				}
			}
			judged++
		})
	}
	if judged == 0 {
		t.Fatal("no example was judged")
	}
}

// marking is an example's # check: mark, and whether it has one.
func marking(b []byte) (string, bool) {
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "# check:"); ok {
			return strings.TrimSpace(v), true
		}
	}
	return "", false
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
		check, _ := marking(b)
		if got, want := len(probs) > 0, check == "schema"; got != want {
			t.Errorf("%s: the schema refuses it: %v, but it is marked schema: %v (%v)", filepath.Base(p), got, want, probs)
		}
	}
}

const base = `backbar: 1
name: notices
title: Notices
site: { health: { command: [CMD, /app, -healthcheck] } }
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
		"alias": "routes:\n  - &r { path: /, methods: [GET], who: user }\n  - *r\n",
		// Revision 13: readers include person (J4), and texts keep A2.6's form.
		"readers without person": "routes:\n  - { path: /, methods: [GET], who: user, readers: [network] }\n",
		"a label with a tab":     "roles: [{ name: a, label: \"A\\tB\" }]\nroutes:\n  - { path: /, methods: [GET], who: a }\n",
		"a label with U+2028":    "roles: [{ name: a, label: \"A\\u2028B\" }]\nroutes:\n  - { path: /, methods: [GET], who: a }\n",
		"a purpose with U+202E":  "settings: [{ name: KEY, secret: true, required: true, purpose: \"for \\u202Email\" }]\nroutes:\n  - { path: /, methods: [GET], who: user }\n",
		"tag":                    "routes:\n  - { path: !!str /, methods: [GET], who: user }\n",
		"two documents":          "routes:\n  - { path: /, methods: [GET], who: user }\n---\nbackbar: 1\n",
		"role twice": "roles: [{ name: a, label: A }, { name: a, label: B }]\n" +
			"routes:\n  - { path: /, methods: [GET], who: a }\n",
		"public with card readers": "routes:\n  - { path: /, methods: [GET], who: public, readers: [card] }\n",
		"undeclared service setting": "routes:\n  - { path: /, methods: [GET], who: user }\n" +
			"services:\n  - { name: db, image: postgres, environment: { P: \"${NOPE}\" } }\n",
		"circuit unknown key": "routes:\n  - { path: /, methods: [GET], who: user }\ncircuit: { teams: [] }\n",
		"circuit bad mode": "routes:\n  - { path: /, methods: [GET], who: user }\n" +
			"circuit: { records: [{ table: notes, label: Notes, read: everyone }] }\n",
		"login own": "routes:\n  - { path: /, methods: [GET], who: user }\nlogin: own\n",
		// Revision 10's route rules (A3, "Overlap").
		"suffix cover, exact": "roles: [{ name: admin, label: A }]\nroutes:\n" +
			"  - { path: /report, methods: [GET], who: admin }\n  - { path: /report.json, methods: [GET], who: public }\n",
		"suffix cover, after **": "roles: [{ name: admin, label: A }]\nroutes:\n" +
			"  - { path: /a/b/**, methods: [GET], who: admin }\n  - { path: /a/b.json, methods: [GET], who: public }\n",
		"a wildcard route": "roles: [{ name: editor, label: E }]\nroutes:\n" +
			"  - { path: /maps/*/edits, methods: [GET], who: editor }\n",
		"suffix cover, webhook": "roles: [{ name: admin, label: A }]\nroutes:\n" +
			"  - { path: /hooks/x, methods: [GET], who: admin }\n  - { path: /hooks/x.gh, methods: [POST], who: webhook }\n",
		"method twice": "roles: [{ name: admin, label: A }]\nroutes:\n" +
			"  - { path: /x, methods: [GET, POST], who: user }\n  - { path: /x, methods: [POST], who: admin }\n",
		"delete readers differ from post": "routes:\n" +
			"  - { path: /notes/**, methods: [POST], who: user, readers: [person, network] }\n  - { path: /notes/**, methods: [DELETE], who: user }\n",
		// The method rule (revision 12, A3).
		"GET for a role beside POST for user": "roles: [{ name: admin, label: A }]\nroutes:\n" +
			"  - { path: /notes/**, methods: [POST], who: user }\n  - { path: /notes/**, methods: [GET], who: admin }\n",
		"DELETE for a role on a covering pattern": "roles: [{ name: admin, label: A }]\nroutes:\n" +
			"  - { path: /notes/a, methods: [POST], who: user }\n  - { path: /notes/**, methods: [DELETE], who: admin }\n",
		"DELETE for a role through a suffix": "roles: [{ name: admin, label: A }]\nroutes:\n" +
			"  - { path: /report.json, methods: [POST], who: user }\n  - { path: /report, methods: [DELETE], who: admin }\n",
		"GET for a role beside a public POST": "roles: [{ name: admin, label: A }]\nroutes:\n" +
			"  - { path: /form, methods: [POST], who: public }\n  - { path: /form, methods: [GET], who: admin }\n",
		"GET with fewer readers than the POST": "routes:\n" +
			"  - { path: /n/**, methods: [POST], who: user, readers: [person, network] }\n  - { path: /n/**, methods: [GET], who: user }\n",
		"too many routes": "routes:\n" + manyRoutes(MaxRoutes+1),
		// F1: a POST on a pattern within a DELETE's pattern must match it.
		"delete across patterns": "roles: [{ name: admin, label: A }]\nroutes:\n" +
			"  - { path: /notes/a, methods: [GET, POST], who: user }\n  - { path: /notes/**, methods: [DELETE], who: admin }\n",
		"delete readers across patterns": "routes:\n" +
			"  - { path: /n/a, methods: [POST], who: user, readers: [person, network] }\n  - { path: /n/**, methods: [DELETE], who: user }\n",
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
			// Each case is refused for its own rule, not for a wildcard.
			if name != "a wildcard route" && strings.Contains(err.Error(), "is an address or a folder") {
				t.Fatalf("refused for its syntax: %v", err)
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

func manyRoutes(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "  - { path: /r%d, methods: [GET], who: user }\n", i)
	}
	return b.String()
}

// Files that revision 15's rules allow, through Parse.
func TestRulesAllow(t *testing.T) {
	for name, rest := range map[string]string{
		"a role /report beside a role /report.json, with the same who": "routes:\n" +
			"  - { path: /report, methods: [GET], who: user }\n  - { path: /report.json, methods: [GET], who: user }\n",
		"an admin address inside a user folder": "roles: [{ name: admin, label: A }]\nroutes:\n" +
			"  - { path: /calendar/team.ics, methods: [GET], who: admin }\n  - { path: /calendar/**, methods: [GET], who: user }\n",
		"public /** beside a role /admin/**": "roles: [{ name: admin, label: A }]\nroutes:\n" +
			"  - { path: /**, methods: [GET], who: public }\n  - { path: /admin/**, methods: [GET], who: admin }\n",
		"public /** beside a role /report": "roles: [{ name: admin, label: A }]\nroutes:\n" +
			"  - { path: /**, methods: [GET], who: public }\n  - { path: /report, methods: [GET], who: admin }\n",
		"public and role share a pattern": "routes:\n  - { path: /feed, methods: [GET], who: public }\n  - { path: /feed, methods: [POST], who: user }\n",
		"another base":                    "routes:\n  - { path: /a/b/**, methods: [GET], who: user }\n  - { path: /a/bc.json, methods: [GET], who: public }\n",
		"put matches post": "routes:\n  - { path: /n/**, methods: [POST, PUT], who: user, readers: [network, person] }\n" +
			"  - { path: /n/**, methods: [DELETE], who: user, readers: [person, network] }\n",
		"at the cap": "routes:\n" + manyRoutes(MaxRoutes),
		// The method rule allows a broader who on the other method.
		"PUT for user beside POST for a role": "roles: [{ name: admin, label: A }]\nroutes:\n" +
			"  - { path: /sync/**, methods: [POST], who: admin }\n  - { path: /sync/**, methods: [PUT], who: user }\n",
		"a public GET beside a POST for user": "routes:\n" +
			"  - { path: /feed, methods: [GET], who: public }\n  - { path: /feed, methods: [POST], who: user }\n",
	} {
		if _, err := parse(t, rest); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A plain key that a YAML 1.1 reader may read as a boolean, in any mapping
// and any case, and a plain scalar PyYAML cannot construct, are refused.
// envON, envYES and eq_title are the review's cases, which Machine's reader
// refuses.
func TestYAML11KeysAndScalars(t *testing.T) {
	const head = "backbar: 1\nname: notices\ntitle: Notices\nsite:\n  health: { command: [CMD, /app/healthcheck] }\ndata: { class: none }\n"
	const route = "routes:\n  - { path: /**, methods: [GET], who: user }\n"
	cases := map[string]string{
		"envON":    head + "settings:\n  - { name: X, secret: false, required: false }\nrun:\n  environment:\n    ON: \"1\"\n" + route,
		"envYES":   head + "services:\n  - name: worker\n    image: app\n    environment:\n      YES: \"1\"\n" + route,
		"eq_title": strings.Replace(head, "title: Notices", "title: =", 1) + route,
	}
	for _, v := range []string{"2001-12-14 21:59:43.10 -5", "2001-12-14t21:59:43Z", "2001-1-4 1:59:43"} {
		cases["timestamp "+v] = strings.Replace(head, "title: Notices", "title: "+v, 1) + route
	}
	for _, k := range []string{"y", "N", "oN", "Off", "yes", "NO", "True"} {
		cases["key "+k] = head + "run:\n  environment:\n    " + k + ": \"1\"\n" + route
	}
	for name, src := range cases {
		if _, err := Parse([]byte(src)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	for _, k := range []string{`"ON"`, `'YES'`, "ONE", "YESTERDAY"} {
		src := head + "run:\n  environment:\n    " + k + ": \"1\"\n" + route
		if _, err := Parse([]byte(src)); err != nil {
			t.Errorf("key %s: %v", k, err)
		}
	}
	if _, err := Parse([]byte(strings.Replace(head, "title: Notices", `title: "="`, 1) + route)); err != nil {
		t.Errorf("a quoted = title: %v", err)
	}
}

// YAML that a YAML 1.1 reader, such as Machine's, reads otherwise than
// yaml.v3 is refused, so the two never disagree on a value.
func TestYAMLReadersAgree(t *testing.T) {
	route := "routes:\n  - { path: /, methods: [GET], who: user }\n"
	for _, port := range []string{"08080", "0o17620", "0x1F90", "017620", "8_080", "+8080", "8080.0", "2:14:00"} {
		withPort := strings.Replace(base, "site: { ", "site: { port: 8080, ", 1)
		if withPort == base {
			t.Fatal("the base file has no site key")
		}
		if _, err := Parse([]byte(withPort + route)); err != nil {
			t.Fatalf("port 8080: %v", err)
		}
		if _, err := Parse([]byte(strings.Replace(withPort, "8080", port, 1) + route)); err == nil {
			t.Errorf("port %s was accepted", port)
		}
	}
	for _, title := range []string{"yes", "Off", "NO"} {
		if _, err := Parse([]byte(strings.Replace(base, "title: Notices", "title: "+title, 1) + route)); err == nil {
			t.Errorf("title %s was accepted unquoted", title)
		}
		if _, err := Parse([]byte(strings.Replace(base, "title: Notices", "title: \""+title+"\"", 1) + route)); err != nil {
			t.Errorf("title %q, quoted: %v", title, err)
		}
	}
	// A malformed document after the first is refused, not ignored.
	if _, err := Parse([]byte(base + route + "---\n: : [\n")); err == nil {
		t.Error("a malformed second document was accepted")
	}
}

// FuzzParse feeds the shared examples, changed, to Parse. A file Parse
// accepts must also yield its document and its manifest without a panic.
func FuzzParse(f *testing.F) {
	ps, _ := filepath.Glob("testdata/examples/*/*.yaml")
	for _, p := range ps {
		b, err := os.ReadFile(p)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		file, err := Parse(b)
		if err != nil {
			return
		}
		_ = file.Document()
		_, _ = file.Manifest()
	})
}

// Revision 11's rules on settings, services and names. The vendored schema
// is revision 10's until Machine #30 carries revision 11, so these build
// the File directly and run the checks one file can show.
func TestRevision11FileRules(t *testing.T) {
	route := []Route{{Path: "/", Methods: []string{"GET"}, Who: WhoUser, Readers: []string{ReaderPerson}}}
	v := "redis:6379"
	pg := map[string]string{"POSTGRES_DB": "notes"}
	pgData := []Storage{{Path: "/var/lib/postgresql/data", Kind: "data", Backup: "postgres"}}
	hc := &ServiceHealth{Command: []string{"CMD", "/health"}}
	for name, c := range map[string]struct {
		f    File
		want string
	}{
		"-- in the name":             {File{Name: "a--b", Routes: route}, "holds --"},
		"a secret's default":         {File{Name: "a", Routes: route, Settings: []Setting{{Name: "K", Secret: true, Default: &v}}}, "only a setting with secret: false"},
		"run names no setting":       {File{Name: "a", Routes: route, Run: &Run{Environment: map[string]string{"X": "${NOPE}"}}}, "run: environment X names ${NOPE}"},
		"a ceiling below 16m":        {File{Name: "a", Routes: route, Resources: Resources{Memory: "15m"}}, "below 16m"},
		"a service below 16m":        {File{Name: "a", Routes: route, Services: []Service{{Name: "db", Image: "postgres:16", Memory: "16000k", Environment: map[string]string{"POSTGRES_DB": "a"}}}}, "below 16m"},
		"POSTGRES_DB template1":      {File{Name: "a", Routes: route, Services: []Service{{Name: "db", Image: "postgres:16", Environment: map[string]string{"POSTGRES_DB": "template1"}}}}, "must be a plain name"},
		"POSTGRES_DB with a capital": {File{Name: "a", Routes: route, Services: []Service{{Name: "db", Image: "postgres:16", Environment: map[string]string{"POSTGRES_DB": "Notes"}}}}, "must be a plain name"},
		// Revision 16's A2.2 and A5.
		"two postgres folders": {File{Name: "a", Routes: route, Services: []Service{{Name: "db", Image: "postgres:16", Environment: pg, Storage: []Storage{{Path: "/a", Kind: "data", Backup: "postgres"}, {Path: "/b", Kind: "data", Backup: "postgres"}}}}}, "at most one"},
		// Revision 17's engines: a data folder, backup postgres or none, and no cache.
		"engine default backup":             {File{Name: "a", Routes: route, Services: []Service{{Name: "db", Image: "mariadb:11.4", Storage: []Storage{{Path: "/var/lib/mysql", Kind: "data"}}}}}, "takes the default backup, files"},
		"sqlite on an engine":               {File{Name: "a", Routes: route, Services: []Service{{Name: "db", Image: "redis:7", Storage: []Storage{{Path: "/data", Kind: "data", Backup: "sqlite"}}}}}, "has backup: sqlite"},
		"a cache on an engine":              {File{Name: "a", Routes: route, Services: []Service{{Name: "db", Image: "redis:7", Storage: []Storage{{Path: "/data", Kind: "data", Backup: "none"}, {Path: "/c", Kind: "cache"}}}}}, "is a cache folder"},
		"postgres folder needs POSTGRES_DB": {File{Name: "a", Routes: route, Services: []Service{{Name: "db", Image: "ghcr.io/x/postgres:14", Storage: []Storage{{Path: "/d", Kind: "data", Backup: "postgres"}}}}}, "sets POSTGRES_DB"},
		"relax no_health":                   {File{Name: "a", Routes: route, Services: []Service{{Name: "s", Image: "img:1", Relax: []string{"no_health"}}}}, "relax no_health is not root or writable_root"},
		"card in readers":                   {File{Name: "a", Routes: []Route{{Path: "/", Methods: []string{"GET"}, Who: WhoUser, Readers: []string{ReaderPerson, ReaderCard}}}}, "card is never written in readers"},
		"a card page on a folder":           {File{Name: "a", Routes: []Route{{Path: "/c/**", Methods: []string{"GET"}, Who: WhoUser, CardPage: "Card"}}}, "a card page is an address"},
		"a card page for a plain role":      {File{Name: "a", Roles: []Role{{Name: "admin"}}, Routes: []Route{{Path: "/c", Methods: []string{"GET"}, Who: "admin", CardPage: "Card"}}}, "a card page is an address"},
		"a card role without a page":        {File{Name: "a", Roles: []Role{{Name: "porter", Card: true}}, Routes: route}, "declares a card page"},
		"an outbound port":                  {File{Name: "a", Routes: route, Outbound: []Outbound{{Host: "smtp.example.org:587"}}}, "names a port"},
		"capabilities without root":         {File{Name: "a", Routes: route, Services: []Service{{Name: "s", Image: "img:1", Health: hc, Capabilities: []string{"CHOWN"}}}}, "needs relax: [root]"},
		"a capability outside seven":        {File{Name: "a", Routes: route, Services: []Service{{Name: "s", Image: "img:1", Health: hc, Relax: []string{"root"}, Capabilities: []string{"DAC_READ_SEARCH"}}}}, "not one of the seven"},
		"web capabilities without root":     {File{Name: "a", Routes: route, Capabilities: []string{"SETUID"}}, "capabilities: capabilities needs relax: [root]"},
		"relax on image app":                {File{Name: "a", Routes: route, Services: []Service{{Name: "w", Image: "app", Health: hc, Relax: []string{"root"}}}}, "image: app"},
		"POSTGRES_DB of 35 characters":      {File{Name: "a", Routes: route, Services: []Service{{Name: "db", Image: "postgres:16", Environment: map[string]string{"POSTGRES_DB": strings.Repeat("a", 35)}}}}, "at most 34 characters"},
		"a service named files":             {File{Name: "a", Routes: route, Services: []Service{{Name: "files", Image: "img:1", Health: hc}}}, "a name the platform keeps"},
		"a service named app":               {File{Name: "a", Routes: route, Services: []Service{{Name: "app", Image: "img:1", Health: hc}}}, "a name the platform keeps"},
		"-- in a service's name":            {File{Name: "a", Routes: route, Services: []Service{{Name: "db--x", Image: "img:1", Health: hc}}}, "the name holds --"},
		"a copy named deploy-":              {File{Name: "deploy-notes", Routes: route}, "begins deploy-"},
		"a copy named egress-":              {File{Name: "egress-x", Routes: route}, "begins egress-"},
		"a copy named caddy":                {File{Name: "caddy", Routes: route}, "keeps for its own containers"},
		"files on mariadb":                  {File{Name: "a", Routes: route, Services: []Service{{Name: "db", Image: "mariadb:11.4", Health: hc, Storage: []Storage{{Path: "/var/lib/mysql", Kind: "data", Backup: "files"}}}}}, "is a known database engine"},
		"files on bitnami redis":            {File{Name: "a", Routes: route, Services: []Service{{Name: "db", Image: "docker.io/bitnami/redis:7@sha256:00", Health: hc, Storage: []Storage{{Path: "/data", Kind: "data", Backup: "files"}}}}}, "is a known database engine"},
		"files on library postgres":         {File{Name: "a", Routes: route, Services: []Service{{Name: "db", Image: "library/postgres:16", Environment: pg, Storage: []Storage{{Path: "/d", Kind: "data", Backup: "files"}}}}}, "is a known database engine"},
		"storage on image app":              {File{Name: "a", Routes: route, Services: []Service{{Name: "w", Image: "app", Health: hc, Storage: []Storage{{Path: "/d", Kind: "data", Backup: "files"}}}}}, "image: app"},
	} {
		probs := c.f.check()
		if !strings.Contains(strings.Join(probs, "\n"), c.want) {
			t.Errorf("%s: %v, want %q", name, probs, c.want)
		}
	}
	// 16384k is 16m in binary units.
	if probs := (&File{Name: "a", Routes: route, Resources: Resources{Memory: "16384k"}}).check(); len(probs) != 0 {
		t.Errorf("a 16384k ceiling: %v", probs)
	}
	ok := File{Name: "a", Routes: route, Settings: []Setting{{Name: "REDIS", Default: &v}},
		Run:       &Run{Environment: map[string]string{"X": "${REDIS}"}},
		Resources: Resources{Memory: "16m"}}
	if probs := ok.check(); len(probs) != 0 {
		t.Errorf("a plain setting's default, a ${NAME} in run and a 16m ceiling: %v", probs)
	}
	// The proxy's address may be named in run.environment and in a
	// service's environment without being declared (A5, A6); another
	// platform setting may not.
	proxy := File{Name: "a", Routes: route,
		Run:      &Run{Environment: map[string]string{"TRUSTED": "${BACKBAR_PROXY_ADDRESS}"}},
		Services: []Service{{Name: "s", Image: "postgres:16", Environment: map[string]string{"POSTGRES_DB": "a", "GF_AUTH_PROXY_WHITELIST": "${BACKBAR_PROXY_ADDRESS}"}, Storage: pgData}}}
	if probs := proxy.check(); len(probs) != 0 {
		t.Errorf("${BACKBAR_PROXY_ADDRESS} in run and a service: %v", probs)
	}
	other := File{Name: "a", Routes: route, Services: []Service{{Name: "s", Image: "postgres:16", Environment: map[string]string{"POSTGRES_DB": "a", "X": "${BACKBAR_MAIL_HOST}"}}}}
	if probs := other.check(); !strings.Contains(strings.Join(probs, "\n"), "names ${BACKBAR_MAIL_HOST}") {
		t.Errorf("${BACKBAR_MAIL_HOST} in a service: %v", probs)
	}
	// A2.2's engines, by the last component of the repository (round 18).
	for image, want := range map[string]bool{
		"ghcr.io/immich-app/postgres:14": true, "docker.io/bitnami/redis:7@sha256:00": true, "pgvector/pgvector:pg16": true,
		"container-registry.oracle.com/mysql/community-server:8.4": true, "eqalpha/keydb": true, "tensorchord/postgres-vectors:1": true,
		"cockroachdb/cockroach:v24": true, "percona/percona-server-mongodb:7.0": true, "localhost:5000/mariadb-custom:1": true, "minio/minio:latest": false,
		"nginx:1.27": false, "example.org/postgresql/tools:1": false, "redisinsight/redisinsight": false,
	} {
		if got := databaseEngine(image); got != want {
			t.Errorf("databaseEngine(%s) = %v, want %v", image, got, want)
		}
	}
	// A POSTGRES_DB of 34 characters, and names beside the kept ones.
	edge := File{Name: "deployer", Routes: route, Services: []Service{{Name: "files-store", Image: "img:1", Health: hc},
		{Name: "db", Image: "postgres:16", Environment: map[string]string{"POSTGRES_DB": strings.Repeat("a", 34)}, Storage: pgData}}}
	if probs := edge.check(); len(probs) != 0 {
		t.Errorf("names beside the kept ones: %v", probs)
	}
	// What revision 17 accepts: a service's data folder with the default
	// backup, sqlite on a service, an engine backed up by postgres or none,
	// a service with no health, a card role with its card page, and the web
	// service and a service keeping some of the seven capabilities as root.
	fine := File{Name: "a", Relax: []string{"root"}, Capabilities: []string{"CHOWN", "SETUID", "SETGID"},
		Roles: []Role{{Name: "porter", Card: true}},
		Routes: []Route{{Path: "/", Methods: []string{"GET"}, Who: WhoUser, Readers: []string{ReaderPerson}},
			{Path: "/card", Methods: []string{"GET"}, Who: "porter", Readers: []string{ReaderPerson}, CardPage: "Porter card"}},
		Outbound: []Outbound{{Host: "api.example.org"}},
		Services: []Service{
			{Name: "store", Image: "img:1", Storage: []Storage{{Path: "/data", Kind: "data"}}},
			{Name: "lite", Image: "img:3", Storage: []Storage{{Path: "/db", Kind: "data", Backup: "sqlite"}}},
			{Name: "db", Image: "postgres:16", Environment: pg, Storage: []Storage{{Path: "/var/lib/postgresql/data", Kind: "data", Backup: "postgres"}}},
			{Name: "cache", Image: "redis:7", Storage: []Storage{{Path: "/data", Kind: "data", Backup: "none"}}},
			{Name: "prod", Image: "img:2", Relax: []string{"root", "writable_root"}, Capabilities: []string{"DAC_OVERRIDE", "FOWNER", "FSETID", "KILL"}},
		}}
	// An engine with no data folder keeps nothing, and is allowed.
	if probs := (&File{Name: "a", Routes: route, Services: []Service{{Name: "cache", Image: "redis:7"}}}).check(); len(probs) != 0 {
		t.Errorf("an engine with no data folder: %v", probs)
	}
	if probs := fine.check(); len(probs) != 0 {
		t.Errorf("revision 17's accepted storage, cards and capabilities: %v", probs)
	}
	if got := (Storage{Kind: "data"}).BackupMethod(); got != "files" {
		t.Errorf("a data folder's default backup is %q, want files", got)
	}
	if got := (Site{}).PortOrDefault(); got != 8080 {
		t.Errorf("the default port is %d, want 8080", got)
	}
}

// The schema refuses readers without person; the Go check is a second line
// for a File built in code (addendum 1, J4).
func TestReadersNeedPersonWithoutTheSchema(t *testing.T) {
	f := File{Name: "a", Routes: []Route{{Path: "/", Methods: []string{"GET"}, Who: WhoUser, Readers: []string{ReaderNetwork}}}}
	if probs := f.check(); len(probs) == 0 || !strings.Contains(strings.Join(probs, "\n"), "readers must include person") {
		t.Fatalf("got %v", probs)
	}
}

// breaksRule is the rule an example's # breaks: line names, such as
// "# breaks: A3, rule 2: …", or 0.
var breaksRule = regexp.MustCompile(`(?m)^# breaks: A3, rule ([1-4])\b`)

// Every invalid example marked file whose # breaks: line names one of A3's
// four rules is refused by that rule, so an example that a syntax error or
// another rule refuses first does not pass for the rule it was written for.
func TestSharedExamplesBreakTheirRule(t *testing.T) {
	invalid, _ := filepath.Glob("testdata/examples/invalid/*.backbar.yaml")
	for _, p := range invalid {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		m := breaksRule.FindSubmatch(b)
		if check, _ := marking(b); m == nil || check != "file" {
			continue
		}
		want := fmt.Sprintf("(A3, rule %s)", m[1])
		if _, err := Parse(b); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want rule %s", filepath.Base(p), err, m[1])
		}
	}
}
