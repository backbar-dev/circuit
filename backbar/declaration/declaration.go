// Package declaration is Backbar's one offline validator for the files that
// declare an app: backbar.yaml, version 1, and the server's
// backbar-decisions.yaml beside it. Machine publishes their definition and
// JSON Schemas in spec/backbar-yaml/v1/; this package carries both schemas,
// vendored byte for byte at one Machine commit and checked by sha256 (see
// spec/machine.lock and scripts/vendor-machine-spec.sh), and never edits
// them.
//
// It validates every kind of declaration Machine's specification allows:
//
//   - an app built for Backbar, from its backbar.yaml alone (Check with no
//     decisions file, or CheckFile);
//   - a third-party product, whose backbar.yaml uses A4's forms and whose
//     decisions file grants third_party (Check with both files);
//   - a copy, which is a backbar.yaml and its decisions file (Check), and a
//     decisions file on its own (CheckDecisions).
//
// The checks are Machine's scripts/server/backbarlib.py, ported rule for
// rule with Machine's wording: the strict reader, each schema, the checks
// within backbar.yaml, A3's route rules and the checks across the two
// files. The harness in this package requires the verdict on every one of
// Machine's shared examples to equal the verdict the example declares.
//
// Some of Machine's checks need the server: the copies already on it, the
// subdomains they use, and its data class. Check cannot answer those, so
// where a pair's content raises one, the report says the copy needs the
// server, and does not pass it (Report.Server).
//
// This package validates; it does not decide what a runtime can run.
// Circuit's own loader, package backbar, refuses a third-party product
// after this package accepts it, because Circuit runs only apps built for
// Backbar. The CLI and the apps call this package, and keep no copy of the
// schema or the rules.
package declaration

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/backbar-dev/circuit/internal/jsonschema"
)

// The files' names in a server repository (A7).
const (
	FileName      = "backbar.yaml"
	DecisionsName = "backbar-decisions.yaml"
)

//go:embed spec/v1/backbar.schema.json
var schemaJSON []byte

//go:embed spec/v1/backbar-decisions.schema.json
var decisionsSchemaJSON []byte

//go:embed spec/machine.lock
var lockText []byte

// Spec names the Machine commit the vendored schemas come from, and the
// sha256 of each, as spec/machine.lock records them.
type Spec struct {
	Source string
	Commit string
	// SHA256 maps each vendored file, by its path in this package, to its
	// sha256 in hex.
	SHA256 map[string]string
}

// VendoredSpec returns the record of the vendored specification.
func VendoredSpec() Spec { return lock }

type checkedSchemas struct {
	file, decisions         *jsonschema.Schema
	nameForm, forbiddenName *regexp.Regexp
	err                     error
}

var lock, schemas = func() (Spec, checkedSchemas) {
	var s checkedSchemas
	l, err := parseLock(lockText)
	if err != nil {
		s.err = err
		return l, s
	}
	for path, b := range map[string][]byte{"spec/v1/backbar.schema.json": schemaJSON, "spec/v1/backbar-decisions.schema.json": decisionsSchemaJSON} {
		sum := sha256.Sum256(b)
		if got := hex.EncodeToString(sum[:]); got != l.SHA256[path] {
			s.err = fmt.Errorf("declaration: the vendored %s has sha256 %s, and spec/machine.lock records %s; vendor it again with scripts/vendor-machine-spec.sh %s", path, got, l.SHA256[path], l.Commit)
			return l, s
		}
	}
	set, err := jsonschema.NewSet(schemaJSON, decisionsSchemaJSON)
	if err != nil {
		s.err = err
		return l, s
	}
	s.file, s.decisions = set[0], set[1]
	// A2.6 gives a server folder the same name rules as an app.
	s.nameForm, s.err = s.file.Pattern("#/$defs/appName")
	if s.err == nil {
		s.forbiddenName, s.err = s.file.Pattern("#/$defs/appName/not")
	}
	return l, s
}()

