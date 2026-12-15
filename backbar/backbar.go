// Package backbar reads an app's backbar.yaml, version 1: the file that says
// what an app is and what it asks for. Machine publishes the definition and
// its JSON Schema in spec/backbar-yaml/v1/; this package carries a copy of
// the schema, pinned to one Machine commit and checked by its sha256.
//
// Parse refuses a file that
//   - is not well-formed YAML, uses an alias, a tag or a non-text key, or
//     repeats a key (A7);
//   - breaks the schema;
//   - breaks a rule A2 and A3 leave to a tool that one file can show: the
//     overlap of two patterns, a format suffix that overlaps another
//     pattern, two routes on one pattern that allow one method, a PUT,
//     PATCH or DELETE whose who differs from its pattern's POST, a who that
//     names an undeclared role, card readers on a route that is neither for
//     user nor for a card role, a role declared twice, and a service
//     setting that names no declared setting;
//   - uses a form that only a third-party product may use (A4), because an
//     app built on Circuit is never one;
//   - holds a circuit key that breaks Circuit's own schema, circuit.schema.json.
//
// The rules that compare backbar.yaml with backbar-decisions.yaml or with a
// server are Machine's, and this package does not check them.
package backbar

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/backbar-dev/circuit/internal/jsonschema"
	"github.com/backbar-dev/circuit/manifest"
	"gopkg.in/yaml.v3"
)

// FileName is the file's name at the root of an app's repository.
const FileName = "backbar.yaml"

// The schema this package validates against: Machine's
// spec/backbar-yaml/v1/backbar.schema.json at SchemaCommit. To move to a
// later commit, copy the file and the examples from that commit, and change
// SchemaCommit and SchemaSHA256 together; the test refuses a copy whose
// digest differs.
const (
	SchemaSource = "github.com/backbar-dev/machine/spec/backbar-yaml/v1/backbar.schema.json"
	SchemaCommit = "173dc67a2b53eb03e753635e4994d4740d5529a4"
	SchemaSHA256 = "a2a79cd99703912ae78fea53c0aa9e4c67ac974f40f7ea8a8a936de12603b88a"
)

// MaxFileBytes caps the file. A declaration is a few kilobytes.
const MaxFileBytes = 256 << 10

//go:embed schema/v1/backbar.schema.json
var schemaJSON []byte

//go:embed circuit.schema.json
var circuitSchemaJSON []byte

// CircuitSchema returns Circuit's published schema for the circuit key.
func CircuitSchema() []byte { return bytes.Clone(circuitSchemaJSON) }

var schemas = func() (s struct {
	file, circuit *jsonschema.Schema
	err           error
}) {
	sum := sha256.Sum256(schemaJSON)
	if got := hex.EncodeToString(sum[:]); got != SchemaSHA256 {
		s.err = fmt.Errorf("backbar: the vendored schema's sha256 is %s, not %s; copy it again from Machine at %s", got, SchemaSHA256, SchemaCommit)
		return s
	}
	if s.file, s.err = jsonschema.New(schemaJSON); s.err != nil {
		return s
	}
	s.circuit, s.err = jsonschema.New(circuitSchemaJSON)
	return s
}()

// requireServiceHealth is true when the vendored schema lets a service
// declare health (A5). The copy pinned at SchemaCommit carries revision 11,
// so it is true, and a service whose image is not postgres must declare
// one. The check reads the schema so that the rule and the copy cannot
// disagree.
var requireServiceHealth = func() bool {
	var doc struct {
		Defs struct {
			Service struct {
				Properties map[string]json.RawMessage `json:"properties"`
			} `json:"service"`
		} `json:"$defs"`
	}
	_ = json.Unmarshal(schemaJSON, &doc)
	_, ok := doc.Defs.Service.Properties["health"]
	return ok
}()

// Who values that are not role names (A2.3).
const (
	WhoUser     = "user"
	WhoPublic   = "public"
	WhoWebhook  = "webhook"
	WhoPlatform = "platform"
)

// Readers (A3).
const (
	ReaderPerson  = "person"
	ReaderNetwork = "network"
	ReaderCard    = "card"
)

