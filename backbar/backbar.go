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
	"slices"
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
//
// The examples in testdata/examples come from Machine #41's head,
// 8c5c47eb17b983cfce4839decbc984b5e46e6949, whose schema is byte for byte
// the schema at SchemaCommit. Copy them again from main once #41 merges.
const (
	SchemaSource = "github.com/backbar-dev/machine/spec/backbar-yaml/v1/backbar.schema.json"
	SchemaCommit = "45c2f377f4c6cbc802735084280663b5925e1e8d"
	SchemaSHA256 = "1892143b1b68732cc3e35f64fa6ce8fa23ab6a939a2fcfc7615cc37301eaf118"
)

// MaxFileBytes caps the file. A declaration is a few kilobytes.
const MaxFileBytes = 256 << 10

//go:embed schema/v1/backbar.schema.json
var schemaJSON []byte

//go:embed circuit.schema.json
var circuitSchemaJSON []byte

// CircuitSchema returns Circuit's published schema for the circuit key.

// ProxyAddressSetting is the platform setting that holds the proxy's fixed
// address on the copy's proxy network. It is the one platform setting a
// value in run.environment or a service's environment may name, so that a
// product which reads a trusted header can be told the proxy's address.
const ProxyAddressSetting = "BACKBAR_PROXY_ADDRESS"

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
	// Relax and Capabilities are the protections the web service goes
	// without, as for a service (A2.3, A5).
	Relax        []string `json:"relax,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	// Circuit is the circuit key, whose contents circuit.schema.json
	// defines.
	Circuit Circuit `json:"-"`

	doc map[string]any
}

// Site is where the app is served.
type Site struct {
	// Port is optional, and 8080 when absent (A2.1); PortOrDefault gives
	// the port the app listens on. A copy's subdomain is the tool's, in the
	// decisions file, and never written here (revision 17).
	Port int `json:"port,omitempty"`
	// Health is optional. When it is absent, Docker runs no check, and the
	// deploy waits until a request for / from the proxy answers below 500
	// (A2.1, round 19).
	Health *Health `json:"health,omitempty"`
}

// DefaultPort is site.port when the file leaves it out (A2.1).
const DefaultPort = 8080

// PortOrDefault is the port the app listens on: site.port, or 8080.
func (s Site) PortOrDefault() int {
	if s.Port == 0 {
		return DefaultPort
	}
	return s.Port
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
	Path string `json:"path"`
	Kind string `json:"kind"`
	// Backup is optional on a data folder, and files when absent (A2.2);
	// BackupMethod gives the method that applies.
	Backup string `json:"backup,omitempty"`
	Size   string `json:"size,omitempty"`
}

// BackupMethod is the method that backs a data folder up: its backup, or
// files, the default, which copies SQLite databases through SQLite's online
// backup and every other file as it stands (A2.2). A cache or temp folder
// has none.
func (st Storage) BackupMethod() string {
	switch {
	case st.Kind != "data":
		return ""
	case st.Backup == "":
		return "files"
	}
	return st.Backup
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
	// check is a webhook route's check from the decisions file, when the
	// caller knows it: "app", or "header:" and the header's name. A
	// backbar.yaml alone does not say, so Parse leaves it empty, and the
	// rules then take check: app (see webhookCheck).
	check string
	// cardRole is true on a route FromRouter read from a registration with
	// access.CardRole.
	cardRole bool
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
	// Health is the service's own check, and optional: Machine writes
	// pg_isready for an image whose repository is postgres, and Docker runs
	// no check on any other service that leaves it out (A5).
	Health *ServiceHealth `json:"health,omitempty"`
	// Relax lists the protections the service goes without: root and
	// writable_root. Capabilities lists the Linux
	// capabilities it keeps, from seven, and needs root. Each needs a
	// grant in the decisions file, which Machine checks (A5).
	Relax        []string `json:"relax,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
}

// ownImage reports whether the service runs an image of its own, rather
// than the app's image.
func (s Service) ownImage() bool { return s.Image != "app" }

// keptCapabilities are the seven Linux capabilities a container may keep,
// each of which acts inside the container (A5).
var keptCapabilities = []string{"CHOWN", "DAC_OVERRIDE", "FOWNER", "FSETID", "KILL", "SETUID", "SETGID"}

