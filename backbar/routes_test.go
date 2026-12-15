package backbar

import (
	"net/http"
	"strings"
	"testing"

	"github.com/backbar-dev/circuit/access"
	"github.com/backbar-dev/circuit/router"
)

type signed struct{ http.HandlerFunc }

func (signed) VerifiesSignatures() {}

func ok(w http.ResponseWriter, r *http.Request) {}

func fixtureRouter() *router.Router {
	rt := router.New(router.Options{PublicOrigin: "https://requests.example.org"})
	rt.HandleFunc("GET /{$}", access.Public("the landing page"), ok)
	rt.HandleFunc("GET /static/", access.Public("stylesheets"), ok)
	rt.HandleFunc("GET /requests/", access.Role("user"), ok)
	rt.HandleFunc("POST /requests/", access.Role("user"), ok)
	rt.HandleFunc("POST /requests/{id}/approve", access.Role("admin"), ok)
	rt.HandleFunc("GET /board", access.UserOrNetwork(), ok)
	rt.HandleFunc("GET /today", access.CardRole("oncall"), ok)
	rt.Handle("POST /hooks/mail", access.Webhook("delivery receipts"), signed{ok})
	return rt
}

const fixtureFile = `backbar: 1
name: requests
title: Equipment requests
site: { subdomain: requests, port: 8080, health: { path: /healthz } }
data: { class: personal }
roles:
  - { name: admin, label: Approver }
  - { name: oncall, label: On call, card: true }
routes:
  - { path: /, methods: [GET], who: public }
  - { path: /static/**, methods: [GET], who: public }
  - { path: /requests/**, methods: [GET, POST], who: user }
  - { path: /requests/*/approve, methods: [POST], who: admin }
  - { path: /board, methods: [GET], who: user, readers: [person, network] }
  - { path: /today, methods: [GET], who: oncall, readers: [person, card], card_page: "Today's list" }
  - { path: /hooks/mail, methods: [POST], who: webhook }
`

func TestCheckRouterAgrees(t *testing.T) {
	f, err := Parse([]byte(fixtureFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckRouter(fixtureRouter(), f); err != nil {
		t.Fatal(err)
	}
}

// The test an app runs fails when the code and the file differ, in either
// direction.
func TestCheckRouterFailsOnADifference(t *testing.T) {
	for name, c := range map[string]struct{ from, to, want string }{
		"a route the file lacks": {"  - { path: /hooks/mail, methods: [POST], who: webhook }\n", "",
			"POST /hooks/mail: the app registers it for webhook, and backbar.yaml does not declare it"},
		"a route the app lacks": {"methods: [GET, POST], who: user }", "methods: [GET, POST, DELETE], who: user }",
			"DELETE /requests/**: backbar.yaml declares it for user, and the app registers no such route"},
		"another who": {"/requests/*/approve, methods: [POST], who: admin", "/requests/*/approve, methods: [POST], who: user",
			"POST /requests/*/approve: backbar.yaml says who user"},
		"network readers": {"who: user, readers: [person, network] }", "who: user }",
			"GET /board: backbar.yaml says who user, readers [person]"},
	} {
		t.Run(name, func(t *testing.T) {
			src := strings.Replace(fixtureFile, c.from, c.to, 1)
			if src == fixtureFile {
				t.Fatal("the fixture did not change")
			}
			f, err := Parse([]byte(src))
			if err != nil {
				t.Fatal(err)
			}
			err = CheckRouter(fixtureRouter(), f)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want a line containing %q", err, c.want)
			}
		})
	}
}

func TestFromRouterRoundTrips(t *testing.T) {
	f, _ := Parse([]byte(fixtureFile))
	got, err := FromRouter(fixtureRouter().Routes(), f.CardPages())
	if err != nil {
		t.Fatal(err)
	}
	out := FormatRoutes(got)
	again, err := Parse([]byte(strings.SplitAfter(fixtureFile, "routes:\n")[0] + strings.TrimPrefix(out, "routes:\n")))
	if err != nil {
		t.Fatalf("the printed routes do not parse: %v\n%s", err, out)
	}
	if d := CompareRoutes(f.Routes, again.Routes); len(d) > 0 {
		t.Fatalf("%v\n%s", d, out)
	}
	if !strings.Contains(out, `card_page: "Today's list"`) || strings.Contains(out, "/healthz") {
		t.Fatalf("output:\n%s", out)
	}
}

func TestA3Pattern(t *testing.T) {
	for in, want := range map[string]string{
		"/":                         "/**",
		"/{$}":                      "/",
		"/static/":                  "/static/**",
		"/a/{id}":                   "/a/*",
		"/a/{id}/b/{rest...}":       "/a/*/b/**",
		"/a/{$}":                    "/a",
		"/.well-known/security.txt": "/.well-known/security.txt",
	} {
		got, err := a3Pattern(in)
		if err != nil || got != want {
			t.Errorf("%s: got %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"/Admin", "/a/b@c", "/_backbar/x", "/a/../b"} {
		if got, err := a3Pattern(in); err == nil {
			t.Errorf("%s: accepted as %s", in, got)
		}
	}
}

func TestFromRouterRefusals(t *testing.T) {
	for name, reg := range map[string]func(*router.Router){
		"HEAD alone":                  func(rt *router.Router) { rt.HandleFunc("HEAD /x", access.Role("user"), ok) },
		"card page on a person route": func(rt *router.Router) { rt.HandleFunc("GET /today", access.Role("user"), ok) },
	} {
		rt := router.New(router.Options{PublicOrigin: "https://x.example.org"})
		reg(rt)
		if _, err := FromRouter(rt.Routes(), map[string]string{"/today": "Today"}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	rt := router.New(router.Options{PublicOrigin: "https://x.example.org"})
	rt.Handle("/any", access.Role("user"), http.HandlerFunc(ok))
	got, err := FromRouter(rt.Routes(), nil)
	if err != nil || len(got) != 1 || len(got[0].Methods) != 6 {
		t.Fatalf("a route without a method: %+v, %v", got, err)
	}
}