// File is a valid backbar.yaml.
type File struct {
	Backbar   int        `json:"backbar"`
	Name      string     `json:"name"`
	Title     string     `json:"title"`
	Site      Site       `json:"site"`
	Run       *Run       `json:"run,omitempty"`
	Data      Data       `json:"data"`
	Storage   []Storage  `json:"storage,omitempty"`
	Roles     []Role     `json:"roles,omitempty"`
	Routes    []Route    `json:"routes"`
	Browser   Browser    `json:"browser"`
	Outbound  []Outbound `json:"outbound,omitempty"`
	Email     *Email     `json:"email,omitempty"`
	Directory []Group    `json:"directory,omitempty"`
	Settings  []Setting  `json:"settings,omitempty"`
	Services  []Service  `json:"services,omitempty"`
	Resources Resources  `json:"resources"`
	Deploy    Deploy     `json:"deploy"`
	// Circuit is the circuit key, whose contents circuit.schema.json
	// defines.
	Circuit Circuit `json:"-"`

	doc map[string]any
}

// Site is where the app is served.
type Site struct {
	Subdomain string  `json:"subdomain"`
	Port      int     `json:"port"`
	Health    *Health `json:"health,omitempty"`
}

// Health is the container's health check.
type Health struct {
	Path    string   `json:"path,omitempty"`
	Command []string `json:"command,omitempty"`
}

// Run says how to start an image built elsewhere.
type Run struct {
	Entrypoint  []string          `json:"entrypoint,omitempty"`
	Command     []string          `json:"command,omitempty"`
	Environment map[string]string `json:"environment,omitempty"`
}

// Data is the most sensitive information the app holds.
type Data struct {
	Class     string `json:"class"`
	Retention string `json:"retention,omitempty"`
}

// Storage is one folder the app writes.
type Storage struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	Backup string `json:"backup,omitempty"`
	Size   string `json:"size,omitempty"`
}

// Role is one role beyond user.
type Role struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Card  bool   `json:"card,omitempty"`
}

// Route is one route (A3).
type Route struct {
	Path    string   `json:"path"`
	Methods []string `json:"methods"`
	Who     string   `json:"who"`
	// Readers is never empty after Parse: a route that leaves it out admits
	// people only, [person].
	Readers   []string `json:"readers,omitempty"`
	CardPage  string   `json:"card_page,omitempty"`
	MaxBody   string   `json:"max_body,omitempty"`
	Download  bool     `json:"download,omitempty"`
	WebSocket bool     `json:"websocket,omitempty"`
}

// Admits reports whether the route lists the reader.
func (r Route) Admits(reader string) bool {
	for _, x := range r.Readers {
		if x == reader {
			return true
		}
	}
	return false
}

// Browser is what pages load from and whether they may be framed.
type Browser struct {
	Hosts         []BrowserHost `json:"hosts,omitempty"`
	InlineScripts bool          `json:"inline_scripts,omitempty"`
	InlineStyles  bool          `json:"inline_styles,omitempty"`
	Framable      bool          `json:"framable,omitempty"`
}

// BrowserHost is one outside host a page uses.
type BrowserHost struct {
	Host string   `json:"host"`
	Use  []string `json:"use"`
}

// Outbound is one outside host the server side calls.
type Outbound struct {
	Host    string `json:"host"`
	Purpose string `json:"purpose,omitempty"`
}

// Email says the app sends mail.
type Email struct {
	Purpose string `json:"purpose"`
}

// Group is one directory group.
type Group struct {
	Group string `json:"group"`
}

// Setting is one setting the app reads.
type Setting struct {
	Name     string `json:"name"`
	Secret   bool   `json:"secret"`
	Required bool   `json:"required"`
	Purpose  string `json:"purpose,omitempty"`
	// Default is the value when the administrator sets none, allowed
	// only with secret: false (revision 11, A2.1).
	Default *string `json:"default,omitempty"`
}

// Service is one extra container (A5).
type Service struct {
	Name        string            `json:"name"`
	Image       string            `json:"image"`
	Command     []string          `json:"command,omitempty"`
	Storage     []Storage         `json:"storage,omitempty"`
	Environment map[string]string `json:"environment,omitempty"`
	Memory      string            `json:"memory,omitempty"`
	// Health is the service's own check, required except for an image
	// whose repository is postgres (revision 11, A5).
	Health *ServiceHealth `json:"health,omitempty"`
}

