package main

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The reusable app workflow names the kitlint and kitgate it runs (KIT_TOOLS)
// and the oldest kit an app may require (MIN_KIT). Every app's CI runs
// "go run ...@KIT_TOOLS", so a malformed value, or a minimum newer than the
// tools that enforce it, would fail every app at once. This test reads the
// workflow file itself, so the kit's own CI catches that before a release.
func TestAppWorkflowNamesWellFormedKitVersions(t *testing.T) {
	b, err := os.ReadFile("../../.github/workflows/app-ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	value := func(name string) string {
		m := regexp.MustCompile(`(?m)^\s*` + name + `:\s*(\S+)\s*$`).FindSubmatch(b)
		if m == nil {
			t.Fatalf("app-ci.yml does not set %s", name)
		}
		return string(m[1])
	}
	release := regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)
	tools, min := value("KIT_TOOLS"), value("MIN_KIT")
	for name, v := range map[string]string{"KIT_TOOLS": tools, "MIN_KIT": min} {
		if !release.MatchString(v) {
			t.Errorf("%s is %q; it must be a release tag such as v0.7.0", name, v)
		}
	}
	if semverLess(tools, min) {
		t.Errorf("KIT_TOOLS %s is older than MIN_KIT %s: the tools that enforce the minimum must be at least as new as it", tools, min)
	}
}