func parseLock(b []byte) (Spec, error) {
	l := Spec{SHA256: map[string]string{}}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		switch {
		case len(f) == 2 && f[0] == "source":
			l.Source = f[1]
		case len(f) == 2 && f[0] == "commit":
			l.Commit = f[1]
		case len(f) == 3 && f[0] == "sha256":
			l.SHA256[f[2]] = f[1]
		default:
			return l, fmt.Errorf("declaration: spec/machine.lock: the line %q is not source, commit or sha256", line)
		}
	}
	if l.Commit == "" || len(l.SHA256) == 0 {
		return l, fmt.Errorf("declaration: spec/machine.lock names no commit or no file")
	}
	return l, nil
}

// Stage is where a file was refused.
type Stage string

const (
	// StageRead: the file cannot be read as a declaration (A7's reader).
	StageRead Stage = "read"
	// StageSchema: the file breaks its JSON Schema.
	StageSchema Stage = "schema"
	// StageFile: backbar.yaml breaks a rule it shows on its own.
	StageFile Stage = "file"
	// StagePair: backbar.yaml and the decisions file disagree, or a form
	// needs a grant and there is no decisions file.
	StagePair Stage = "pair"
)

// Problem is one reason a file or a pair is refused.
type Problem struct {
	Stage   Stage
	Message string
}

func (p Problem) String() string { return p.Message }

// Verdict is Check's answer.
type Verdict string

const (
	// Accepted: every check this package can make passes, and none of
	// Machine's checks against the server applies to the content.
	Accepted Verdict = "accepted"
	// Refused: at least one problem.
	Refused Verdict = "refused"
	// NeedsServer: every check this package can make passes, and the
	// content raises a question only the server can answer.
	NeedsServer Verdict = "needs the server"
)

// Report is the outcome of a check.
type Report struct {
	// Problems lists every refusal, in Machine's order and wording.
	Problems []Problem
	// Server lists the questions only the server can answer, each as a
	// sentence. It is filled only when Problems is empty, as Machine checks
	// the server only for a copy whose files pass.
	Server []string
	// Declaration and Decisions are the documents as read, when they were
	// read and passed their schemas; nil otherwise.
	Declaration map[string]any
	Decisions   map[string]any
}

// Verdict is the report's verdict.
func (r Report) Verdict() Verdict {
	switch {
	case len(r.Problems) > 0:
		return Refused
	case len(r.Server) > 0:
		return NeedsServer
	}
	return Accepted
}

// Err is nil when nothing is refused, and otherwise an error that lists
// every problem, one to a line.
func (r Report) Err() error {
	if len(r.Problems) == 0 {
		return nil
	}
	msgs := make([]string, len(r.Problems))
	for i, p := range r.Problems {
		msgs[i] = p.Message
	}
	return &Error{msgs}
}

// Error lists every problem found, one to a line.
type Error struct{ Problems []string }

func (e *Error) Error() string { return strings.Join(e.Problems, "\n") }

// Options are the server's settings a check uses. The zero value is A8's
// defaults, which Machine applies on every server until it reads
// backbar-server.yaml (B16).
type Options struct {
	// DefaultMemory is the server's default memory ceiling; "" is A8's
	// 256m.
	DefaultMemory string
	// Copy is the copy's name, its folder under apps/ in the server
	// repository, when the caller knows it. CheckCopy then checks the name,
	// that a framing grant does not name the copy itself, and that a local
	// port grant names this copy. Otherwise the server must check the name.
	Copy string
}

// Check validates backbar.yaml, and with decisions not nil the copy that
// backbar.yaml and backbar-decisions.yaml make together, as Machine's
// check_files does. With no decisions file, it judges the declaration, never
// a copy: a form of A4 is refused, because only a third_party grant allows
// it. To judge a copy, which always has a decisions file, call CheckCopy.
func Check(declaration, decisions []byte, opts ...Options) Report {
	return check(declaration, decisions, decisions == nil, opts)
}

