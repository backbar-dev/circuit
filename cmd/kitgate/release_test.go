package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"github.com/backbar-dev/circuit/backbar/declaration"
)

// Ordinary builds can work against Machine main. Only a release needs
// evidence that the exact inputs of the tool have been published.
var machineRelease = flag.String("machine-release", "", "published Machine tag for the release guard")

func TestReleaseInputs(t *testing.T) {
	if *machineRelease == "" {
		t.Skip("run by the release guard")
	}
	if pinErr != nil {
		t.Fatal(pinErr)
	}
	gh := func(args ...string) (string, error) {
		cmd := exec.Command("gh", args...)
		cmd.Stderr = os.Stderr
		out, err := cmd.Output()
		return strings.TrimSpace(string(out)), err
	}
	if err := releasedInputs(*machineRelease, defaultScaffoldRef, declaration.VendoredSpec().Commit, pinnedGateway, gh); err != nil {
		t.Fatal(err)
	}
}

func releasedInputs(tag, renderer, spec string, gateway gatewayPin, gh func(...string) (string, error)) error {
	commit := regexp.MustCompile("^[0-9a-f]{40}$")
	if !commit.MatchString(renderer) || !commit.MatchString(spec) {
		return fmt.Errorf("Machine renderer or specification pending")
	}

	// A published input can precede the tagged commit.
	const machine = "repos/backbar-dev/machine"
	pins := []string{renderer}
	if renderer != spec {
		pins = append(pins, spec)
	}
	for _, pin := range pins {
		base, err := gh("api", machine+"/compare/"+pin+"..."+tag+"?per_page=1", "--jq", ".merge_base_commit.sha")
		if err != nil {
			return fmt.Errorf("compare Machine %s with %s: %w", pin, tag, err)
		}
		if base != pin {
			return fmt.Errorf("Machine %s does not include %s", tag, pin)
		}
	}

	// The standard and demo images share a source and signing workflow.
	// Resolve the published standard tag and check its attested digest.
	digest, err := gh("attestation", "verify", "oci://ghcr.io/backbar-dev/interlock:sha-"+gateway.Commit,
		"--repo", "backbar-dev/interlock", "--deny-self-hosted-runners",
		"--signer-workflow", "backbar-dev/interlock/.github/workflows/ordinary.yml",
		"--source-ref", "refs/heads/main", "--source-digest", gateway.Commit,
		"--format", "json", "--jq", `[.[].verificationResult.statement.subject[] | select(.name == "ghcr.io/backbar-dev/interlock") | .digest.sha256] | unique | .[]`)
	if err != nil {
		return fmt.Errorf("verify the published Interlock image: %w", err)
	}
	if "sha256:"+digest != gateway.Digest {
		return fmt.Errorf("standard Interlock image does not match %s", gateway.Digest)
	}
	return nil
}

func TestReleaseNeedsBothMachineInputsAndThePublishedImage(t *testing.T) {
	const tag = "v2026.12.19.3"
	digest := strings.TrimPrefix(pinnedGateway.Digest, "sha256:")
	renderer, spec := strings.Repeat("a", 40), strings.Repeat("b", 40)
	for _, tc := range []struct {
		name, renderer, spec string
		answers              []string // One result per call. Missing results simulate a failed lookup.
		want                 string
	}{
		{"pending renderer", "", spec, nil, "pending"},
		{"pending specification", renderer, "", nil, "pending"},
		{"renderer pending", renderer, spec, []string{spec}, "does not include " + renderer},
		{"specification pending", renderer, spec, []string{renderer, renderer}, "does not include " + spec},
		{"comparison failed", renderer, spec, nil, "compare Machine"},
		{"image unverified", renderer, spec, []string{renderer, spec}, "verify the published Interlock"},
		{"missing standard image", renderer, spec, []string{renderer, spec, ""}, "does not match"},
		{"different build", renderer, spec, []string{renderer, spec, strings.Repeat("f", 64)}, "does not match"},
		{"multiple builds", renderer, spec, []string{renderer, spec, digest + "\nother"}, "does not match"},
		{"both released", renderer, spec, []string{renderer, spec, digest}, ""},
		{"shared pin", spec, spec, []string{spec, digest}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var lookups []string
			for _, pin := range []string{tc.renderer, tc.spec} {
				path := "repos/backbar-dev/machine/compare/" + pin + "..." + tag + "?per_page=1"
				if len(lookups) == 0 || path != lookups[0] {
					lookups = append(lookups, path)
				}
			}
			gh := func(args ...string) (string, error) {
				if len(lookups) > 0 {
					if args[0] != "api" || args[1] != lookups[0] {
						t.Fatalf("want %s, got %v", lookups[0], args)
					}
					lookups = lookups[1:]
				} else {
					cmd := strings.Join(args, " ")
					for _, part := range []string{
						"attestation verify oci://ghcr.io/backbar-dev/interlock:sha-" + pinnedGateway.Commit,
						"--source-digest " + pinnedGateway.Commit,
						"--signer-workflow backbar-dev/interlock/.github/workflows/ordinary.yml",
						"--source-ref refs/heads/main", "--deny-self-hosted-runners",
					} {
						if !strings.Contains(cmd, part) {
							t.Fatalf("missing %q in %s", part, cmd)
						}
					}
				}
				if len(tc.answers) == 0 {
					return "", os.ErrNotExist
				}
				answer := tc.answers[0]
				tc.answers = tc.answers[1:]
				return answer, nil
			}
			err := releasedInputs(tag, tc.renderer, tc.spec, pinnedGateway, gh)
			if len(tc.answers) > 0 || (tc.want == "" && err != nil) || (tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want))) {
				t.Fatalf("got %v, want %q, unused responses %v", err, tc.want, tc.answers)
			}
		})
	}
}