// ServiceHealth is a service's health check, in the form of
// site.health.command.
type ServiceHealth struct {
	Command []string `json:"command"`
}

// Resources is the memory ceiling.
type Resources struct {
	Memory string `json:"memory,omitempty"`
}

// Deploy holds the author's migration promise.
type Deploy struct {
	Migration string `json:"migration,omitempty"`
}

// Circuit is the circuit key: the records and libraries of package
// manifest, under the names app.yaml gave them.
type Circuit struct {
	Records   []manifest.Record  `yaml:"records"`
	Libraries []manifest.Library `yaml:"libraries"`
}

// Load reads and checks the file at path.
func Load(path string) (*File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	if err != nil {
		return nil, err
	}
	return Parse(b)
}

// LoadDir reads backbar.yaml at the root of an app's repository.
func LoadDir(dir string) (*File, error) { return Load(filepath.Join(dir, FileName)) }

// Error lists every problem found in a file, one per line.
type Error struct{ Problems []string }

func (e *Error) Error() string {
	return FileName + ": " + strings.Join(e.Problems, "\n"+FileName+": ")
}

// Parse checks a file's bytes and returns the file.
func Parse(b []byte) (*File, error) {
	if schemas.err != nil {
		return nil, schemas.err
	}
	if len(b) > MaxFileBytes {
		return nil, fmt.Errorf("%s: the file is larger than %d bytes", FileName, MaxFileBytes)
	}
	doc, err := decodeYAML(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", FileName, err)
	}
	top, ok := doc.(map[string]any)
	if !ok {
		return nil, &Error{[]string{"the file is not a mapping of keys"}}
	}
	if probs := schemas.file.Validate(top); len(probs) > 0 {
		return nil, &Error{probs}
	}
	if c, ok := top["circuit"]; ok {
		if probs := schemas.circuit.Validate(c); len(probs) > 0 {
			for i := range probs {
				probs[i] = "circuit" + strings.TrimPrefix(probs[i], "$")
			}
			return nil, &Error{probs}
		}
	}
	if probs := refuseThirdParty(top); len(probs) > 0 {
		return nil, &Error{probs}
	}
	raw, err := json.Marshal(top)
	if err != nil {
		return nil, err
	}
	f := &File{doc: top}
	if err := json.Unmarshal(raw, f); err != nil {
		return nil, fmt.Errorf("%s: %w", FileName, err)
	}
	if c, ok := top["circuit"]; ok {
		cy, err := yaml.Marshal(c)
		if err != nil {
			return nil, err
		}
		dec := yaml.NewDecoder(bytes.NewReader(cy))
		dec.KnownFields(true)
		if err := dec.Decode(&f.Circuit); err != nil {
			return nil, fmt.Errorf("%s: circuit: %w", FileName, err)
		}
	}
	for i := range f.Routes {
		if len(f.Routes[i].Readers) == 0 {
			f.Routes[i].Readers = []string{ReaderPerson}
		}
	}
	if probs := f.check(); len(probs) > 0 {
		return nil, &Error{probs}
	}
	return f, nil
}

