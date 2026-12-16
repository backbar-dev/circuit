package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const table = `GET    /{$}                                     public (the landing page)
GET    /board                                   role user or network
GET    /healthz                                 public (container health check)
GET    /notices/                                role user
POST   /review/{id}/approve                     role editor
`

func TestRoutesPrintsA3(t *testing.T) {
	var out, errb bytes.Buffer
	code := run([]string{"routes", "-table", "-", "testdata/app"}, strings.NewReader(table), &out, &errb)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	want := `roles:
  - { name: editor, label: "Editor" }
routes:
  - { path: /, methods: [GET], who: public }
  - { path: /board, methods: [GET], who: user, readers: [person, network] }
  - { path: /notices/**, methods: [GET], who: user }
  - { path: /review/**, methods: [POST], who: editor }
`
	if out.String() != want {
		t.Fatalf("got\n%s\nwant\n%s", out.String(), want)
	}
}

// The check runs the fixture app's own -routes, as an author's checkout
// does, and agrees with its backbar.yaml.
func TestRoutesCheckRunsTheServer(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the fixture app")
	}
	var out, errb bytes.Buffer
	if code := run([]string{"routes", "-check", "testdata/app"}, nil, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
}

func TestRoutesCheckFailsOnADifference(t *testing.T) {
	dir := t.TempDir()
	b, err := os.ReadFile("testdata/app/backbar.yaml")
	if err != nil {
		t.Fatal(err)
	}
	b = bytes.Replace(b, []byte("who: editor"), []byte("who: user"), 1)
	if err := os.WriteFile(filepath.Join(dir, "backbar.yaml"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	code := run([]string{"routes", "-check", "-table", "-", dir}, strings.NewReader(table), &out, &errb)
	if code != 1 || !strings.Contains(errb.String(), "POST /review/**: backbar.yaml says who user") {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
}

func TestUsage(t *testing.T) {
	var out, errb bytes.Buffer
	for _, args := range [][]string{nil, {"nope"}, {"routes", "-check", "-table", "-", t.TempDir()}} {
		if code := run(args, strings.NewReader(table), &out, &errb); code != 2 {
			t.Errorf("%v: exit %d", args, code)
		}
	}
	if _, err := ParseTable([]byte("GET /x role nobody here\n")); err == nil {
		t.Error("a level that does not parse was accepted")
	}
}

// The review's cases/both: a root that holds both backbar.yaml and app.yaml
// is refused, with -check and without it.
func TestRoutesRefusesBothDeclarations(t *testing.T) {
	dir := t.TempDir()
	src, err := os.ReadFile("testdata/app/backbar.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "backbar.yaml"), src, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app.yaml"), []byte("name: notices\ntitle: Notices\nsubdomain: notices\ndata_class: none\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"routes", "-check", "-table", "-", dir}, {"routes", "-table", "-", dir}} {
		var out, errb bytes.Buffer
		code := run(args, strings.NewReader(table), &out, &errb)
		if code != 2 || !strings.Contains(errb.String(), "both backbar.yaml and app.yaml") {
			t.Errorf("%v: exit %d: %s%s", args, code, out.String(), errb.String())
		}
	}
}