// CheckCopy validates a copy, as Machine's check_copy does with the files
// alone: a copy without a decisions file is refused, because that file
// says what the server allows the copy.
func CheckCopy(declaration, decisions []byte, opts ...Options) Report {
	r := Check(declaration, decisions, opts...)
	if decisions == nil {
		copy := "the copy"
		if len(opts) > 0 && opts[0].Copy != "" {
			copy = "apps/" + clean(opts[0].Copy)
		}
		r.Problems = append(r.Problems, Problem{StagePair, fmt.Sprintf("%s has %s and no %s, which says what this server allows the copy.", copy, FileName, DecisionsName)})
		r.Server = nil
	}
	return r
}

// CheckFile validates backbar.yaml on its own, as a declaration of any
// kind: the reader, the schema, the file's own checks and A3's route rules.
// Unlike Check with no decisions file, it does not refuse a form of A4,
// which is the decisions file's to grant, so a third-party product's
// backbar.yaml passes it, unless it asks browser.framable, which no grant
// can allow a product (A2.5).
func CheckFile(declaration []byte) Report {
	return check(declaration, nil, false, nil)
}

func check(declaration, decisions []byte, noDecisions bool, opts []Options) Report {
	var o Options
	if len(opts) > 0 {
		o = opts[0]
	}
	if o.DefaultMemory == "" {
		o.DefaultMemory = DefaultMemory
	}
	var r Report
	if schemas.err != nil {
		r.Problems = append(r.Problems, Problem{StageRead, schemas.err.Error()})
		return r
	}
	r.Declaration = readOne(&r, FileName, declaration, schemas.file)
	if decisions != nil {
		r.Decisions = readOne(&r, DecisionsName, decisions, schemas.decisions)
	}
	d, x := r.Declaration, r.Decisions
	add := func(stage Stage, msgs []string) {
		for _, m := range msgs {
			r.Problems = append(r.Problems, Problem{stage, m})
		}
	}
	if d != nil {
		add(StageFile, checkDeclaration(d))
	}
	switch {
	case d != nil && x != nil:
		add(StagePair, checkPair(d, x, o.DefaultMemory))
		add(StagePair, checkCopyOffline(x, o.Copy))
		// The grant requires check: app. The route rules now depend only
		// on the declaration, so evaluate them once and report file errors.
		add(StageFile, RouteRules(routesOf(d), nil))
	case d != nil && decisions == nil:
		add(StageFile, RouteRules(routesOf(d), nil))
		if noDecisions {
			var msgs []string
			for _, form := range ThirdPartyForms(d) {
				msgs = append(msgs, fmt.Sprintf("backbar.yaml uses the third-party form %s, which only the third_party grant allows, and there is no backbar-decisions.yaml (A4).", form))
			}
			add(StagePair, msgs)
		}
	}
	if len(r.Problems) == 0 && d != nil && x != nil {
		r.Server = serverQuestions(d, x, o.Copy)
	}
	return r
}

// CheckDecisions validates a backbar-decisions.yaml on its own: the reader
// and its schema.
func CheckDecisions(decisions []byte) Report {
	var r Report
	if schemas.err != nil {
		r.Problems = append(r.Problems, Problem{StageRead, schemas.err.Error()})
		return r
	}
	r.Decisions = readOne(&r, DecisionsName, decisions, schemas.decisions)
	return r
}

// maxSchemaProblems is how many schema problems a report lists for one
// file, as Machine's check_files.
const maxSchemaProblems = 20

func readOne(r *Report, name string, b []byte, schema *jsonschema.Schema) map[string]any {
	doc, err := Read(b)
	if err != nil {
		r.Problems = append(r.Problems, Problem{StageRead, fmt.Sprintf("%s is refused: %v.", name, err)})
		return nil
	}
	probs := schema.Validate(doc)
	if name == FileName {
		probs = deployAdvice(mapOf(doc["deploy"]), probs)
	}
	if len(probs) > maxSchemaProblems {
		probs = probs[:maxSchemaProblems]
	}
	for _, p := range probs {
		r.Problems = append(r.Problems, Problem{StageSchema, name + ": " + p})
	}
	if len(probs) > 0 {
		return nil
	}
	return doc
}