// decodeYAML reads exactly one YAML document into the values encoding/json
// would give, refusing anything a declaration has no use for.
func decodeYAML(b []byte) (any, error) {
	dec := yaml.NewDecoder(bytes.NewReader(b))
	var root yaml.Node
	if err := dec.Decode(&root); err != nil {
		return nil, err
	}
	var extra yaml.Node
	switch err := dec.Decode(&extra); {
	case err == nil:
		return nil, errors.New("the file holds more than one YAML document")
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
		return nil, fmt.Errorf("%s: anchors are not allowed", where())
	}
	if n.Style&yaml.TaggedStyle != 0 {
		return nil, fmt.Errorf("%s: tags are not allowed", where())
	}
	switch n.Kind {
	case yaml.AliasNode:
		return nil, fmt.Errorf("%s: aliases are not allowed", where())
	case yaml.MappingNode:
		out := make(map[string]any, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			if k.Kind != yaml.ScalarNode || k.Tag != "!!str" {
				return nil, fmt.Errorf("line %d: every key must be text", k.Line)
			}
			if _, dup := out[k.Value]; dup {
				return nil, fmt.Errorf("line %d: the key %q appears twice", k.Line, k.Value)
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
			// A YAML 1.1 reader, such as Machine's, reads these plain
			// words and sexagesimal numbers as a boolean or a number,
			// where yaml.v3 reads text. Quoted, they are text to both.
			if n.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle|yaml.LiteralStyle|yaml.FoldedStyle) == 0 && yaml11Plain.MatchString(n.Value) {
				return nil, fmt.Errorf("%s: %q reads as a boolean or a number to some YAML readers; quote it if it is text", where(), n.Value)
			}
			return n.Value, nil
		case "!!null":
			return nil, nil
		case "!!int":
			// yaml.v3 reads YAML 1.1 forms such as 08080 and 0o17620 as
			// numbers, where a YAML 1.2 reader such as Machine's reads
			// text or another number. Only plain decimal is accepted.
			if !plainInt.MatchString(n.Value) {
				return nil, fmt.Errorf("%s: write the number %q in plain decimal, or quote it as text", where(), n.Value)
			}
			var v int64
			if err := n.Decode(&v); err != nil {
				return nil, fmt.Errorf("%s: %w", where(), err)
			}
			return v, nil
		case "!!float":
			// No key takes a fraction. yaml.v3 also reads 08080 as the
			// float 8080, where Machine's reader reads text, so a float is
			// refused rather than read either way.
			return nil, fmt.Errorf("%s: %q is not a whole number in plain decimal; quote it if it is text", where(), n.Value)
		case "!!bool":
			var v any
			if err := n.Decode(&v); err != nil {
				return nil, fmt.Errorf("%s: %w", where(), err)
			}
			if i, ok := v.(int); ok {
				return int64(i), nil
			}
			return v, nil
		}
		return nil, fmt.Errorf("%s: the tag %s is not allowed", where(), n.Tag)
	}
	return nil, fmt.Errorf("%s: unexpected YAML", where())
}

// refuseThirdParty refuses the coarse forms of A4. The schema accepts them
// because the decisions file may grant third-party treatment, but an app
// built on Circuit declares each route and is never a third-party product.
func refuseThirdParty(top map[string]any) []string {
	const why = "is a form for a third-party product (A4), and an app built on Circuit declares each route instead"
	var probs []string
	if v, ok := top["browser"].(string); ok {
		probs = append(probs, fmt.Sprintf("browser: %s %s", v, why))
	}
	if v, ok := top["outbound"].(string); ok {
		probs = append(probs, fmt.Sprintf("outbound: %s %s", v, why))
	}
	for _, k := range []string{"login", "websocket", "max_body"} {
		if _, ok := top[k]; ok {
			probs = append(probs, fmt.Sprintf("%s at the top level %s", k, why))
		}
	}
	routes, _ := top["routes"].([]any)
	for i, r := range routes {
		m, _ := r.(map[string]any)
		if ms, ok := m["methods"].([]any); ok && len(ms) == 1 && ms[0] == "any" {
			probs = append(probs, fmt.Sprintf("routes[%d]: methods [any] %s", i, why))
		}
	}
	return probs
}

var plainInt = regexp.MustCompile(`^-?(0|[1-9][0-9]*)$`)

var yaml11Plain = regexp.MustCompile(`^(?:yes|Yes|YES|no|No|NO|on|On|ON|off|Off|OFF|[-+]?[0-9][0-9_]*(?::[0-5]?[0-9])+(?:\.[0-9_]*)?)$`)

// memoryProblem checks a memory ceiling (A2.6): binary units, and at
// least 16m. The schema checks the form.
func memoryProblem(v string) string {
	if v == "" || len(v) < 2 {
		return ""
	}
	n, err := strconv.ParseInt(v[:len(v)-1], 10, 64)
	if err != nil {
		return ""
	}
	switch v[len(v)-1] {
	case 'k':
		n <<= 10
	case 'm':
		n <<= 20
	case 'g':
		n <<= 30
	}
	if n < 16<<20 {
		return fmt.Sprintf("%s is below 16m, the smallest ceiling", v)
	}
	return ""
}

