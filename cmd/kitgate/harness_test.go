package main

// Tests for kitgate that run the kitgate binary with a stand-in for docker
// on PATH, so they need no Docker. kitgate learns of the roles from the
// app's manifest (-manifest, app.yaml by default). The app's routes and
// snippet are the starter's (testdata/starter). Run main in a test process
// with local renderer responses, even when a Machine revision is pinned.

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/backbar-dev/circuit/backbar/declaration"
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

const legacyRenderer = "34abbb302c3346aafa5c6705a4c27f007bef7eaa"

// Circuit v0.42.0 used the shared rules before Machine added the link check.
const rulesOnlyRenderer = "44864332356a7cea0248152677a53711fe02efee"
const beforeCompose = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
const allHelpers = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
const composeTool = "docker/compose_tool.py"
const links = "scripts/server/render-links.py"
const rules = "scripts/server/backbarlib.py"

func rendererFixture(name, ref string) string {
	switch name {
	case "docker/render-caddy-routes.sh":
		script := "touch \"$FAKE_DIR/rendered\"\n"
		if ref == beforeCompose || ref == allHelpers {
			script += `test -s "$(dirname "$0")/../scripts/server/render-links.py" || exit 1` + "\n"
		}
		if ref != legacyRenderer {
			script += `test -s "$(dirname "$0")/../$FAKE_RULES" || exit 1` + "\n"
		}
		return script + `mkdir -p "$2" && printf 'starterapp\tadmin\n' > "$2/app-roles.tsv"`
	case "docker/check-restore-guard.py":
		if ref == allHelpers {
			return `# runpy.run_path(str(Path(__file__).with_name("compose_tool.py")))`
		}
	case "docker/stacklib.py":
		// The default still has to verify the rules without an import.
		if ref != legacyRenderer && ref != defaultScaffoldRef {
			return "# import scripts/server/backbarlib.py"
		}
	}
	return "# fixture for " + name + " at " + ref
}

type fakeTransport struct{}