// Explain only the schema's refusal of the app's top-level key. Machine
// reports migration first and keeps the block advice if other fields remain.
func deployAdvice(deploy map[string]any, problems []string) []string {
	i := slices.Index(problems, `$: unknown key "deploy"`)
	if i < 0 {
		return problems
	}
	problems[i] = "Remove the deploy block from backbar.yaml. The server owner chooses deploy.strategy in backbar-decisions.yaml."
	if _, present := deploy["migration"]; !present {
		return problems
	}
	if len(deploy) == 1 {
		problems = slices.Delete(problems, i, i+1)
	}
	return append([]string{"Remove deploy.migration from backbar.yaml and delete deploy if it is empty."}, problems...)
}

// checkCopyOffline makes the checks of Machine's check_server that need
// no server: the subdomain auth belongs to the sign-in service whatever
// the server holds, and, when the caller names the copy, the copy's name
// and the names in its framing and loopback grants.
func checkCopyOffline(x map[string]any, copy string) []string {
	var out []string
	if strOf(x["subdomain"]) == "auth" {
		out = append(out, "The subdomain auth belongs to the sign-in service; choose another.")
	}
	if copy == "" {
		return out
	}
	// Only the diagnostic distinguishes malformed hyphens from platform names.
	forbidden := schemas.forbiddenName.MatchString(copy)
	switch {
	case !schemas.nameForm.MatchString(copy) || forbidden && (strings.HasSuffix(copy, "-") || strings.Contains(copy, "--")):
		out = append(out, fmt.Sprintf("apps/%s: the folder's name is the copy's name, which must be lower-case letters, digits and -, starting with a letter (A2.6).", clean(copy)))
	case forbidden:
		out = append(out, fmt.Sprintf("apps/%s: the name %s belongs to the platform; choose another (A2.6).", copy, copy))
	}
	if _, set := x["subdomain"]; !set && copy == "auth" {
		out = append(out, "The subdomain auth belongs to the sign-in service; choose another.")
	}
	if local := mapOf(mapOf(x["grants"])["loopback"]); local != nil && local["copy"] != copy {
		out = append(out, fmt.Sprintf("apps/%s: grants.loopback names %s. It must name this copy (A7).", clean(copy), local["copy"]))
	}
	for _, c := range framers(x) {
		if c == copy {
			out = append(out, fmt.Sprintf("browser.framable names %s, the copy itself; name the other copies that frame it.", c))
		}
	}
	return out
}

func framers(x map[string]any) []string {
	return strs(mapOf(mapOf(mapOf(x["grants"])["browser"])["framable"])["copies"])
}

// serverQuestions are Machine's checks against the server (backbarlib's
// check_server) that a pair's content raises, and that only the server can
// answer about its data class, framing copies and local ports. Two
// more apply to every copy whatever its content, and
// are left to Machine: the subdomain and the containers' names must be free
// among the server's other copies. The checks that need no server are
// checkCopyOffline's.
func serverQuestions(d, x map[string]any, copy string) []string {
	var out []string
	switch cls := strOf(mapOf(d["data"])["class"]); cls {
	case "personal", "health":
		out = append(out, fmt.Sprintf("backbar.yaml declares data.class: %s, and only the server can say whether its data class (provision_data_class, A8) allows %s.", cls, cls))
	}
	if local := mapOf(mapOf(x["grants"])["loopback"]); local != nil {
		if copy == "" {
			out = append(out, fmt.Sprintf("The loopback grant must belong to the copy in apps/%s (A7).", local["copy"]))
		}
		out = append(out, fmt.Sprintf("Only the server can check that TCP port %v is free and no other copy has a loopback grant (A7).", local["port"]))
	}
	if fs := framers(x); len(fs) > 0 {
		q := "whether it has each of them"
		if copy == "" {
			q += " and whether any is this copy"
		}
		out = append(out, fmt.Sprintf("browser.framable names the copies %s, and only the server can say %s (A2.5).", strings.Join(fs, ", "), q))
	}
	return out
}