var postgresDBRe = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

// otherDatabase names the database an image runs when it is one whose
// files cannot be copied consistently while it runs, as Machine's own
// markers name them, or "".
func otherDatabase(image string) string {
	repo := imageRepo(image)
	if i := strings.LastIndex(repo, "/"); i >= 0 {
		repo = repo[i+1:]
	}
	for _, db := range []string{"mysql", "mariadb", "mongo", "redis", "valkey"} {
		if strings.Contains(repo, db) {
			return db
		}
	}
	return ""
}

// imageRepo is an image reference without its tag or digest.
func imageRepo(image string) string {
	repo := image
	if i := strings.IndexAny(repo, "@"); i >= 0 {
		repo = repo[:i]
	}
	if i := strings.LastIndex(repo, ":"); i > strings.LastIndex(repo, "/") {
		repo = repo[:i]
	}
	return repo
}

// postgresImage reports whether an image's repository is postgres, such
// as postgres:16-alpine or docker.io/library/postgres@sha256:..., for which
// Machine writes the health check (A5).
func postgresImage(image string) bool {
	repo := imageRepo(image)
	for _, p := range []string{"docker.io/library/", "library/", "docker.io/"} {
		repo = strings.TrimPrefix(repo, p)
	}
	return repo == "postgres"
}

var settingRef = regexp.MustCompile(`\$\{([^}]*)\}`)

func (f *File) check() []string {
	var probs []string
	bad := func(format string, a ...any) { probs = append(probs, fmt.Sprintf(format, a...)) }

	roles := map[string]Role{}
	for i, r := range f.Roles {
		if _, dup := roles[r.Name]; dup {
			bad("roles[%d]: the role %s is declared twice", i, r.Name)
		}
		roles[r.Name] = r
	}
	for i, r := range f.Routes {
		switch r.Who {
		case WhoUser, WhoPublic, WhoWebhook, WhoPlatform:
		default:
			if _, ok := roles[r.Who]; !ok {
				bad("routes[%d] (%s): who names the role %s, which roles does not declare", i, r.Path, r.Who)
			}
		}
		if r.Admits(ReaderCard) && r.Who != WhoUser && !roles[r.Who].Card {
			bad("routes[%d] (%s): a route that admits card readers must be for user or for a role with card: true, not %s", i, r.Path, r.Who)
		}
		if (r.Who == WhoPublic || r.Who == WhoWebhook || r.Who == WhoPlatform) && (r.Admits(ReaderNetwork) || r.Admits(ReaderCard)) {
			bad("routes[%d] (%s): a %s route names no readers", i, r.Path, r.Who)
		}
	}
	probs = append(probs, checkPatterns(f.Routes)...)

	settings := map[string]bool{}
	for _, s := range f.Settings {
		if settings[s.Name] {
			bad("settings: %s is declared twice", s.Name)
		}
		settings[s.Name] = true
		if s.Default != nil && s.Secret {
			bad("settings: %s has a default, which only a setting with secret: false may have", s.Name)
		}
	}
	refs := func(where string, env map[string]string) {
		keys := make([]string, 0, len(env))
		for k := range env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			for _, m := range settingRef.FindAllStringSubmatch(env[k], -1) {
				if !settings[m[1]] {
					bad("%s: environment %s names ${%s}, which settings does not declare", where, k, m[1])
				}
			}
		}
	}
	if f.Run != nil {
		refs("run", f.Run.Environment)
	}
	if strings.Contains(f.Name, "--") {
		bad("name: %s holds --, which Machine keeps to join a copy's name to a service's", f.Name)
	}
	if p := memoryProblem(f.Resources.Memory); p != "" {
		bad("resources.memory: %s", p)
	}
	for _, s := range f.Services {
		where := "services " + s.Name
		refs(where, s.Environment)
		if p := memoryProblem(s.Memory); p != "" {
			bad("%s: memory %s", where, p)
		}
		if requireServiceHealth && s.Health == nil && !postgresImage(s.Image) {
			bad("%s: health is required for every service whose image is not postgres (A5)", where)
		}
		if postgresImage(s.Image) {
			db, ok := s.Environment["POSTGRES_DB"]
			switch {
			case !ok:
				bad("%s: a PostgreSQL service sets POSTGRES_DB, because a restore into the default database fails while the server holds it (A5)", where)
			case !postgresDBRe.MatchString(db) || db == "postgres" || db == "template0" || db == "template1":
				bad("%s: POSTGRES_DB %q must be a plain name, and not postgres, template0 or template1 (A5)", where, db)
			}
		}
		if other := otherDatabase(s.Image); other != "" {
			for _, st := range s.Storage {
				if st.Kind == "data" {
					bad("%s: %s is a data folder of %s, and version 1 backs up a database consistently only as SQLite or PostgreSQL; use a cache folder (A2.2)", where, st.Path, other)
				}
			}
		}
	}
	if requireServiceHealth { // revision 11's schema names each service's image
		for _, st := range f.Storage {
			if st.Backup == "postgres" {
				bad("storage %s: backup: postgres is for a PostgreSQL service's data folder, not the app's own (A2.2)", st.Path)
			}
		}
		for _, sv := range f.Services {
			for _, st := range sv.Storage {
				if st.Backup == "postgres" && !postgresImage(sv.Image) {
					bad("services %s: %s has backup: postgres, but the service's image is not postgres (A2.2)", sv.Name, st.Path)
				}
			}
		}
	}
	dumps := 0
	for _, st := range f.Storage {
		if st.Backup == "postgres" {
			dumps++
		}
	}
	for _, s := range f.Services {
		for _, st := range s.Storage {
			if st.Backup == "postgres" {
				dumps++
			}
		}
	}
	if dumps > 1 {
		bad("storage: %d folders have backup: postgres, and a copy may have one, because the backup takes one dump for each copy (A2.2)", dumps)
	}
	return probs
}