func (fakeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	const root = "https://raw.githubusercontent.com/backbar-dev/"
	status, body := http.StatusOK, "# guard-contract: 6\n"
	if req.URL.String() != root+"interlock/"+*gatewayRef+"/deploy/auth.caddy" {
		name, ok := strings.CutPrefix(req.URL.String(), root+"machine/"+*scaffoldRef+"/")
		if !ok || !slices.Contains(strings.Fields(rendererInputs), name) {
			return nil, fmt.Errorf("unexpected fixture URL %s", req.URL)
		}
		body = rendererFixture(name, *scaffoldRef)
		if name == os.Getenv("KITGATE_TEST_MISSING") {
			status = http.StatusNotFound
		}
		if name == os.Getenv("KITGATE_TEST_CHANGED") {
			body = os.Getenv("KITGATE_TEST_BODY")
		}
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "gate-child" {
		os.Args = append(os.Args[:1], os.Args[2:]...)
		fake := os.Getenv("FAKE_DIR")
		if path, err := exec.LookPath("docker"); fake == "" || err != nil || path != filepath.Join(fake, "bin", "docker") {
			fmt.Fprintln(os.Stderr, "missing fake docker")
			os.Exit(1)
		}
		// Only the child substitutes fixture hashes. The transport may then
		// return different bytes, even for a successful HTTP response.
		hashes := declaration.VendoredSpec().SHA256
		for _, name := range strings.Fields(rendererInputs) {
			key := "machine/" + name
			if name == os.Getenv("KITGATE_TEST_UNLOCKED") {
				delete(hashes, key)
			} else if _, ok := hashes[key]; ok {
				hashes[key] = fmt.Sprintf("%x", sha256.Sum256([]byte(rendererFixture(name, defaultScaffoldRef))))
			}
		}
		http.DefaultTransport = fakeTransport{}
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type gateRun struct {
	out, dockerLog, compose string
	rendered                bool
	code                    int
}

// runKitgate runs kitgate in a directory holding appYAML, with the fake
// docker first on PATH.
func runKitgate(t *testing.T, appYAML string, args ...string) gateRun {
	t.Helper()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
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
	// Fake Docker never binds either port. Avoid opening local listeners.
	argv := append([]string{"gate-child", "-image", "app:ci", "-matrix", "none", "-port", "18443", "-inside-port", "18444"}, args...)
	cmd := exec.CommandContext(ctx, bin, argv...)
	cmd.Dir = app
	cmd.Env = append(os.Environ(), "PATH="+filepath.Join(fake, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"),
		"FAKE_DIR="+fake, "FAKE_RULES="+rules)
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("kitgate did not finish:\n%s", out)
	}
	_, rendered := os.Stat(filepath.Join(fake, "rendered"))
	r := gateRun{out: string(out), rendered: rendered == nil}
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
	if !r.rendered || appService(r.compose) == "" || r.code != 1 || !strings.Contains(r.out, "fake docker: compose up stops here") {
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

func TestMachineRendererInputs(t *testing.T) {
	if *scaffoldRef != declaration.VendoredSpec().Commit {
		t.Fatal("the default renderer revision differs from the vendored Machine specification")
	}
	names := strings.Fields(rendererInputs)
	if len(names) != 10 || names[7] != composeTool || names[8] != links || names[9] != rules {
		t.Fatal("expected seven renderer files followed by the Compose helper, link check and shared rules")
	}
	for _, name := range names[:7] {
		if filepath.Dir(name) != "docker" {
			t.Fatalf("unexpected Machine renderer path %q", name)
		}
	}
}

func TestKitgateIncompleteRenderer(t *testing.T) {
	refused := func(t *testing.T, want string, args ...string) {
		t.Helper()
		r := runKitgate(t, plainAppYAML, args...)
		if r.code != 1 || !strings.Contains(r.out, "route rendering failed before stack creation") ||
			!strings.Contains(r.out, want) || r.rendered || strings.Contains(r.dockerLog, " up ") || r.compose != "" {
			t.Fatalf("expected refusal before rendering for %s: %+v", want, r)
		}
	}
	for _, name := range strings.Fields(rendererInputs) {
		t.Run("absent/"+name, func(t *testing.T) {
			t.Setenv("KITGATE_TEST_MISSING", name)
			refused(t, "fetching "+name)
		})
		t.Run("changed/"+name, func(t *testing.T) {
			t.Setenv("KITGATE_TEST_CHANGED", name)
			t.Setenv("KITGATE_TEST_BODY", rendererFixture(name, defaultScaffoldRef)+"\n# older revision")
			refused(t, name+" differs from spec/machine.lock")
		})
	}
	for _, body := range []string{"", "invalid python syntax\n"} {
		t.Run("bad rules", func(t *testing.T) {
			t.Setenv("KITGATE_TEST_CHANGED", rules)
			t.Setenv("KITGATE_TEST_BODY", body)
			refused(t, rules+" differs from spec/machine.lock", "-scaffold-ref", defaultScaffoldRef)
		})
	}
	t.Run("missing hash", func(t *testing.T) {
		t.Setenv("KITGATE_TEST_UNLOCKED", rules)
		refused(t, rules+" differs from spec/machine.lock")
	})
	for _, helper := range []string{composeTool, links, rules} {
		t.Run("legacy override without "+helper, func(t *testing.T) {
			t.Setenv("KITGATE_TEST_MISSING", helper)
			needStack(t, runKitgate(t, plainAppYAML, "-scaffold-ref", legacyRenderer))
		})
		t.Run("override requiring "+helper, func(t *testing.T) {
			t.Setenv("KITGATE_TEST_MISSING", helper)
			refused(t, "fetching "+helper, "-scaffold-ref", allHelpers)
		})
	}
	t.Run("override with shared rules only", func(t *testing.T) {
		t.Setenv("KITGATE_TEST_MISSING", links)
		needStack(t, runKitgate(t, plainAppYAML, "-scaffold-ref", rulesOnlyRenderer))
	})
	t.Run("override before the Compose helper", func(t *testing.T) {
		t.Setenv("KITGATE_TEST_MISSING", composeTool)
		needStack(t, runKitgate(t, plainAppYAML, "-scaffold-ref", beforeCompose))
	})
	t.Run("override with all helpers", func(t *testing.T) {
		needStack(t, runKitgate(t, plainAppYAML, "-scaffold-ref", allHelpers))
	})
}

func TestKitgateRequiresMachineCommit(t *testing.T) {
	for _, ref := range []string{"", "main", legacyRenderer[:10], legacyRenderer + "^", legacyRenderer + "/../main"} {
		r := runKitgate(t, plainAppYAML, "-scaffold-ref", ref)
		if r.code != 1 || !strings.Contains(r.out, "-scaffold-ref requires a full Machine commit id") || r.rendered || r.compose != "" {
			t.Fatalf("expected refusal for %q: %+v", ref, r)
		}
	}
}
