package main

import (
	"flag"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

var machineRelease = flag.String("machine-release", "", "published Machine tag for the release guard")

func TestReleaseInputs(t *testing.T) {
	if *machineRelease == "" {
		t.Skip("run by the release guard")
	}
	if machineReleasePending {
		t.Fatal("kitlint: Machine declaration requirements pending")
	}

	// kitlint reads one file from Machine main. An unrelated change on main
	// need not block a release. Compare this file at the two revisions.
	path, ok := strings.CutPrefix(machineRequirementsURL, "https://raw.githubusercontent.com/backbar-dev/machine/main/")
	if !ok {
		t.Fatalf("unexpected Machine requirements URL %q", machineRequirementsURL)
	}
	blob := func(ref string) string {
		cmd := exec.Command("gh", "api", "repos/backbar-dev/machine/contents/"+path+"?ref="+ref,
			"--jq", `select(.type == "file") | .sha`)
		cmd.Stderr = os.Stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("read Machine requirements at %s: %v", ref, err)
		}
		return strings.TrimSpace(string(out))
	}
	if !sameRequirements(blob("main"), blob(*machineRelease)) {
		t.Fatalf("Machine requirements on main do not match %s", *machineRelease)
	}
}

func sameRequirements(main, released string) bool {
	return regexp.MustCompile("^[0-9a-f]{40}$").MatchString(main) && main == released
}

func TestReleaseRequirements(t *testing.T) {
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	if !sameRequirements(a, a) || sameRequirements(a, b) || sameRequirements("", "") || sameRequirements("null", "null") {
		t.Fatal("only two identical file hashes should pass")
	}
}