// allMethods is A2.3's list, which [any] stands for.
var allMethods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}

// MaxRoutes is the most routes a file may declare. The overlap rules
// compare every pair of patterns, and 512 is far beyond any app's need.
const MaxRoutes = 512

// checkPatterns applies A3's overlap rules, which compare routes with each
// other (revision 11, "Overlap"):
//   - two patterns meet, and one contains the other, only as written,
//     with no case folding and no format suffix (addendum 1);
//   - two patterns that one path could match are allowed only when one
//     contains the other;
//   - a public or webhook pattern is refused when a role pattern matches
//     any of its paths only through a format suffix, and the open pattern
//     is tried first (revision 11, F4);
//   - no method is allowed by two routes on one pattern, where [any]
//     includes every method (GET includes HEAD, which is not declared);
//   - every route that allows a method other than POST, on a POST route's
//     pattern or on a pattern whose role form covers it, admits every
//     request the POST admits (revision 12, the method rule). A webhook
//     POST is left to Machine, because the grant says whether a header
//     checks it.
func checkPatterns(routes []Route) []string {
	var probs []string
	bad := func(format string, a ...any) { probs = append(probs, fmt.Sprintf(format, a...)) }
	if len(routes) > MaxRoutes {
		bad("routes: %d routes is more than the %d a file may declare", len(routes), MaxRoutes)
		return probs
	}

	type group struct {
		role, open bool              // some route is for a role; some is public or webhook
		methods    map[string]*Route // method -> its route
	}
	groups := map[string]*group{}
	var order []string
	for i := range routes {
		r := &routes[i]
		g, ok := groups[r.Path]
		if !ok {
			g = &group{methods: map[string]*Route{}}
			groups[r.Path] = g
			order = append(order, r.Path)
		}
		if r.Who == WhoPublic || r.Who == WhoWebhook {
			g.open = true
		} else {
			g.role = true
		}
		methods := r.Methods
		if len(methods) == 1 && methods[0] == "any" {
			methods = allMethods
		}
		for _, m := range methods {
			if prev, dup := g.methods[m]; dup {
				bad("%s: two routes allow %s (who %s and who %s), and no method may be allowed twice on one pattern", r.Path, m, prev.Who, r.Who)
				continue
			}
			g.methods[m] = r
		}
	}
	type parsed struct {
		pattern
		role, open bool
	}
	ps := make([]parsed, 0, len(order))
	for _, p := range order {
		g := groups[p]
		pp, err := parsePattern(p, g.role)
		if err != nil {
			bad("%v", err)
			continue
		}
		ps = append(ps, parsed{pp, g.role, g.open})
	}
	// The method rule (revision 12, A3): a POST body can name another
	// method, so every route that allows a method other than POST, on a
	// POST route's own pattern or on a pattern whose role form covers that
	// pattern's paths, format suffixes included, admits every request the
	// POST route admits. A webhook POST is left to Machine, because only
	// the grant says whether a header checks it, which exempts it.
	for _, narrow := range ps {
		post, ok := groups[narrow.text].methods["POST"]
		if !ok || post.Who == WhoWebhook {
			continue
		}
		for _, wide := range ps {
			if wide.text != narrow.text && !coveredByForms(narrow.pattern, wide.pattern) {
				continue
			}
			gw := groups[wide.text]
			for _, m := range sortedMethods(gw.methods) {
				r := gw.methods[m]
				if m == "POST" || r == post || admitsAll(r, post) {
					continue
				}
				at := wide.text
				if wide.text != narrow.text {
					at = fmt.Sprintf("%s, which covers %s", wide.text, narrow.text)
				}
				bad("%s %s is for %s with readers %s, and does not admit everything POST %s admits (%s with readers %s); because a POST body can name another method, every other method on the POST's pattern and on a pattern covering it must admit what the POST admits", m, at, r.Who, strings.Join(r.Readers, ", "), narrow.text, post.Who, strings.Join(post.Readers, ", "))
			}
		}
	}
	for i := range ps {
		for j := i + 1; j < len(ps); j++ {
			a, b := ps[i], ps[j]
			if meets(a.pattern, b.pattern) && !within(a.pattern, b.pattern) && !within(b.pattern, a.pattern) {
				bad("%s and %s: one path could match both, and neither pattern contains the other", a.text, b.text)
			}
		}
	}
	for _, o := range ps {
		if !o.open {
			continue
		}
		for _, r := range ps {
			if r.role && coveredBySuffix(o.pattern, r.pattern) && triedBefore(o.pattern, r.pattern) {
				bad("%s and %s: the role pattern %s also covers a format suffix, such as .json, and so reaches a path of the open pattern %s; an open pattern may not lie in a role pattern's suffix cover", o.text, r.text, r.text, o.text)
			}
		}
	}
	return probs
}

