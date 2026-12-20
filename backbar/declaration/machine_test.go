package declaration

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

// The harness that proves this package against Machine's shared examples,
// vendored in testdata/examples by scripts/vendor-machine-spec.sh at the
// commit spec/machine.lock names. It judges every example and requires
// Circuit's verdict to equal the verdict the example declares: valid
// examples are accepted, invalid ones refused, and an example that needs
// the server is reported as needing it. No example is skipped.
//
// An example declares its verdict by its folder, valid/ or invalid/, and by
// its # check: line (schema, file or tool), which says who can judge it.
// Machine's examples do not yet say which ones need the server, so
// testdata/needs-server.txt lists them, each with the question it raises;
// an example that says so itself, with a "# server:" line, needs no entry.

const examplesDir = "testdata/examples"

// example is one file of Machine's corpus.
type example struct {
	path   string // relative to examplesDir
	valid  bool
	check  string // schema, file or tool
	server bool   // the example says it needs the server
	body   []byte
}

func (e example) isDecisions() bool { return strings.HasSuffix(e.path, ".backbar-decisions.yaml") }

func (e example) stem() string {
	base := filepath.Base(e.path)
	base = strings.TrimSuffix(base, ".backbar-decisions.yaml")
	return strings.TrimSuffix(base, ".backbar.yaml")
}

var headerLine = regexp.MustCompile(`^#\s*(breaks|check|known-gap|server):\s*(.*\S)\s*$`)

