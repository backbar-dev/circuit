package backbar

import (
	"encoding/json"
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
	rt.HandleFunc("POST /admin/requests/{id}/approve", access.Role("admin"), ok)
	rt.HandleFunc("GET /board", access.UserOrNetwork(), ok)
	rt.HandleFunc("GET /today", access.CardRole("oncall"), ok)
	rt.Handle("POST /hooks/mail", access.Webhook("delivery receipts"), signed{ok})
	return rt
}

const fixtureFile = `backbar: 1
name: requests
title: Equipment requests
site: { subdomain: requests, port: 8080, health: { path: /healthz, command: [CMD, /app, -healthcheck] } }
data: { class: personal }
roles:
  - { name: admin, label: Approver }
  - { name: oncall, label: On call, card: true }
routes:
  - { path: /, methods: [GET], who: public }
  - { path: /static/**, methods: [GET], who: public }
  - { path: /requests/**, methods: [GET, POST], who: user }
  - { path: /admin/requests/**, methods: [POST], who: admin }
  - { path: /board, methods: [GET], who: user, readers: [person, network] }
  - { path: /today, methods: [GET], who: oncall, card_page: "Today's list" }
  - { path: /hooks/mail, methods: [POST], who: webhook }
`

// parseFixture parses a fixture as Parse does. At stalePin, whose schema is
// revision 16's and requires card in a card page's readers, which revision
// 17 refuses, it skips the schema and runs the file check alone, so that
// the fixtures can be written as revision 17 has them.
func parseFixture(t *testing.T, b []byte) (*File, error) {
	t.Helper()
	if SchemaCommit != stalePin {
		return Parse(b)
	}
	doc, err := decodeYAML(b)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	f := &File{}
	if err := json.Unmarshal(raw, f); err != nil {
		return nil, err
	}
	for i := range f.Routes {
		if len(f.Routes[i].Readers) == 0 {
			f.Routes[i].Readers = []string{ReaderPerson}
		}
	}
	if probs := f.check(); len(probs) > 0 {
		return nil, &Error{probs}
	}
	return f, nil
}