// admitsAll reports whether route r admits every request route p admits
// (revision 12, A3): r is public; or r has p's who and at least p's
// readers; or r is for user, p is for a role, and r has at least p's
// readers. A webhook's check is the grant's, which Machine compares.
func admitsAll(r, p *Route) bool {
	switch {
	case r.Who == WhoPublic:
		return true
	case r.Who == p.Who:
		return superset(r.Readers, p.Readers)
	case r.Who == WhoUser && p.Who != WhoPublic && p.Who != WhoWebhook && p.Who != WhoUser && p.Who != WhoPlatform:
		return superset(r.Readers, p.Readers)
	}
	return false
}

// superset reports whether a holds every member of b.
func superset(a, b []string) bool {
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

// sortedMethods lists a group's methods in a fixed order, so that the
// problems come out the same on every run.
func sortedMethods(m map[string]*Route) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Document returns a copy of the file's contents as JSON values, with every
// key the author wrote and nothing filled in.
func (f *File) Document() map[string]any {
	b, _ := json.Marshal(f.doc)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out
}

// RoleNames returns user followed by every declared role's name.
func (f *File) RoleNames() []string {
	out := []string{WhoUser}
	for _, r := range f.Roles {
		out = append(out, r.Name)
	}
	return out
}

// Role returns the declared role, or false. user is not a declared role.
func (f *File) Role(name string) (Role, bool) {
	for _, r := range f.Roles {
		if r.Name == name {
			return r, true
		}
	}
	return Role{}, false
}
