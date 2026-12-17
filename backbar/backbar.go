// Package backbar is Circuit's runtime loader for an app's backbar.yaml,
// version 1: the file that says what an app is and what it asks for.
//
// Validation is not this package's: Parse hands the file to package
// backbar/declaration, Backbar's one offline validator, which carries
// Machine's schemas and rules and is proved against Machine's examples.
// Parse then makes the refusals that are Circuit's own, because Circuit
// cannot run what they refuse:
//   - a form of A4, because Circuit runs only apps built for Backbar, never
//     a third-party product, which is valid and runs under Machine alone;
//   - a circuit key that breaks Circuit's own schema, circuit.schema.json.
//
// The rules that compare backbar.yaml with backbar-decisions.yaml are
// declaration.Check's; the ones that need the server are Machine's.
package backbar

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/backbar-dev/circuit/backbar/declaration"
	"github.com/backbar-dev/circuit/internal/jsonschema"
	"github.com/backbar-dev/circuit/manifest"
	"gopkg.in/yaml.v3"
)

// FileName is the file's name at the root of an app's repository.
const FileName = "backbar.yaml"

// MaxFileBytes caps the file. A declaration is a few kilobytes.
const MaxFileBytes = declaration.MaxFileBytes

//go:embed circuit.schema.json
var circuitSchemaJSON []byte

// CircuitSchema returns Circuit's published schema for the circuit key.

// ProxyAddressSetting is the platform setting that holds the proxy's fixed
// address on the copy's proxy network. It is the one platform setting a
// value in run.environment or a service's environment may name, so that a
// product which reads a trusted header can be told the proxy's address.
const ProxyAddressSetting = "BACKBAR_PROXY_ADDRESS"

func CircuitSchema() []byte { return bytes.Clone(circuitSchemaJSON) }

var circuitSchema, circuitSchemaErr = jsonschema.New(circuitSchemaJSON)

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
	lines := make([]string, len(e.Problems))
	for i, p := range e.Problems {
		if strings.HasPrefix(p, FileName) {
			lines[i] = p
		} else {
			lines[i] = FileName + ": " + p
		}
	}
	return strings.Join(lines, "\n")
}

// Parse checks a file's bytes and returns the file. The checks are
// declaration.CheckFile's, then Circuit's own refusals (see the package
// documentation).
func Parse(b []byte) (*File, error) {
	if circuitSchemaErr != nil {
		return nil, circuitSchemaErr
	}
	r := declaration.CheckFile(b)
	if len(r.Problems) > 0 {
		probs := make([]string, len(r.Problems))
		for i, p := range r.Problems {
			probs[i] = p.Message
		}
		return nil, &Error{probs}
	}
	top := r.Declaration
	if c, ok := top["circuit"]; ok {
		if probs := circuitSchema.Validate(c); len(probs) > 0 {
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
	return f, nil
}

// refuseThirdParty is Circuit's refusal of a third-party product (A4). The
// product is valid, and declaration.Check accepts it with its grant, but
// Circuit runs only apps built for Backbar, which declare each route.
func refuseThirdParty(top map[string]any) []string {
	forms := declaration.ThirdPartyForms(top)
	if len(forms) == 0 {
		return nil
	}
	return []string{fmt.Sprintf("uses %s, the form of a third-party product (A4), which is valid and runs under Machine, and Circuit runs only an app built for Backbar, which declares each route instead", strings.Join(forms, ", "))}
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