func TestCheckRouterAgrees(t *testing.T) {
	f, err := parseFixture(t, []byte(fixtureFile))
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
		"a route the app lacks": {"methods: [GET, POST], who: user }", "methods: [GET, POST, OPTIONS], who: user }",
			"OPTIONS /requests/**: backbar.yaml declares it for user, and the app registers no such route"},
		"another who": {"/admin/requests/**, methods: [POST], who: admin", "/admin/requests/**, methods: [POST], who: user",
			"POST /admin/requests/**: backbar.yaml says who user"},
		"network readers": {"who: user, readers: [person, network] }", "who: user }",
			"GET /board: backbar.yaml says who user, readers [person]"},
	} {
		t.Run(name, func(t *testing.T) {
			src := strings.Replace(fixtureFile, c.from, c.to, 1)
			if src == fixtureFile {
				t.Fatal("the fixture did not change")
			}
			f, err := parseFixture(t, []byte(src))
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
	f, _ := parseFixture(t, []byte(fixtureFile))
	got, err := FromRouter(fixtureRouter().Routes(), f.CardPages())
	if err != nil {
		t.Fatal(err)
	}
	out := FormatRoutes(got)
	again, err := parseFixture(t, []byte(strings.SplitAfter(fixtureFile, "routes:\n")[0]+strings.TrimPrefix(out, "routes:\n")))
	if err != nil {
		t.Fatalf("the printed routes do not parse: %v\n%s", err, out)
	}
	if d := CompareRoutes(f.Routes, again.Routes); len(d) > 0 {
		t.Fatalf("%v\n%s", d, out)
	}
	if !strings.Contains(out, `card_page: "Today's list"`) || strings.Contains(out, "/healthz") || strings.Contains(out, "card]") {
		t.Fatalf("output:\n%s", out)
	}
	roles := FormatRoles(f, got)
	if !strings.Contains(roles, `{ name: oncall, label: "On call", card: true }`) || !strings.Contains(roles, `{ name: admin, label: "Approver" }`) {
		t.Fatalf("roles:\n%s", roles)
	}
}

func TestA3Pattern(t *testing.T) {
	for in, want := range map[string]string{
		"/":                         "/**",
		"/{$}":                      "/",
		"/static/":                  "/static/**",
		"/a/{id}":                   "/a/**",
		"/a/{id}/b/{rest...}":       "/a/**",
		"/a/{id}/edit":              "/a/**",
		"/{id}":                     "/**",
		"/a/{rest...}":              "/a/**",
		"/a/{$}":                    "/a",
		"/.well-known/security.txt": "/.well-known/security.txt",
	} {
		got, err := a3Pattern(in)
		if err != nil || got != want {
			t.Errorf("%s: got %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"/Admin", "/a/b@c", "/_backbar/x", "/_backbar/{id}", "/a/../b", "/a/{id}/Edit", "/a/x{id}"} {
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

// Two registrations that become one A3 pattern and method with different
// rules are refused: GET /a and GET /a/{$} are both /a in A3.
func TestFromRouterRefusesTwins(t *testing.T) {
	rt := router.New(router.Options{PublicOrigin: "https://x.example.org"})
	rt.HandleFunc("GET /a", access.Role("admin"), ok)
	rt.HandleFunc("GET /a/{$}", access.Public("the same page"), ok)
	_, err := FromRouter(rt.Routes(), nil)
	if err == nil || !strings.Contains(err.Error(), "both become GET /a in A3's form") {
		t.Fatalf("got %v", err)
	}
	// Twins with the same rule are one route.
	rt = router.New(router.Options{PublicOrigin: "https://x.example.org"})
	rt.HandleFunc("GET /a", access.Role("admin"), ok)
	rt.HandleFunc("GET /a/{$}", access.Role("admin"), ok)
	got, err := FromRouter(rt.Routes(), nil)
	if err != nil || len(got) != 1 || got[0].Path != "/a" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

// A CardRole route admits the card role's cards in the app, so the file
// marks the role card: true, and card is never written in readers
// (revision 17).
func TestCardRoleNeedsCardTrue(t *testing.T) {
	rt := router.New(router.Options{PublicOrigin: "https://x.example.org"})
	rt.HandleFunc("GET /list/{id}", access.CardRole("oncall"), ok)
	rt.HandleFunc("GET /today", access.CardRole("oncall"), ok)
	src := `backbar: 1
name: x
title: X
data: { class: none }
roles: [{ name: oncall, label: On call, card: true }]
routes:
  - { path: /list/**, methods: [GET], who: oncall }
  - { path: /today, methods: [GET], who: oncall, card_page: Today }
`
	f, err := parseFixture(t, []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckRouter(rt, f); err != nil {
		t.Fatal(err)
	}
	f.Roles[0].Card = false
	if err := CheckRouter(rt, f); err == nil || !strings.Contains(err.Error(), "role oncall: the app registers its routes with access.CardRole") {
		t.Fatalf("got %v", err)
	}
	plain := router.New(router.Options{PublicOrigin: "https://x.example.org"})
	plain.HandleFunc("GET /list/{id}", access.Role("oncall"), ok)
	plain.HandleFunc("GET /today", access.UserOrNetwork(), ok)
	f.Roles[0].Card = true
	if err := CheckRouter(plain, f); err == nil || !strings.Contains(err.Error(), "role oncall: backbar.yaml marks it card: true") {
		t.Fatalf("got %v", err)
	}
}

// A webhook is an address, so a webhook registered on a folder is refused.
func TestWebhookRegisteredOnAFolder(t *testing.T) {
	rt := router.New(router.Options{PublicOrigin: "https://x.example.org"})
	rt.Handle("POST /hooks/{sender}", access.Webhook("deliveries"), signed{ok})
	if _, err := FromRouter(rt.Routes(), nil); err == nil || !strings.Contains(err.Error(), "a webhook is an address") {
		t.Fatalf("got %v", err)
	}
}

// A {name} route is declared as its folder, and a declared GET /healthz
// agrees with the router's own when it is for public.
func TestFolderAndHealthDeclarations(t *testing.T) {
	rt := router.New(router.Options{PublicOrigin: "https://x.example.org"})
	rt.HandleFunc("GET /calendar/{file}", access.Public("calendar feeds"), ok)
	src := `backbar: 1
name: x
title: X
site: { subdomain: x, port: 8080, health: { command: [CMD, /app, -healthcheck] } }
data: { class: none }
routes:
  - { path: /calendar/**, methods: [GET], who: public }
  - { path: /healthz, methods: [GET], who: public }
`
	f, err := parseFixture(t, []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckRouter(rt, f); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ from, to, want string }{
		"the folder for another who": {"/calendar/**, methods: [GET], who: public", "/calendar/**, methods: [GET], who: user",
			"GET /calendar/**: backbar.yaml says who user"},
		"health for a role": {"/healthz, methods: [GET], who: public", "/healthz, methods: [GET], who: user",
			"GET /healthz: backbar.yaml says who user"},
		"health with POST": {"/healthz, methods: [GET], who: public", "/healthz, methods: [GET, POST], who: public",
			"POST /healthz: backbar.yaml declares it"},
	} {
		t.Run(name, func(t *testing.T) {
			f, err := parseFixture(t, []byte(strings.Replace(src, c.from, c.to, 1)))
			if err != nil {
				t.Fatal(err)
			}
			if err := CheckRouter(rt, f); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want %q", err, c.want)
			}
		})
	}
}

// The routes the code registers are held to A3's rules as a file is, so
// `circuit routes` reports them (revision 15) even before a file is
// written.
func TestFromRouterAppliesTheRules(t *testing.T) {
	refused := func(name, want string, reg func(*router.Router)) {
		t.Helper()
		rt := router.New(router.Options{PublicOrigin: "https://x.example.org"})
		reg(rt)
		_, err := FromRouter(rt.Routes(), nil)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", name, err, want)
		}
	}
	allowed := func(name string, reg func(*router.Router)) {
		t.Helper()
		rt := router.New(router.Options{PublicOrigin: "https://x.example.org"})
		reg(rt)
		if _, err := FromRouter(rt.Routes(), nil); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A role that changes inside a resource would need a wildcard, so it is
	// refused at build, naming the folder to register instead (B16).
	refused("approve inside requests", "POST /requests/ and POST /requests/{id}/approve both become POST /requests/** in A3's form, with different rules (who user and who admin), and a role may change only at a folder or an address (A3). Register the routes for who admin under a folder of their own instead, such as /admin/requests/, which A3 writes as /admin/requests/**.", func(rt *router.Router) {
		rt.HandleFunc("GET /requests/", access.Role("user"), ok)
		rt.HandleFunc("POST /requests/", access.Role("user"), ok)
		rt.HandleFunc("POST /requests/{id}/approve", access.Role("admin"), ok)
	})
	allowed("approve under a folder of its own", func(rt *router.Router) {
		rt.HandleFunc("GET /requests/", access.Role("user"), ok)
		rt.HandleFunc("POST /requests/", access.Role("user"), ok)
		rt.HandleFunc("POST /admin/requests/{id}/approve", access.Role("admin"), ok)
	})
	refused("a public page beside a user page", "who user or who public as addresses, or under folders of their own", func(rt *router.Router) {
		rt.HandleFunc("GET /j/{id}", access.Role("user"), ok)
		rt.HandleFunc("GET /j/{id}/shared", access.Public("shared journal entries"), ok)
	})
	// A {name} route becomes a folder, which may be stricter than the
	// folder around it, or an opening in it.
	allowed("claims inside the site", func(rt *router.Router) {
		rt.HandleFunc("GET /", access.Role("user"), ok)
		rt.HandleFunc("GET /admin/claim/{id}", access.Role("admin"), ok)
	})
	allowed("public pages inside the site", func(rt *router.Router) {
		rt.HandleFunc("GET /", access.Role("user"), ok)
		rt.HandleFunc("GET /j/{id}", access.Public("shared journal entries"), ok)
	})
	// Two nested folders neither of which admits everyone the other admits.
	refused("an editor folder inside an admin folder", "neither admits everyone the other admits", func(rt *router.Router) {
		rt.HandleFunc("GET /admin/", access.Role("admin"), ok)
		rt.HandleFunc("GET /admin/edit/{id}", access.Role("editor"), ok)
	})
	// A POST on a narrower route names a broader route's DELETE (F1).
	refused("F1", "/notes/** (who user) allows POST and admits more than /notes/** (who admin), and a POST can name that route's other methods (A3, rule 3)", func(rt *router.Router) {
		rt.HandleFunc("POST /notes/{id}", access.Role("user"), ok)
		rt.HandleFunc("DELETE /notes/", access.Role("admin"), ok)
	})
	refused("a POST inside a folder", "/notes/** (who user) allows POST and admits more than /** (who admin), and a POST can name that route's other methods (A3, rule 3)", func(rt *router.Router) {
		rt.HandleFunc("GET /", access.Role("admin"), ok)
		rt.HandleFunc("POST /notes/", access.Role("user"), ok)
	})
	// Names that differ only in a suffix share one rule (H2b, H2c).
	for name, second := range map[string]access.Level{"H2b": access.Role("admin"), "public suffix": access.Public("the open figures")} {
		refused(name, "/report and /report.json differ only in a suffix, so they must have the same who, readers and check (A3, rule 2)", func(rt *router.Router) {
			rt.HandleFunc("GET /report", access.Role("user"), ok)
			rt.HandleFunc("GET /report.json", second, ok)
		})
	}
	refused("H2c", "(A3, rule 2)", func(rt *router.Router) {
		rt.HandleFunc("POST /report", access.Role("user"), ok)
		rt.HandleFunc("DELETE /report.json", access.Role("admin"), ok)
	})
	allowed("the report pair with the same rule", func(rt *router.Router) {
		rt.HandleFunc("GET /report", access.Role("user"), ok)
		rt.HandleFunc("GET /report.json", access.Role("user"), ok)
	})
	allowed("a public /** beside a role /admin/**", func(rt *router.Router) {
		rt.HandleFunc("GET /", access.Public("the site"), ok)
		rt.HandleFunc("GET /admin/", access.Role("admin"), ok)
	})
}