type appWorkflow struct {
	On struct {
		WorkflowCall struct {
			Inputs map[string]struct {
				Type    string `yaml:"type"`
				Default any    `yaml:"default"`
			} `yaml:"inputs"`
		} `yaml:"workflow_call"`
	} `yaml:"on"`
	Jobs map[string]struct {
		If          string            `yaml:"if"`
		Needs       yaml.Node         `yaml:"needs"` // A single job or a list.
		Permissions map[string]string `yaml:"permissions"`
		Outputs     map[string]string `yaml:"outputs"`
		Steps       []struct {
			ID, Uses, Run string
			With, Env     map[string]string
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

func readAppWorkflow(t *testing.T) appWorkflow {
	t.Helper()
	b, err := os.ReadFile("../../.github/workflows/app-ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	var wf appWorkflow
	if err := yaml.Unmarshal(b, &wf); err != nil {
		t.Fatal(err)
	}
	return wf
}

// The mutation job in app-ci.yml runs only when the caller asks for it and
// only on a pull request, and it can read the repository and nothing else.
func TestAppWorkflowMutationIsOptInAndReadOnly(t *testing.T) {
	wf := readAppWorkflow(t)
	in, ok := wf.On.WorkflowCall.Inputs["mutation-on-access-changes"]
	if !ok || in.Type != "boolean" || in.Default != false {
		t.Errorf("the input mutation-on-access-changes must be a boolean that defaults to false: %+v", in)
	}
	job, ok := wf.Jobs["mutation"]
	if !ok {
		t.Fatal("app-ci.yml has no mutation job")
	}
	for _, want := range []string{"inputs.mutation-on-access-changes", "github.event_name == 'pull_request'"} {
		if !strings.Contains(job.If, want) {
			t.Errorf("the mutation job's condition %q does not require %s", job.If, want)
		}
	}
	if len(job.Permissions) != 1 || job.Permissions["contents"] != "read" {
		t.Errorf("the mutation job's permissions are %v; it needs contents: read and nothing more", job.Permissions)
	}
}

// A skipped job must block publication unless the caller switched it off.
func TestAppWorkflowPublishWaitsForEnabledChecks(t *testing.T) {
	wf := readAppWorkflow(t)
	publish := wf.Jobs["publish"]
	var needs []string
	if err := publish.Needs.Decode(&needs); err != nil {
		t.Fatal(err)
	}
	slices.Sort(needs)
	wantNeeds := []string{"brand-parity", "browser", "checks", "container", "standalone"}
	if !slices.Equal(needs, wantNeeds) {
		t.Errorf("publish needs %v, want %v", needs, wantNeeds)
	}
	const wantIf = `github.event_name == 'push' &&
		github.ref == format('refs/heads/{0}', github.event.repository.default_branch) &&
		!cancelled() &&
		needs.checks.result == 'success' &&
		needs.container.result == 'success' &&
		(needs.browser.result == 'success' || (!inputs.browser-check && needs.browser.result == 'skipped')) &&
		(needs.standalone.result == 'success' || (!inputs.standalone-check && needs.standalone.result == 'skipped')) &&
		(needs.brand-parity.result == 'success' || (!inputs.brand-parity-check && needs.brand-parity.result == 'skipped'))`
	if !slices.Equal(strings.Fields(publish.If), strings.Fields(wantIf)) {
		t.Errorf("publish condition is %q, want %q", publish.If, wantIf)
	}
	for _, job := range []string{"browser", "standalone", "brand-parity"} {
		input := job + "-check"
		if in := wf.On.WorkflowCall.Inputs[input]; in.Type != "boolean" || in.Default != true {
			t.Errorf("%s must be a boolean that defaults to true, got %+v", input, in)
		}
		if got, want := strings.TrimSpace(wf.Jobs[job].If), "inputs."+input; got != want {
			t.Errorf("%s condition is %q, want %q", job, got, want)
		}
	}
}

// Only the digest checked against deploy/data.json may become :main.
func TestAppWorkflowVerifiesDigestBeforePromotion(t *testing.T) {
	jobs := readAppWorkflow(t).Jobs
	publish, verify, promote := jobs["publish"], jobs["verify-image"], jobs["promote"]
	var needs []string
	if err := promote.Needs.Decode(&needs); err != nil {
		t.Fatal(err)
	}
	slices.Sort(needs)
	if verify.Needs.Value != "publish" || !slices.Equal(needs, []string{"publish", "verify-image"}) {
		t.Fatal("promotion must require successful publication and verification of the published image")
	}
	// Explicit status checks keep a caller-disabled ancestor from skipping
	// these jobs after publish has already checked the optional jobs.
	const published = "!cancelled() && needs.publish.result == 'success'"
	for job, want := range map[string]string{
		"verify-image": published,
		"promote":      published + " && needs.verify-image.result == 'success'",
	} {
		got := strings.TrimSpace(jobs[job].If)
		if strings.HasPrefix(got, "${{") && strings.HasSuffix(got, "}}") {
			got = got[3 : len(got)-2]
		}
		if strings.Join(strings.Fields(got), " ") != want {
			t.Errorf("%s condition is %q, want %q", job, got, want)
		}
	}
	inputs := map[string]map[string]string{}
	for _, step := range publish.Steps {
		inputs[step.ID] = step.With
		if strings.Contains(step.Run, ":main") {
			t.Error("publish must leave :main untouched until verification")
		}
	}
	if strings.TrimSpace(inputs["meta"]["tags"]) != "type=sha,format=long" ||
		inputs["build"]["tags"] != "${{ steps.meta.outputs.tags }}" || inputs["build"]["push"] != "true" ||
		publish.Outputs["digest"] != "${{ steps.build.outputs.digest }}" {
		t.Error("publish must push only the commit tag and expose the resulting digest")
	}
	// The declaration output supplies the entire label, or nothing for an
	// older app without deploy/declaration.json.
	labels := inputs["build"]["labels"]
	if strings.Contains(labels, "org.vps-app-kit.declaration=") {
		t.Error("publish must omit the declaration label when the app has no declaration")
	}
	lines := strings.Split(labels, "\n")
	for _, label := range []string{
		"${{ steps.labels.outputs.declaration }}",
		"run.backbar.data=${{ steps.labels.outputs.digest }}",
		`"run.backbar.data-changes=${{ steps.labels.outputs.csv }}"`,
	} {
		if !slices.Contains(lines, label) {
			t.Errorf("publish is missing the build label %q", label)
		}
	}
	if p := verify.Permissions; len(p) != 2 || p["contents"] != "read" || p["packages"] != "read" {
		t.Errorf("verify-image needs read access to contents and packages, got %v", p)
	}
	const digest = "${{ needs.publish.outputs.digest }}"
	verified := false
	for _, step := range verify.Steps {
		if strings.Contains(step.Run, "-data-definition") {
			verified = step.Env["DIGEST"] == digest && strings.Contains(step.Run, "$IMAGE@$DIGEST") &&
				strings.Contains(step.Run, "docker pull") && strings.Contains(step.Run, "cmp deploy/data.json")
			for _, comparison := range []string{
				`--arg revision "$GITHUB_SHA"`,
				`.["org.opencontainers.image.revision"] == $revision`,
				`(.["org.vps-app-kit.declaration"] // "") == $decl`,
				`.["run.backbar.data"] == $data`,
				`.["run.backbar.data-changes"] == $changes`,
			} {
				if !strings.Contains(step.Run, comparison) {
					t.Errorf("verify-image is missing the label comparison %q", comparison)
				}
			}
		}
	}
	if !verified {
		t.Error("verify-image must compare the published digest's data definition with deploy/data.json")
	}
	attested, promoted := false, false
	for _, step := range promote.Steps {
		if strings.HasPrefix(step.Uses, "actions/attest-build-provenance@") {
			attested = step.With["subject-digest"] == digest
		}
		if strings.Contains(step.Run, "docker buildx imagetools create") {
			promoted = attested && step.Env["DIGEST"] == digest &&
				strings.Contains(step.Run, "$IMAGE@$DIGEST") && strings.Contains(step.Run, ":main")
			break
		}
	}
	if !promoted {
		t.Error("promote must move :main to the verified digest after public attestation")
	}
}

// The reusable app workflow checks the module cache against go.sum, which is
// the other half of refusing a vendor directory.
func TestAppWorkflowVerifiesModules(t *testing.T) {
	b, err := os.ReadFile("../../.github/workflows/app-ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^\s*run:\s*go mod verify\s*$`).Match(b) {
		t.Fatal("app-ci.yml does not run go mod verify")
	}
}
