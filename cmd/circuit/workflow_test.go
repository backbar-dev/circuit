package main

import (
	"os"
	"regexp"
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
	var attest step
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
		case strings.HasPrefix(s.Uses, "actions/attest@"):
			index["attest"] = i
			attest = s
		}
	}
	for _, k := range []string{"read", "build", "readback", "attest"} {
		if _, ok := index[k]; !ok {
			t.Fatalf("the publish job has no %s step", k)
		}
	}
	if !(index["read"] < index["build"] && index["build"] < index["readback"] && index["readback"] < index["attest"]) {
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
	if !strings.Contains(attest.If, "steps.backbar.outputs.label != ''") {
		t.Errorf("the attestation runs without a label: if %q", attest.If)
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
