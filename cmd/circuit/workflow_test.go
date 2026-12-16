package main

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/backbar-dev/circuit/backbar"
	"gopkg.in/yaml.v3"
)

type step struct {
	ID   string            `yaml:"id"`
	Name string            `yaml:"name"`
	If   string            `yaml:"if"`
	Uses string            `yaml:"uses"`
	Run  string            `yaml:"run"`
	With map[string]string `yaml:"with"`
}

func publishJob(t *testing.T) (needs []string, perms map[string]string, steps []step) {
	t.Helper()
	b, err := os.ReadFile("../../.github/workflows/app-ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	var wf struct {
		Jobs map[string]struct {
			Needs       yaml.Node         `yaml:"needs"`
			If          string            `yaml:"if"`
			Permissions map[string]string `yaml:"permissions"`
			Steps       []step            `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(b, &wf); err != nil {
		t.Fatal(err)
	}
	j, ok := wf.Jobs["publish"]
	if !ok {
		t.Fatal("app-ci.yml has no publish job")
	}
	if !strings.Contains(j.If, "github.event_name == 'push'") {
		t.Fatalf("the publish job runs on %q, not only on a push to the default branch", j.If)
	}
	if err := j.Needs.Decode(&needs); err != nil {
		t.Fatalf("the publish job's needs: %v", err)
	}
	return needs, j.Permissions, j.Steps
}

// The attestation is what makes an app verified (A1), so it must be signed
// only after every check, for the label the image actually carries, with
// the predicate type and label name that Machine's check reads.
func TestPublishAttestsTheLabelAfterTheChecks(t *testing.T) {
	needs, perms, steps := publishJob(t)
	for _, want := range []string{"checks", "container"} {
		found := false
		for _, n := range needs {
			found = found || n == want
		}
		if !found {
			t.Errorf("the publish job does not need %s, so it could attest an image whose checks failed", want)
		}
	}
	if perms["attestations"] != "write" || perms["id-token"] != "write" {
		t.Errorf("the publish job cannot sign an attestation: permissions %v", perms)
	}
	index := map[string]int{}
	var attest, signer step
	for i, s := range steps {
		switch {
		case s.ID == "backbar":
			index["read"] = i
			if !strings.Contains(s.Run, `tool="github.com/backbar-dev/circuit/cmd/circuit@${KIT_TOOLS}"`) ||
				!strings.Contains(s.Run, `go run "$tool" label .`) || !strings.Contains(s.Run, `go run "$tool" label -predicate`) {
				t.Errorf("the backbar step does not run circuit label at KIT_TOOLS:\n%s", s.Run)
			}
			if !strings.Contains(s.Run, backbar.LabelName+"=") {
				t.Errorf("the backbar step does not write the label %s", backbar.LabelName)
			}
		case s.ID == "build":
			index["build"] = i
		case strings.Contains(s.Name, "carries backbar.yaml unchanged"):
			index["readback"] = i
			if !strings.Contains(s.Run, `Labels["`+backbar.LabelName+`"]`) {
				t.Errorf("the read-back step does not read %s", backbar.LabelName)
			}
		case s.ID == "signer":
			index["signer"] = i
			signer = s
			if !strings.Contains(s.Run, "job_workflow_ref") ||
				!strings.Contains(s.Run, "backbar-dev/circuit/.github/workflows/app-ci.yml@refs/heads/main |") ||
				!strings.Contains(s.Run, "backbar-dev/circuit/.github/workflows/app-ci.yml@refs/tags/v*)") {
				t.Errorf("the signer step does not hold the workflow to main or a release tag:\n%s", s.Run)
			}
		case strings.HasPrefix(s.Uses, "actions/attest@"):
			index["attest"] = i
			attest = s
			if s.If != "steps.signer.outputs.ok == 'true'" {
				t.Errorf("the attest step runs on %q, not only when the signer step passed", s.If)
			}
		}
	}
	for _, k := range []string{"read", "build", "readback", "signer", "attest"} {
		if _, ok := index[k]; !ok {
			t.Fatalf("the publish job has no %s step", k)
		}
	}
	if !(index["read"] < index["build"] && index["build"] < index["readback"] && index["readback"] < index["signer"] && index["signer"] < index["attest"]) {
		t.Errorf("the steps are out of order: %v", index)
	}
	if !regexp.MustCompile(`^actions/attest@[0-9a-f]{40}$`).MatchString(strings.Fields(attest.Uses)[0]) {
		t.Errorf("actions/attest is not pinned by commit: %s", attest.Uses)
	}
	if attest.With["predicate-type"] != backbar.PredicateType {
		t.Errorf("predicate-type is %q, want %q", attest.With["predicate-type"], backbar.PredicateType)
	}
	if attest.With["subject-digest"] != "${{ steps.build.outputs.digest }}" || attest.With["push-to-registry"] != "true" {
		t.Errorf("the attestation's subject or registry push is wrong: %v", attest.With)
	}
	if !strings.Contains(signer.If, "steps.backbar.outputs.label != ''") || !strings.Contains(signer.If, "visibility == 'public'") {
		t.Errorf("the signer step, which the attestation waits for, runs without a label or for a private repository: if %q", signer.If)
	}
}

func TestLabelAndPredicate(t *testing.T) {
	var out, errb strings.Builder
	if code := run([]string{"label", "testdata/app"}, nil, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	l := strings.TrimSuffix(out.String(), "\n")
	if strings.Contains(l, "\n") || !strings.HasPrefix(l, `{"backbar":1,`) {
		t.Fatalf("label %q", l)
	}
	f, err := backbar.Parse([]byte(l)) // JSON is YAML: the label reads back as the same file
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := f.Label(); string(again) != l {
		t.Fatalf("the label does not round-trip:\n%s\n%s", l, again)
	}
	out.Reset()
	if code := run([]string{"label", "-predicate", "-circuit", "v9.9.9", "testdata/app"}, nil, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	want := backbar.NewPredicate([]byte(l), "v9.9.9").LabelSHA256
	if !strings.Contains(out.String(), `"label_sha256":"`+want+`"`) || !strings.Contains(out.String(), `"circuit":"v9.9.9"`) {
		t.Fatalf("predicate %s", out.String())
	}
}

// Only the publish job may mint an OIDC token or write an attestation. A
// job that runs the app's own code with either could sign under this
// workflow's identity, so the publish job's permissions are exact, and no
// other job, nor the workflow as a whole, holds id-token or attestations.
func TestOnlyPublishCanAttest(t *testing.T) {
	for _, name := range []string{"app-ci.yml", "app-mutation.yml"} {
		b, err := os.ReadFile("../../.github/workflows/" + name)
		if err != nil {
			t.Fatal(err)
		}
		var wf struct {
			Permissions yaml.Node `yaml:"permissions"`
			Jobs        map[string]struct {
				Permissions yaml.Node `yaml:"permissions"`
			} `yaml:"jobs"`
		}
		if err := yaml.Unmarshal(b, &wf); err != nil {
			t.Fatal(err)
		}
		perms := func(where string, n yaml.Node) map[string]string {
			m := map[string]string{}
			if n.Kind == 0 {
				return m
			}
			if n.Kind != yaml.MappingNode {
				t.Errorf("%s: %s sets permissions to %q, not a list of scopes", name, where, n.Value)
				return m
			}
			if err := n.Decode(&m); err != nil {
				t.Fatalf("%s: %s: %v", name, where, err)
			}
			return m
		}
		if top := perms("the workflow", wf.Permissions); len(top) != 0 {
			t.Errorf("%s grants %v to every job", name, top)
		}
		for job, j := range wf.Jobs {
			p := perms("job "+job, j.Permissions)
			if name == "app-ci.yml" && job == "publish" {
				want := map[string]string{"contents": "read", "packages": "write", "id-token": "write", "attestations": "write"}
				if len(p) != len(want) {
					t.Errorf("publish permissions %v, want exactly %v", p, want)
				}
				for k, v := range want {
					if p[k] != v {
						t.Errorf("publish permission %s is %q, want %q", k, p[k], v)
					}
				}
				continue
			}
			for _, k := range []string{"id-token", "attestations"} {
				if v, ok := p[k]; ok && v != "none" {
					t.Errorf("%s: job %s holds %s: %s; only publish may", name, job, k, v)
				}
			}
		}
	}
}

// circuitSince is the first Circuit release that carries cmd/circuit,
// which the checks and publish jobs run at KIT_TOOLS. The release guard
// makes KIT_TOOLS equal the tag being cut, so a release older than this
// would run a cmd/circuit that does not exist and fail every app that has
// backbar.yaml.
const circuitSince = "v0.35.0"

func TestKitToolsCarriesCmdCircuit(t *testing.T) {
	for _, name := range []string{"app-ci.yml", "app-mutation.yml"} {
		b, err := os.ReadFile("../../.github/workflows/" + name)
		if err != nil {
			t.Fatal(err)
		}
		m := regexp.MustCompile(`(?m)^\s*KIT_TOOLS:\s*v(\d+)\.(\d+)\.(\d+)\s*$`).FindSubmatch(b)
		if m == nil {
			t.Fatalf("%s does not set KIT_TOOLS to a release", name)
		}
		var got, want [3]int
		for i := range 3 {
			got[i], _ = strconv.Atoi(string(m[i+1]))
		}
		fmt.Sscanf(circuitSince, "v%d.%d.%d", &want[0], &want[1], &want[2])
		for i := range 3 {
			if got[i] != want[i] {
				if got[i] < want[i] {
					t.Errorf("%s: KIT_TOOLS is v%d.%d.%d, older than %s, the first release with cmd/circuit", name, got[0], got[1], got[2], circuitSince)
				}
				break
			}
		}
	}
}

// A job that can sign or push never restores a Go cache, because an earlier
// job ran the app's own code and could have written to it. Its Go tools
// run with a fresh, empty module and build cache, -mod=readonly and the
// checksum database at its defaults.
func TestPublishUsesNoSharedGoCache(t *testing.T) {
	b, err := os.ReadFile("../../.github/workflows/app-ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	var wf struct {
		Jobs map[string]struct {
			Permissions map[string]string `yaml:"permissions"`
			Steps       []step            `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(b, &wf); err != nil {
		t.Fatal(err)
	}
	checked := 0
	for name, j := range wf.Jobs {
		p := j.Permissions
		if p["id-token"] != "write" && p["attestations"] != "write" && p["packages"] != "write" {
			continue
		}
		for _, s := range j.Steps {
			if strings.Contains(s.Uses, "actions/cache") {
				t.Errorf("job %s restores a cache with %s", name, s.Uses)
			}
			if strings.Contains(s.Uses, "actions/setup-go") && s.With["cache"] != "false" {
				t.Errorf("job %s: setup-go has cache %q, want false", name, s.With["cache"])
			}
			if strings.Contains(s.With["cache-from"], "type=gha") {
				t.Errorf("job %s: %s restores a build cache", name, s.Uses)
			}
			if !regexp.MustCompile(`(?m)^\s*go (run|build|install|test)\b`).MatchString(s.Run) {
				continue
			}
			checked++
			for _, want := range []string{
				"unset GONOSUMDB GONOSUMCHECK GOPRIVATE GOINSECURE GOSUMDB GOPROXY",
				`GOMODCACHE="$(mktemp -d)"`,
				`GOCACHE="$(mktemp -d)"`,
				"export GOENV=off GOFLAGS=-mod=readonly GOMODCACHE GOCACHE",
			} {
				i := strings.Index(s.Run, want)
				if i < 0 || i > regexp.MustCompile(`(?m)^\s*go `).FindStringIndex(s.Run)[0] {
					t.Errorf("job %s, step %s: %q is missing before the first go command", name, s.Name, want)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("found no go command in a job that can sign or push")
	}
}
