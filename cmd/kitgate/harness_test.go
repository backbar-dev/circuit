package main

// Tests for kitgate that run the kitgate binary with a stand-in for docker
// on PATH, so they need no Docker. kitgate learns of the roles from the
// app's manifest (-manifest, app.yaml by default). The app's routes and
// snippet are the starter's (testdata/starter). Pending C0 must refuse at
// the real CLI, so the tests exercise kitgate in a test process with local
// renderer responses.

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/backbar-dev/circuit/backbar/declaration"
	"github.com/backbar-dev/circuit/gateway"
)

const fakeDocker = `#!/bin/sh
FD="${FAKE_DIR:?}"
printf '%s\n' "$*" >> "$FD/docker.log"
case "$1" in
compose)
  f=""; prev=""
  for a in "$@"; do if [ "$prev" = "-f" ]; then f="$a"; fi; prev="$a"; done
  case " $* " in
    *" up "*) [ -n "$f" ] && cp "$f" "$FD/compose-up.yml"; echo "fake docker: compose up stops here" >&2; exit 1 ;;
    *" ls "*) echo "[]"; exit 0 ;;
  esac
  exit 0 ;;
run)
  last=""; for a in "$@"; do last="$a"; done
  if [ -f "$FD/answers/$last" ]; then cat "$FD/answers/$last"; exit 0; fi
  echo "fake docker: no answer for $*" >&2; exit 1 ;;
esac
exit 0
`

const plainAppYAML = `name: starterapp
title: Starter app
subdomain: starter
data_class: personal
roles:
  - name: admin
    label: Administrator
records:
  - table: notes
    label: Notes
    read: public
    change: public
    reason: Shared with everyone
`

var kitgateBin string

func buildKitgate(t *testing.T) string {
	t.Helper()
	if kitgateBin != "" {
		return kitgateBin
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatal("needs Go on PATH")
	}
	bin := filepath.Join(os.TempDir(), "kitgate-test-"+randHex(4))
	out, err := exec.Command(goBin, "build", "-o", bin, ".").CombinedOutput()
	if err != nil {
		t.Fatalf("build kitgate: %v\n%s", err, out)
	}
	kitgateBin = bin
	return bin
}

const legacyRenderer = "34abbb302c3346aafa5c6705a4c27f007bef7eaa"

// The child never contacts a renderer or starts a stack. Only the role
// manifest is needed to inspect the app environment at fake compose up.
type fakeTransport struct{}