func loadExamples(t *testing.T) []example {
	t.Helper()
	var out []example
	err := filepath.WalkDir(examplesDir, func(p string, de fs.DirEntry, err error) error {
		if err != nil || de.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(examplesDir, p)
		if !strings.HasSuffix(rel, ".backbar.yaml") && !strings.HasSuffix(rel, ".backbar-decisions.yaml") {
			t.Errorf("%s: an example's name ends in .backbar.yaml or .backbar-decisions.yaml", rel)
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		e := example{path: rel, body: b}
		switch strings.SplitN(rel, string(filepath.Separator), 2)[0] {
		case "valid":
			e.valid = true
		case "invalid":
		default:
			t.Errorf("%s: an example lies under valid/ or invalid/", rel)
		}
		for _, line := range strings.Split(string(b), "\n") {
			m := headerLine.FindStringSubmatch(line)
			if m == nil {
				if !strings.HasPrefix(line, "#") {
					break
				}
				continue
			}
			switch m[1] {
			case "check":
				e.check = m[2]
			case "server":
				e.server = true
			}
		}
		if !slices.Contains([]string{"schema", "file", "tool"}, e.check) {
			t.Errorf("%s: the # check: line is %q, not schema, file or tool", rel, e.check)
		}
		out = append(out, e)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestMachineLock requires every vendored file to be the one the lock
// records, and the lock to record every vendored file.
func TestMachineLock(t *testing.T) {
	l := VendoredSpec()
	if !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(l.Commit) {
		t.Fatalf("spec/machine.lock names the commit %q, not a full commit id", l.Commit)
	}
	seen := map[string]bool{}
	for _, root := range []string{"spec/v1", examplesDir, "../../cmd/kitgate/interlock.json"} {
		err := filepath.WalkDir(root, func(p string, de fs.DirEntry, err error) error {
			if err != nil || de.IsDir() {
				return err
			}
			p = filepath.ToSlash(p)
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(b)
			want, ok := l.SHA256[p]
			switch {
			case !ok:
				t.Errorf("%s is not in spec/machine.lock; vendor with scripts/vendor-machine-spec.sh, never by hand", p)
			case hex.EncodeToString(sum[:]) != want:
				t.Errorf("%s differs from spec/machine.lock. Re-import with scripts/vendor-machine-spec.sh", p)
			}
			seen[p] = true
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// kitgate checks these inputs when fetched. The import check reproduces
	// their hashes from the same Machine commit as the vendored files.
	inputs, err := os.ReadFile("../../cmd/kitgate/renderer-inputs.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range strings.Fields(string(inputs)) {
		p := "machine/" + input
		if sum, err := hex.DecodeString(l.SHA256[p]); err != nil || len(sum) != sha256.Size || seen[p] {
			t.Errorf("expected one sha256 for %s in spec/machine.lock", p)
		}
		seen[p] = true
	}
	for p := range l.SHA256 {
		if !seen[p] {
			t.Errorf("spec/machine.lock lists %s, which is missing", p)
		}
	}
	if schemas.err != nil {
		t.Fatal(schemas.err)
	}
}

// needsServer reads testdata/needs-server.txt: the example's path, then
// after a tab the question it raises.
func needsServer(t *testing.T) map[string]string {
	t.Helper()
	f, err := os.Open("testdata/needs-server.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		path, why, ok := strings.Cut(line, "\t")
		if !ok {
			t.Fatalf("needs-server.txt: %q has no tab between the example and its question", line)
		}
		out[path] = why
	}
	return out
}

// judgement is one verdict the harness requires.
type judgement struct {
	name string
	got  Report
	want Verdict
	// subject is the example whose marks decide the stage checks.
	subject example
	// question is the question needs-server.txt records under listed,
	// when it lists the example.
	question, listed string
}

// TestMachineExamples judges every example, with no skips. A backbar.yaml
// and a decisions file with the same name before the ending are a pair,
// and are judged together; a folder below valid/ or invalid/ that holds one
// backbar.yaml pairs it with each decisions file there (two-copies). A
// file with no partner is judged alone. Each half of a pair is also judged
// alone, and must fail, if at all, only on the pairing.
func TestMachineExamples(t *testing.T) {
	all := loadExamples(t)
	if len(all) < 300 {
		t.Fatalf("the vendored corpus has %d examples; vendor it again", len(all))
	}
	overlay := needsServer(t)
	byDir := map[string][]example{}
	for _, e := range all {
		dir := filepath.Dir(e.path)
		byDir[dir] = append(byDir[dir], e)
	}
	var js []judgement
	paired := map[string]bool{}
	for dir, es := range byDir {
		var decls []example
		for _, e := range es {
			if !e.isDecisions() {
				decls = append(decls, e)
			}
		}
		for _, e := range es {
			if !e.isDecisions() {
				continue
			}
			var partner *example
			for i := range decls {
				if decls[i].stem() == e.stem() {
					partner = &decls[i]
				}
			}
			if partner == nil && len(decls) == 1 && strings.Contains(dir, string(filepath.Separator)) {
				partner = &decls[0]
			}
			if partner == nil {
				continue
			}
			paired[e.path], paired[partner.path] = true, true
			want, q, k := verdictOf(t, *partner, e, overlay)
			js = append(js, judgement{"pair " + partner.path + " + " + filepath.Base(e.path), Check(partner.body, e.body), want, e, q, k})
		}
	}
	for _, e := range all {
		if paired[e.path] {
			continue
		}
		want, q, k := verdictOf(t, e, e, overlay)
		if e.isDecisions() {
			js = append(js, judgement{e.path, CheckDecisions(e.body), want, e, q, k})
		} else {
			js = append(js, judgement{e.path, Check(e.body, nil), want, e, q, k})
		}
	}
	sort.Slice(js, func(i, j int) bool { return js[i].name < js[j].name })

	matched := 0
	reported := map[string]bool{}
	for _, j := range js {
		t.Run(j.name, func(t *testing.T) {
			if got := j.got.Verdict(); got != j.want {
				t.Fatalf("Circuit's verdict is %q, and the example declares %q:\n%s\n%s", got, j.want, problems(j.got), strings.Join(j.got.Server, "\n"))
			}
			if j.question != "" && strings.Join(j.got.Server, " ") != j.question {
				t.Fatalf("needs-server.txt records the question\n  %s\nand Circuit asks\n  %s", j.question, strings.Join(j.got.Server, " "))
			}
			checkStages(t, j.subject, j.got)
			matched++
		})
		reported[j.listed] = true
	}
	for p := range overlay {
		if !reported[p] {
			t.Errorf("needs-server.txt lists %s, which no judgement reaches", p)
		}
	}
	// Each half of a valid pair, alone, is refused only for wanting a
	// grant.
	for _, e := range all {
		if !paired[e.path] || !e.valid {
			continue
		}
		t.Run("alone "+e.path, func(t *testing.T) {
			var r Report
			if e.isDecisions() {
				r = CheckDecisions(e.body)
			} else {
				r = Check(e.body, nil)
			}
			for _, p := range r.Problems {
				if p.Stage != StagePair {
					t.Errorf("one half of a valid pair is refused alone at the %s stage: %s", p.Stage, p.Message)
				}
			}
		})
	}
	t.Logf("Machine %s: %d of %d judgements match", VendoredSpec().Commit[:7], matched, len(js))
}

// verdictOf is the verdict an example declares: its folder's, or needs the
// server where it says so or the overlay lists it.
func verdictOf(t *testing.T, subject, other example, overlay map[string]string) (Verdict, string, string) {
	var question, listed string
	for _, e := range []example{subject, other} {
		key := strings.TrimSuffix(strings.TrimSuffix(filepath.ToSlash(e.path), ".backbar.yaml"), ".backbar-decisions.yaml")
		if q, ok := overlay[key]; ok {
			question, listed = q, key
			if subject.server || other.server {
				t.Errorf("%s says itself that it needs the server; remove it from needs-server.txt", key)
			}
		}
	}
	switch {
	case !subject.valid || !other.valid:
		return Refused, question, listed
	case question != "" || subject.server || other.server:
		return NeedsServer, question, listed
	}
	return Accepted, "", ""
}

// checkStages requires the refusal to come from the stage the example's
// mark names: an example marked schema is refused by the reader or its
// schema, and one marked file or tool passes its schema. An invalid
// example marked file is refused from backbar.yaml alone.
func checkStages(t *testing.T, e example, r Report) {
	t.Helper()
	stages := map[Stage]bool{}
	for _, p := range r.Problems {
		stages[p.Stage] = true
	}
	switch {
	case e.valid:
	case e.check == "schema":
		if !stages[StageRead] && !stages[StageSchema] {
			t.Errorf("marked schema, and refused only by later checks:\n%s", problems(r))
		}
	default:
		if stages[StageSchema] {
			t.Errorf("marked %s, and its schema refuses it:\n%s", e.check, problems(r))
		}
		if e.check == "file" && !e.isDecisions() {
			if alone := Check(e.body, nil); !hasStage(alone, StageRead, StageFile) {
				t.Errorf("marked file, and backbar.yaml alone is not refused by its own checks:\n%s", problems(alone))
			}
		}
	}
}

func hasStage(r Report, stages ...Stage) bool {
	for _, p := range r.Problems {
		if slices.Contains(stages, p.Stage) {
			return true
		}
	}
	return false
}

func problems(r Report) string {
	var b strings.Builder
	for _, p := range r.Problems {
		b.WriteString("  [" + string(p.Stage) + "] " + p.Message + "\n")
	}
	return b.String()
}

// TestMachineMarks reports each invalid example marked tool that
// backbar.yaml alone already refuses, which Circuit could judge without the
// decisions file. It fails on none: the list is for Machine's attention.
func TestMachineMarks(t *testing.T) {
	for _, e := range loadExamples(t) {
		if e.valid || e.check != "tool" || e.isDecisions() {
			continue
		}
		if r := Check(e.body, nil); hasStage(r, StageFile) {
			t.Logf("%s is marked tool, and backbar.yaml alone refuses it", e.path)
		}
	}
}