// capabilityProblems checks one container's relax and capabilities (A5).
func capabilityProblems(where string, relax, caps []string) []string {
	var out []string
	for _, r := range relax {
		if r != "root" && r != "writable_root" {
			out = append(out, fmt.Sprintf("%s: relax %s is not root or writable_root (A2.3)", where, r))
		}
	}
	for _, c := range caps {
		if !slices.Contains(keptCapabilities, c) {
			out = append(out, fmt.Sprintf("%s: capability %s is not one of the seven a container may keep, %s (A5)", where, c, strings.Join(keptCapabilities, ", ")))
		}
	}
	if len(caps) > 0 && !slices.Contains(relax, "root") {
		out = append(out, fmt.Sprintf("%s: capabilities needs relax: [root], because a capability does nothing for a container that runs as its own user (A5)", where))
	}
	return out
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
			// yaml.v3 reads YAML 1.1 forms such as 08080 and 0o17620 as
			// numbers, where a YAML 1.1 reader such as Machine's PyYAML reads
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

// yaml11Key is every YAML 1.1 boolean spelling, in any case, which a key
// may not be unquoted: PyYAML reads some of them as booleans, and the rest
// are refused so that no spelling is left to chance.
var yaml11Key = regexp.MustCompile(`(?i)^(?:y|n|yes|no|on|off|true|false)$`)

// yaml11Timestamp is PyYAML's timestamp pattern. yaml.v3 reads a date with
// a time and a space-separated offset, such as 2001-12-14 21:59:43.10 -5,
// as text, where PyYAML reads a timestamp.
var yaml11Timestamp = regexp.MustCompile(`^(?:[0-9]{4}-[0-9]{2}-[0-9]{2}|[0-9]{4}-[0-9]{1,2}-[0-9]{1,2}(?:[Tt]|[ \t]+)[0-9]{1,2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]*)?(?:[ \t]*(?:Z|[-+][0-9]{1,2}(?::[0-9]{2})?))?)$`)

// noConstructor holds the plain scalars that PyYAML resolves to a tag it
// cannot construct: = is the value tag, and << is the merge key.
var noConstructor = map[string]bool{"=": true, "<<": true}

// plainStyle reports whether a scalar is written plain, neither quoted nor
// as a block.
func plainStyle(n *yaml.Node) bool {
	return n.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle|yaml.LiteralStyle|yaml.FoldedStyle) == 0
}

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

