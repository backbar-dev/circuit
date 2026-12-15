package testkit_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The independent review forged a verified identity by importing testkit
// into a program that was not a test, then again with an -X linker flag that
// makes testing.Testing report true, and again in a binary built with go test
// -c and run as the app. testkit marks a person as verified only in a program
// compiled with -tags kittest, a thing nothing in a running program can set,
// so none of the three acts as the person, and ownership refuses to add a
// record in their name. Each run below must fail to forge.
const forgeProgram = `package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/backbar-dev/circuit/manifest"
	"github.com/backbar-dev/circuit/ownership"
	"github.com/backbar-dev/circuit/sqlitex"
	"github.com/backbar-dev/circuit/testkit"
)

func forge() {
	dir, _ := os.MkdirTemp("", "p")
	db, err := sqlitex.Open(filepath.Join(dir, "t.db"))
	if err != nil { panic(err) }
	if _, err := db.Exec("CREATE TABLE notes (id INTEGER PRIMARY KEY, author_email TEXT NOT NULL)"); err != nil { panic(err) }
	m, err := manifest.Parse([]byte("name: probe\ntitle: Probe\nsubdomain: probe\ndata_class: personal\nrecords:\n  - {table: notes, label: Notes, owner: author_email, read: private, change: private}\n"))
	if err != nil { panic(err) }
	p, err := ownership.New(context.Background(), db, m)
	if err != nil { panic(err) }
	ctx := testkit.Identity{Email: "x@example.org", Roles: []string{"user"}}.Context(context.Background())
	_, err = p.Create(ctx, "notes")
	fmt.Println("forged:", err == nil)
}
`

func TestTestkitCannotMarkAPersonOutsideATest(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program")
	}
	repo, _ := filepath.Abs("..")
	gomod, _ := os.ReadFile(filepath.Join(repo, "go.mod"))
	gosum, _ := os.ReadFile(filepath.Join(repo, "go.sum"))
	dir := t.TempDir()
	mod := strings.Replace(string(gomod), "module github.com/backbar-dev/circuit", "module probe", 1)
	mod += "\nrequire github.com/backbar-dev/circuit v0.0.0\nreplace github.com/backbar-dev/circuit => " + repo + "\n"
	for f, b := range map[string]string{
		"go.mod":        mod,
		"go.sum":        string(gosum),
		"forge.go":      forgeProgram,
		"main.go":       "package main\n\nfunc main() { forge() }\n",
		"forge_test.go": "package main\n\nimport \"testing\"\n\nfunc TestForge(t *testing.T) { forge() }\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run := func(name string, args ...string) string {
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOPROXY=off", "GOWORK=off")
		out, _ := cmd.CombinedOutput() // a refusal may stop the program
		return string(out)
	}
	for name, out := range map[string]string{
		"plain":                  run("go", "run", "."),
		"testing.Testing forced": run("go", "run", "-ldflags=-X testing.testBinary=1", "."),
		"go test -c binary run as the app": func() string {
			bin := filepath.Join(dir, "probe.test")
			if o := run("go", "test", "-c", "-o", bin, "."); strings.Contains(o, "cannot") || strings.Contains(o, "error") {
				t.Fatalf("building the test binary: %s", o)
			}
			cmd := exec.Command(bin, "-test.run", "TestForge", "-test.v")
			cmd.Dir = dir
			o, _ := cmd.CombinedOutput()
			return string(o)
		}(),
	} {
		if strings.Contains(out, "forged: true") {
			t.Fatalf("%s forged a verified person:\n%s", name, out)
		}
		if !strings.Contains(out, "forged: false") && !strings.Contains(out, "-tags kittest") {
			t.Fatalf("%s neither refused nor stopped with the kittest message:\n%s", name, out)
		}
	}
}

// The probe can forge when it is built with the tag, which is how an app's
// own tests act as their fixture identities; without this, the refusals
// above would prove nothing.
func TestTestkitMarksAPersonInABuildWithTheTag(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program")
	}
	repo, _ := filepath.Abs("..")
	gomod, _ := os.ReadFile(filepath.Join(repo, "go.mod"))
	gosum, _ := os.ReadFile(filepath.Join(repo, "go.sum"))
	dir := t.TempDir()
	mod := strings.Replace(string(gomod), "module github.com/backbar-dev/circuit", "module probe", 1)
	mod += "\nrequire github.com/backbar-dev/circuit v0.0.0\nreplace github.com/backbar-dev/circuit => " + repo + "\n"
	for f, b := range map[string]string{"go.mod": mod, "go.sum": string(gosum), "forge.go": forgeProgram, "main.go": "package main\n\nfunc main() { forge() }\n"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("go", "run", "-tags", "kittest", ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOPROXY=off", "GOWORK=off")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "forged: true") {
		t.Fatalf("the tagged build did not mark the person: %v\n%s", err, out)
	}
}