func (fakeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if filepath.Base(req.URL.Path) == os.Getenv("KITGATE_TEST_MISSING") {
		return nil, fmt.Errorf("missing renderer input")
	}
	var body string
	switch filepath.Base(req.URL.Path) {
	case "auth.caddy":
		body = "# test only"
	case "backbarlib.py":
		if req.URL.Path != "/backbar-dev/machine/"+*scaffoldRef+"/scripts/server/backbarlib.py" {
			return nil, fmt.Errorf("unexpected library URL %s", req.URL)
		}
		body = "# shared rules"
	case "render-app-roles.sh", "check-restore-guard.py", "render-egress.py", "render-app-uids.py", "render-app-links.py", "stacklib.py":
		body = ":"
	case "render-caddy-routes.sh":
		if *scaffoldRef != legacyRenderer {
			body = `test -f "$(dirname "$0")/../scripts/server/backbarlib.py" || exit 1
`
		}
		body += `mkdir -p "$2" && printf 'starterapp\tadmin\n' > "$2/app-roles.tsv"`
	default:
		return nil, fmt.Errorf("unexpected fixture URL %s", req.URL)
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func gateChild() error {
	fake := os.Getenv("FAKE_DIR")
	if path, err := exec.LookPath("docker"); fake == "" || err != nil || path != filepath.Join(fake, "bin", "docker") {
		return fmt.Errorf("missing fake docker")
	}
	http.DefaultTransport = fakeTransport{}
	mode, err := gateway.ParseAssertionMode(*assertion)
	if err != nil {
		return err
	}
	gate := &tester{assertion: mode}
	err = gate.run()
	if gate.dir != "" {
		os.RemoveAll(gate.dir)
	}
	return err
}

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "gate-child" {
		os.Args = append(os.Args[:1], os.Args[2:]...)
		flag.Parse()
		if err := gateChild(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	code := m.Run()
	if kitgateBin != "" {
		os.Remove(kitgateBin)
	}
	os.Exit(code)
}

type gateRun struct {
	out, dockerLog, compose string
	code                    int
}

// runKitgate runs kitgate in a directory holding appYAML, with the fake
// docker first on PATH.
func runKitgate(t *testing.T, appYAML string, args ...string) gateRun {
	t.Helper()
	bin := buildKitgate(t)
	if defaultScaffoldRef != "" {
		return invokeGate(t, bin, false, appYAML, args...)
	}
	for _, extra := range [][]string{nil, {"-scaffold-ref", "explicit"}} {
		r := invokeGate(t, bin, false, appYAML, append(args, extra...)...)
		const pending = "kitgate: Machine route renderer pending in untagged Circuit C0. Use a released Circuit toolchain."
		if r.code != 2 || strings.TrimSpace(r.out) != pending || r.dockerLog != "" || r.compose != "" {
			t.Fatalf("expected pending refusal before Docker (%v): %+v", extra, r)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return invokeGate(t, exe, true, appYAML, args...)
}

func invokeGate(t *testing.T, bin string, child bool, appYAML string, args ...string) gateRun {
	t.Helper()
	dir := t.TempDir()
	fake := filepath.Join(dir, "fake")
	answers := filepath.Join(fake, "answers")
	app := filepath.Join(dir, "app")
	for _, d := range []string{answers, app, filepath.Join(fake, "bin")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, src := range map[string]string{"-routes": "testdata/starter/routes.txt", "-caddy": "testdata/starter/starter.caddy"} {
		b, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(answers, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(fake, "bin", "docker"), []byte(fakeDocker), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(app, "app.yaml"), []byte(appYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	argv := append([]string{"-image", "app:ci", "-matrix", "none"}, args...)
	if child {
		argv = append([]string{"gate-child"}, argv...)
	}
	cmd := exec.CommandContext(ctx, bin, argv...)
	cmd.Dir = app
	cmd.Env = append(os.Environ(), "PATH="+filepath.Join(fake, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"), "FAKE_DIR="+fake)
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("kitgate did not finish:\n%s", out)
	}
	r := gateRun{out: string(out)}
	if ee, ok := err.(*exec.ExitError); ok {
		r.code = ee.ExitCode()
	}
	b, _ := os.ReadFile(filepath.Join(fake, "docker.log"))
	r.dockerLog = string(b)
	c, _ := os.ReadFile(filepath.Join(fake, "compose-up.yml"))
	r.compose = string(c)
	return r
}

// An app may run in warn, and kitgate passes the mode to the app.
func TestKitgateWarnPassesTheMode(t *testing.T) {
	r := runKitgate(t, plainAppYAML, "-assertion", "warn")
	needStack(t, r)
	if !strings.Contains(appService(r.compose), "GATEWAY_ASSERTION=warn") {
		t.Errorf("unexpected warn service: %s", r.compose)
	}
}

func needStack(t *testing.T, r gateRun) {
	t.Helper()
	if appService(r.compose) == "" || r.code != 1 || !strings.Contains(r.out, "fake docker: compose up stops here") {
		t.Fatalf("kitgate never reached compose up:\n%s", r.out)
	}
}

// appService returns the app service's block of the compose file.
func appService(compose string) string {
	i := strings.Index(compose, "\n  starterapp:\n")
	if i < 0 {
		return ""
	}
	rest := compose[i+1:]
	if j := regexp.MustCompile(`\n  [a-z0-9_-]+:\n`).FindStringIndex(rest[1:]); j != nil {
		return rest[:j[0]+1]
	}
	return rest
}

// The app is started in enforce by default, and with no removed team
// setting.
func TestKitgateStartsTheAppInEnforce(t *testing.T) {
	r := runKitgate(t, plainAppYAML)
	needStack(t, r)
	app := appService(r.compose)
	if !strings.Contains(app, "GATEWAY_ASSERTION=enforce") {
		t.Errorf("the app service lacks GATEWAY_ASSERTION=enforce:\n%s", app)
	}
	if strings.Contains(r.compose, "GATEWAY_SENDS_TEAM") {
		t.Errorf("the app was given the removed GATEWAY_SENDS_TEAM:\n%s", app)
	}
}

// Use the test child even when the production CLI is held for Machine.
func TestKitgateIncompleteRenderer(t *testing.T) {
	if *scaffoldRef != declaration.VendoredSpec().Commit {
		t.Fatal("the default renderer revision differs from the vendored Machine specification")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	needStack(t, invokeGate(t, exe, true, plainAppYAML))
	t.Run("legacy override", func(t *testing.T) {
		t.Setenv("KITGATE_TEST_MISSING", "backbarlib.py")
		needStack(t, invokeGate(t, exe, true, plainAppYAML, "-scaffold-ref", legacyRenderer))
	})
	t.Run("override requiring shared rules", func(t *testing.T) {
		needStack(t, invokeGate(t, exe, true, plainAppYAML, "-scaffold-ref", "other"))
		t.Setenv("KITGATE_TEST_MISSING", "backbarlib.py")
		r := invokeGate(t, exe, true, plainAppYAML, "-scaffold-ref", "other")
		if r.code != 1 || !strings.Contains(r.out, "route rendering failed before stack creation") || r.compose != "" {
			t.Fatalf("missing rules did not stop the override: %+v", r)
		}
	})
	for _, name := range []string{
		"render-caddy-routes.sh", "render-app-roles.sh", "check-restore-guard.py",
		"render-egress.py", "render-app-uids.py", "render-app-links.py", "stacklib.py", "backbarlib.py",
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("KITGATE_TEST_MISSING", name)
			r := invokeGate(t, exe, true, plainAppYAML)
			if r.code != 1 || !strings.Contains(r.out, "route rendering failed before stack creation") ||
				strings.Contains(r.dockerLog, " up ") || r.compose != "" {
				t.Fatalf("missing %s did not stop stack creation: %+v", name, r)
			}
		})
	}
}