// postgresDBRe is a plain database name of at most 34 characters, so that
// the backup's own names, which add _drill or _pre_restore_ and a time,
// stay within PostgreSQL's 63 (A5).
var postgresDBRe = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,33}$`)

// copyNameRe and serviceNameRe are A2.6's forms for a copy's name and a
// service's name.
var (
	copyNameRe    = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	serviceNameRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
)

// copyNameProblem is what A2.6 refuses in a copy's name, or "". Machine
// keeps auth, caddy and ci-smoke, and the prefixes auth-, caddy-, deploy-
// and egress-, for its own containers, and joins a copy's name to a
// service's with --.
func copyNameProblem(name string) string {
	switch {
	case !copyNameRe.MatchString(name):
		return "is not a lower-case name of at most 63 letters, digits and hyphens, beginning with a letter"
	case strings.Contains(name, "--"):
		return "holds --, which Machine keeps to join a copy's name to a service's"
	case name == "auth" || name == "caddy" || name == "ci-smoke":
		return "is a name Machine keeps for its own containers"
	}
	for _, p := range []string{"auth-", "caddy-", "deploy-", "egress-"} {
		if strings.HasPrefix(name, p) {
			return "begins " + p + ", which Machine keeps for its own containers"
		}
	}
	return ""
}

// serviceNameProblem is what A2.6 refuses in a service's name, or "".
func serviceNameProblem(name string) string {
	switch {
	case !serviceNameRe.MatchString(name):
		return "is not a lower-case name of at most 32 letters, digits and hyphens, beginning with a letter"
	case strings.Contains(name, "--"):
		return "holds --, which Machine keeps to join a copy's name to a service's"
	case name == "app" || name == "files":
		return "is a name the platform keeps"
	}
	return ""
}

// databaseEngines and databaseEnginePrefixes are A2.2's known database
// engines, as the last path component of an image's repository.
var (
	databaseEngines = []string{
		"postgres", "postgresql", "postgis", "timescaledb", "pgvector", "mariadb", "mysql", "mysql-server",
		"community-server", "percona", "percona-server", "mongo", "mongodb", "mongodb-community-server",
		"mongodb-enterprise-server", "redis", "redis-stack", "redis-stack-server", "valkey", "keydb", "dragonfly",
		"couchdb", "cassandra", "neo4j", "influxdb", "clickhouse-server", "elasticsearch", "opensearch", "cockroach",
	}
	databaseEnginePrefixes = []string{"postgres-", "postgresql-", "mariadb-", "mysql-", "mongodb-", "redis-", "percona-"}
)

// databaseEngine reports whether an image is one of A2.2's known database
// engines, whose data folder may not use backup: files. It compares the
// last path component of the repository, after any registry and before
// the tag, so ghcr.io/immich-app/postgres:14 gives postgres.
func databaseEngine(image string) bool {
	name := imageRepo(image)
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	if slices.Contains(databaseEngines, name) {
		return true
	}
	for _, p := range databaseEnginePrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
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
		if !r.Admits(ReaderPerson) {
			bad("routes[%d] (%s): readers must include person, and network adds network readers to the people the route admits (A3)", i, r.Path)
		}
		if slices.Contains(r.Readers, ReaderCard) {
			bad("routes[%d] (%s): card is never written in readers; mark the role card: true and declare a card page, and Machine adds card to the routes of that role and of user (A3)", i, r.Path)
		}
		if (r.Who == WhoPublic || r.Who == WhoWebhook || r.Who == WhoPlatform) && r.Admits(ReaderNetwork) {
			bad("routes[%d] (%s): a %s route names no readers", i, r.Path, r.Who)
		}
		if r.CardPage != "" {
			methods := slices.Clone(r.Methods)
			if shapeOf(r.Path) != shapeAddress || len(methods) != 1 || methods[0] != "GET" || r.Who != WhoUser && !roles[r.Who].Card {
				bad("routes[%d] (%s): a card page is an address whose methods are exactly [GET], for user or for a role with card: true (A3)", i, r.Path)
			}
		}
	}
	cardPages := false
	for _, r := range f.Routes {
		cardPages = cardPages || r.CardPage != ""
	}
	for _, r := range f.Roles {
		if r.Card && !cardPages {
			bad("roles: %s has card: true, and a card can be made only for an app that declares a card page (A3)", r.Name)
		}
	}
	for _, o := range f.Outbound {
		if strings.Contains(o.Host, ":") {
			bad("outbound: %s names a port, and an outbound host has none; mail goes through email alone (A2.6)", o.Host)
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
	// A value may name a declared setting, or the proxy's address, which
	// Machine supplies to every copy (A5, A6).
	refs := func(where string, env map[string]string) {
		keys := make([]string, 0, len(env))
		for k := range env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			for _, m := range settingRef.FindAllStringSubmatch(env[k], -1) {
				if !settings[m[1]] && m[1] != ProxyAddressSetting {
					bad("%s: environment %s names ${%s}, which settings does not declare", where, k, m[1])
				}
			}
		}
	}
	if f.Run != nil {
		refs("run", f.Run.Environment)
	}
	if p := copyNameProblem(f.Name); p != "" {
		bad("name: %s %s (A2.6)", f.Name, p)
	}
	if p := memoryProblem(f.Resources.Memory); p != "" {
		bad("resources.memory: %s", p)
	}
	for _, s := range f.Services {
		where := "services " + s.Name
		if p := serviceNameProblem(s.Name); p != "" {
			bad("%s: the name %s (A2.6)", where, p)
		}
		refs(where, s.Environment)
		if p := memoryProblem(s.Memory); p != "" {
			bad("%s: memory %s", where, p)
		}
		usesPostgres := false
		for _, st := range s.Storage {
			usesPostgres = usesPostgres || st.Backup == "postgres"
		}
		if postgresImage(s.Image) || usesPostgres {
			db, ok := s.Environment["POSTGRES_DB"]
			switch {
			case !ok:
				bad("%s: a PostgreSQL service sets POSTGRES_DB, the database the backup dumps, because a restore into the default database fails while the server holds it (A2.2, A5)", where)
			case !postgresDBRe.MatchString(db) || db == "postgres" || db == "template0" || db == "template1":
				bad("%s: POSTGRES_DB %q must be a plain name of at most 34 characters, and not postgres, template0 or template1 (A5)", where, db)
			}
		}
		if !s.ownImage() && (len(s.Storage) > 0 || len(s.Relax) > 0 || len(s.Capabilities) > 0) {
			bad("%s: a service with image: app shares the app's storage and protections, so it declares no storage, relax or capabilities (A5)", where)
		}
		for _, p := range capabilityProblems(where, s.Relax, s.Capabilities) {
			bad("%s", p)
		}
		postgresFolders := 0
		engine := s.ownImage() && databaseEngine(s.Image)
		for _, st := range s.Storage {
			if st.Backup == "postgres" {
				postgresFolders++
			}
			switch m := st.BackupMethod(); {
			case engine && st.Kind == "cache":
				bad("%s: %s is a cache folder, and the image %s is a known database engine, which keeps its data in a data folder with backup: postgres, or none with its grant (A2.2)", where, st.Path, imageRepo(s.Image))
			case engine && (m == "files" || m == "sqlite"):
				how := "has backup: " + m
				if st.Backup == "" {
					how = "takes the default backup, files"
				}
				bad("%s: %s %s, and the image %s is a known database engine, whose files cannot be copied safely while it runs: use postgres where it applies, or none with its grant (A2.2)", where, st.Path, how, imageRepo(s.Image))
			}
		}
		if postgresFolders > 1 {
			bad("%s: %d folders have backup: postgres, and a service has at most one (A2.2)", where, postgresFolders)
		}
	}
	for _, p := range capabilityProblems("capabilities", f.Relax, f.Capabilities) {
		bad("%s", p)
	}
	for _, st := range f.Storage {
		if st.Backup == "postgres" {
			bad("storage %s: backup: postgres is for a PostgreSQL service's data folder, not the app's own (A2.2)", st.Path)
		}
	}
	return probs
}

// allMethods is A2.3's list, which [any] stands for.
var allMethods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}

// MaxRoutes is the most routes a file may declare. The rules compare every
// pair of patterns, and 512 is far beyond any app's need.
const MaxRoutes = 512

// checkWebhooks refuses a webhook on a folder, because a webhook is an
// address matched by its exact spelling (revision 17), and a webhook inside
// a folder for anyone but public, because a webhook sits only in a public
// folder or outside every folder (round 19).
func checkWebhooks(routes []Route) []string {
	var probs []string
	for _, w := range routes {
		if w.Who != WhoWebhook {
			continue
		}
		if shapeOf(w.Path) == shapeFolder {
			probs = append(probs, fmt.Sprintf("%s: a webhook is an address, never a folder, because it answers only to its exact spelling (A3)", w.Path))
			continue
		}
		seen := map[string]bool{}
		for _, f := range routes {
			if shapeOf(f.Path) != shapeFolder || f.Who == WhoPublic || !containsWritten(f.Path, w.Path) || seen[f.Path] {
				continue
			}
			seen[f.Path] = true
			probs = append(probs, fmt.Sprintf("%s (who webhook) lies inside %s (who %s), and a webhook sits only in a public folder or outside every folder: declare the webhook outside %s, such as under /hooks/ (A3)", w.Path, f.Path, f.Who, f.Path))
		}
	}
	return probs
}

// checkWebhookAddresses refuses any other route on a webhook's address
// (repair of 16 December 2026). A request to another route there, such as
// a POST sent with _method=GET, could otherwise reach the webhook without
// its secret. A webhook that a provider verifies with GET declares GET on
// the webhook route itself.
func checkWebhookAddresses(routes []Route) []string {
	var probs []string
	for i := range routes {
		w := &routes[i]
		if w.Who != WhoWebhook || shapeOf(w.Path) != shapeAddress {
			continue
		}
		for j := range routes {
			if o := &routes[j]; j != i && o.Path == w.Path {
				probs = append(probs, fmt.Sprintf("%s: the webhook's address also carries a route for who %s, and a webhook's address carries no other route: declare every method the webhook needs on the webhook route, and move the other route to an address of its own (A3)", w.Path, o.Who))
			}
		}
	}
	return probs
}

// checkPatterns applies A3's rules on patterns, which compare routes with
// each other (revision 16):
//   - each pattern is an address or a folder, of at most 16 segments;
//   - no method is allowed by two routes on one pattern, where [any]
//     includes every method (GET includes HEAD, which is not declared);
//   - once those pass, the four rules of class.go: a role changes only at
//     a folder or an address, and only where one of the two routes admits
//     everyone the other admits; names that differ only in a suffix share
//     one rule; a POST is no more open than the route around it; and an
//     opening contains no route. Two routes on one pattern must also be
//     comparable;
//   - and with the rules, a webhook's address carries no other route.
func checkPatterns(routes []Route) []string {
	var probs []string
	bad := func(format string, a ...any) { probs = append(probs, fmt.Sprintf(format, a...)) }
	if len(routes) > MaxRoutes {
		bad("routes: %d routes is more than the %d a file may declare", len(routes), MaxRoutes)
		return probs
	}

	type group struct {
		methods map[string]*Route // method -> its route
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
	for _, p := range order {
		if err := checkPatternSyntax(p); err != nil {
			bad("%v", err)
		}
	}
	probs = append(probs, checkWebhooks(routes)...)
	if len(probs) == 0 {
		probs = checkRules(routes, admitsEvery)
		probs = append(probs, checkWebhookAddresses(routes)...)
	}
	return probs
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
