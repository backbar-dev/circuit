package router

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/backbar-dev/circuit/access"
	"github.com/backbar-dev/circuit/gateway"
	"github.com/backbar-dev/circuit/internal/signedid"
	"github.com/backbar-dev/circuit/webhook"
)

var hookKey = []byte("0123456789abcdef0123456789abcdef")

// memReplay is an in-memory webhook.Replay for these tests.
type memReplay struct{ done map[string]bool }

func (m *memReplay) Claim(_ context.Context, id string, _ time.Duration) (webhook.Claim, error) {
	if m.done[id] {
		return webhook.Done, nil
	}
	return webhook.Claimed, nil
}
func (m *memReplay) Complete(_ context.Context, id string, _ time.Time) error {
	if m.done == nil {
		m.done = map[string]bool{}
	}
	m.done[id] = true
	return nil
}
func (m *memReplay) Release(context.Context, string) error { return nil }

var deliveries int

// signGitHub signs an empty delivery as GitHub would, with a fresh ID.
func signGitHub(r *http.Request) {
	deliveries++
	mac := hmac.New(sha256.New, hookKey)
	r.Header.Set("X-GitHub-Delivery", fmt.Sprint("d", deliveries))
	r.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
}

const origin = "https://app.example.org"

func newTestRouter() *Router {
	rt := New(Options{PublicOrigin: origin})
	echo := func(w http.ResponseWriter, r *http.Request) {
		id, ok := gateway.From(r.Context())
		if ok {
			w.Write([]byte("id:" + id.Email))
			return
		}
		// Proves a handler on an anonymous route sees no identity header.
		w.Write([]byte("anon:" + r.Header.Get(gateway.HeaderEmail) + r.Header.Get(gateway.HeaderRoles)))
	}
	rt.HandleFunc("GET /{$}", access.Public("landing page"), echo)
	rt.HandleFunc("POST /book", access.Public("booking form"), echo)
	rt.Handle("POST /hooks/github", access.Webhook("repository pushes"),
		webhook.Handler(webhook.NewGitHub(hookKey), &memReplay{}, webhook.Options{}, func(w http.ResponseWriter, r *http.Request, _ []byte) { echo(w, r) }))
	rt.HandleFunc("GET /home", access.Role("user"), echo)
	rt.HandleFunc("GET /orders/", access.UserOrNetwork(), echo)
	rt.HandleFunc("POST /orders/{id}", access.UserOrNetwork(), echo)
	rt.HandleFunc("GET /reviews/", access.Role("reviewer"), echo)
	rt.HandleFunc("GET /admin/", access.Role("admin"), echo)
	rt.HandleFunc("POST /admin/{id}/note", access.Role("admin"), echo)
	return rt
}

type ident struct{ email, roles string }

var (
	anon     = ident{}
	user     = ident{"u@example.net", "user"}
	reviewer = ident{"r@example.org", "reviewer"}
	admin    = ident{"a@elsewhere.org", "admin"}
	// A network reader and a card, as A3 sends them: a network reader with
	// no user, address or role, and a card as "card:" and its number in
	// Remote-User, with no address.
	network = ident{"", "network"}
	card    = ident{"card:Front desk", "user"}
)

// Site is the test router's site, with the roles its routes name.
var testSite = Site{Name: "events", Host: "bookings.{$DOMAIN}", Label: "Event bookings",
	Roles: []RoleDecl{{Name: "admin", Label: "Administrator"}, {Name: "reviewer", Label: "Reviewer"}}}

func do(rt http.Handler, method, path string, id ident, extra map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, nil)
	switch {
	case id == network:
		r.Header.Set(gateway.HeaderReader, gateway.ReaderNetwork)
	case strings.HasPrefix(id.email, "card:"):
		r.Header.Set(gateway.HeaderUser, id.email)
		r.Header.Set(gateway.HeaderRoles, id.roles)
		r.Header.Set(gateway.HeaderReader, gateway.ReaderCard)
	case id.roles != "":
		r.Header.Set(gateway.HeaderEmail, id.email)
		r.Header.Set(gateway.HeaderUser, id.email)
		r.Header.Set(gateway.HeaderRoles, id.roles)
		r.Header.Set(gateway.HeaderReader, gateway.ReaderPerson)
	}
	if method != "GET" {
		r.Header.Set("Origin", origin)
	}
	for k, v := range extra {
		r.Header.Set(k, v)
	}
	if strings.HasPrefix(path, "/hooks/") {
		signGitHub(r)
	}
	w := httptest.NewRecorder()
	rt.ServeHTTP(w, r)
	return w
}

func TestAccessMatrix(t *testing.T) {
	rt := newTestRouter()
	cases := []struct {
		method, path string
		who          ident
		want         int
	}{
		{"GET", "/home", anon, 401},
		{"GET", "/home", user, 200},
		{"GET", "/home", admin, 200},
		{"GET", "/home", reviewer, 200},
		{"GET", "/home", network, 403},
		{"GET", "/orders/", anon, 401},
		{"GET", "/orders/", network, 200},
		{"GET", "/orders/", user, 200},
		{"GET", "/orders/", reviewer, 200},
		{"POST", "/orders/4", network, 200},
		{"GET", "/orders/", card, 200},
		{"GET", "/home", card, 403},
		{"GET", "/admin/", card, 403},
		{"GET", "/reviews/3", reviewer, 200},
		{"GET", "/reviews/3", admin, 403},
		{"GET", "/reviews/3", user, 403},
		{"GET", "/admin/", admin, 200},
		{"GET", "/admin/", user, 403},
		{"GET", "/admin/", reviewer, 403},
		{"POST", "/admin/7/note", admin, 200},
		{"GET", "/", anon, 200},
		{"GET", "/healthz", anon, 200},
		{"GET", "/nowhere", admin, 404},
	}
	for _, c := range cases {
		w := do(rt, c.method, c.path, c.who, nil)
		if w.Code != c.want {
			t.Errorf("%s %s as %q: status %d, want %d", c.method, c.path, c.who.email, w.Code, c.want)
		}
	}
}

func TestUserOrNetworkCarriesUnnamedIdentity(t *testing.T) {
	rt := New(Options{PublicOrigin: origin})
	var got gateway.Identity
	var ok bool
	rt.HandleFunc("GET /orders/", access.UserOrNetwork(), func(w http.ResponseWriter, r *http.Request) {
		got, ok = gateway.From(r.Context())
	})
	if w := do(rt, "GET", "/orders/", network, nil); w.Code != 200 {
		t.Fatalf("network request: status %d", w.Code)
	}
	if !ok || got.Named() || got.Reader != gateway.ReaderNetwork || len(got.Roles) != 0 {
		t.Fatalf("handler saw %+v (ok %v), want a network reader, who names nobody and holds no role (A3)", got, ok)
	}
	if w := do(rt, "GET", "/orders/", network, nil); w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control %q: a gated response must not be cached", w.Header().Get("Cache-Control"))
	}
	// A cross-site write is refused on this level as on any gated level.
	if w := do(newTestRouter(), "POST", "/orders/4", network, map[string]string{"Origin": "https://evil.example.org"}); w.Code != 403 {
		t.Errorf("cross-site write as network: status %d, want 403", w.Code)
	}
}

func TestAnonymousRoutesNeverSeeIdentity(t *testing.T) {
	rt := newTestRouter()
	for _, p := range []struct{ method, path string }{{"GET", "/"}, {"POST", "/book"}, {"POST", "/hooks/github"}} {
		w := do(rt, p.method, p.path, admin, nil)
		if body := w.Body.String(); body != "anon:" {
			t.Errorf("%s %s: handler saw %q", p.method, p.path, body)
		}
	}
}

// Remote-Tenant and Remote-Team named a team before teams were removed from
// Backbar. A copy a client sends never reaches a public or webhook handler,
// even sent twice or in another case.
func TestPublicAndWebhookRoutesNeverSeeRemoteTeam(t *testing.T) {
	var seen []string
	rt := New(Options{PublicOrigin: origin})
	look := func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.URL.Path+"="+strings.Join(r.Header.Values(gateway.HeaderTenant), ",")+"|"+strings.Join(r.Header.Values(gateway.HeaderTeam), ","))
	}
	rt.HandleFunc("GET /{$}", access.Public("landing page"), look)
	rt.HandleFunc("POST /book", access.Public("booking form"), look)
	rt.Handle("POST /hooks/github", access.Webhook("repository pushes"),
		webhook.Handler(webhook.NewGitHub(hookKey), &memReplay{}, webhook.Options{}, func(w http.ResponseWriter, r *http.Request, _ []byte) { look(w, r) }))
	for _, p := range []struct{ method, path string }{{"GET", "/"}, {"POST", "/book"}, {"POST", "/hooks/github"}} {
		r := httptest.NewRequest(p.method, p.path, nil)
		r.Header.Add("Remote-Tenant", "team-a")
		r.Header.Add("remote-tenant", "team-b")
		r.Header.Add("Remote-Team", "team-a")
		r.Header.Add("remote-team", "team-b")
		if p.method != "GET" {
			r.Header.Set("Origin", origin)
		}
		if strings.HasPrefix(p.path, "/hooks/") {
			signGitHub(r)
		}
		w := httptest.NewRecorder()
		rt.ServeHTTP(w, r)
		if w.Code >= 400 {
			t.Fatalf("%s %s: %d", p.method, p.path, w.Code)
		}
	}
	if len(seen) != 3 {
		t.Fatalf("the handlers ran %d times, want 3: %v", len(seen), seen)
	}
	for _, s := range seen {
		if !strings.HasSuffix(s, "=|") {
			t.Errorf("a handler saw Remote-Tenant or Remote-Team: %s", s)
		}
	}
}

func TestRepeatedHeaderRefused(t *testing.T) {
	rt := newTestRouter()
	r := httptest.NewRequest("GET", "/home", nil)
	r.Header.Add(gateway.HeaderEmail, "u@example.net")
	r.Header.Add(gateway.HeaderRoles, "user")
	r.Header.Add(gateway.HeaderRoles, "admin")
	w := httptest.NewRecorder()
	rt.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("status %d, want 401", w.Code)
	}
}

func TestCrossSiteWrites(t *testing.T) {
	rt := newTestRouter()
	foreign := map[string]string{"Origin": "https://other.example.org"}
	if w := do(rt, "POST", "/admin/7/note", admin, foreign); w.Code != 403 {
		t.Errorf("gated write from a sibling: %d", w.Code)
	}
	if w := do(rt, "POST", "/book", anon, foreign); w.Code != 403 {
		t.Errorf("public write from a sibling: %d", w.Code)
	}
	if w := do(rt, "POST", "/hooks/github", anon, foreign); w.Code != 200 {
		t.Errorf("a webhook is exempt from the origin check: %d", w.Code)
	}
}

func TestGatedResponsesAreNotCached(t *testing.T) {
	rt := newTestRouter()
	w := do(rt, "GET", "/home", user, nil)
	if w.Header().Get("Cache-Control") != "no-store" || !strings.Contains(w.Header().Get("Vary"), "HX-Request") {
		t.Fatalf("headers %v", w.Header())
	}
	if w.Header().Get("Content-Security-Policy") == "" {
		t.Fatal("no CSP")
	}
}

func TestRegistrationMistakesPanic(t *testing.T) {
	mustPanic := func(name string, f func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Errorf("%s: expected a panic", name)
			}
		}()
		f()
	}
	h := func(http.ResponseWriter, *http.Request) {}
	mustPanic("zero level", func() { New(Options{PublicOrigin: origin}).HandleFunc("GET /x", access.Level{}, h) })
	mustPanic("two levels one path", func() {
		rt := New(Options{PublicOrigin: origin})
		rt.HandleFunc("GET /x", access.Role("user"), h)
		rt.HandleFunc("POST /x", access.Public("form"), h)
	})
	mustPanic("host in pattern", func() { New(Options{PublicOrigin: origin}).HandleFunc("GET example.org/x", access.Role("user"), h) })
	mustPanic("reserved dev path", func() { New(Options{PublicOrigin: origin}).HandleFunc("GET /dev/x", access.Role("user"), h) })
	mustPanic("no origin", func() { New(Options{}) })
}

func TestDevRouteAbsent(t *testing.T) {
	if w := do(newTestRouter(), "GET", "/dev/identity", anon, nil); w.Code != 404 {
		t.Fatalf("/dev/identity answered %d in a normal build", w.Code)
	}
}

func TestCaddySnippet(t *testing.T) {
	out, err := newTestRouter().Caddy(testSite)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"bookings.{$DOMAIN} {",
		"path /admin /admin/*",
		`# scaffold-app-label: "Event bookings"`,
		`# scaffold-roles: admin "Administrator" reviewer "Reviewer"`,
		`import role "events" "admin" events:8080`,
		`import role "events" "reviewer" events:8080`,
		`import role "events" "user" events:8080`,
		`import role_gate "events" "user"`,
		"import strip_public",
		"# scaffold-lint: open-path -- /: landing page",
		"# scaffold-lint: open-path -- /hooks/github: a signed webhook from repository pushes",
		"max_size 262144",
		"respond 404",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("snippet lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "strip_auth_cookie") {
		t.Error("public routes must use strip_public")
	}
	// Exact paths before prefixes, longer prefixes before shorter, and the
	// 404 catch-all last.
	idx := func(s string) int { return strings.Index(out, s) }
	if !(idx("path /home") < idx("path /admin /admin/*") && idx("path /admin /admin/*") < idx("respond 404")) {
		t.Errorf("blocks out of order:\n%s", out)
	}
	if err := checkComments(out); err != nil {
		t.Error(err)
	}
	if strings.Count(out, "{") != strings.Count(out, "}") {
		t.Error("unbalanced braces")
	}
}

// An app that backbar.yaml declares carries the same snippet, role
// markers included, as the same app declared in app.yaml: Machine's
// released route renderer reads the roles from the markers. The card
// markers are compared end to end in package declaration.
func TestCaddySnippetDeclared(t *testing.T) {
	legacy, err := newTestRouter().Caddy(testSite)
	if err != nil {
		t.Fatal(err)
	}
	site := testSite
	site.Declared = true
	out, err := newTestRouter().Caddy(site)
	if err != nil {
		t.Fatal(err)
	}
	if out != legacy {
		t.Errorf("a declared app's snippet differs:\n%s\nwant:\n%s", out, legacy)
	}
	if !strings.Contains(out, `# scaffold-roles: admin "Administrator" reviewer "Reviewer"`) {
		t.Errorf("a declared app's snippet lacks its scaffold-roles marker:\n%s", out)
	}
}

func TestCaddyRefusesAmbiguousPrefixes(t *testing.T) {
	rt := New(Options{PublicOrigin: origin})
	h := func(http.ResponseWriter, *http.Request) {}
	rt.HandleFunc("GET /p/{id}", access.Public("profile pages"), h)
	rt.HandleFunc("GET /p/{id}/edit", access.Role("user"), h)
	if _, err := rt.Caddy(Site{Name: "x", Host: "x.{$DOMAIN}"}); err == nil {
		t.Fatal("expected an error: Caddy cannot tell these two apart")
	}
}

func TestCaddyPaths(t *testing.T) {
	cases := map[string]string{
		"/{$}":             "/",
		"/faq":             "/faq",
		"/static/":         "/static /static/*",
		"/":                "/*",
		"/p/{id}":          "/p/*",
		"/p/{id}/edit":     "/p/*",
		"/files/{rest...}": "/files/*",
		"/a/b{x}":          "/a/*",
		"/x/{$}":           "/x/",
		"/x/y/{$}":         "/x/y/",
		"/x/{a}/{$}":       "/x/*",
		"/x/{a}/{b}/{$}":   "/x/*",
		"/x/y/{a}/z/{$}":   "/x/y/*",
		"/x/{a}/{rest...}": "/x/*",
		"/x/{a}/edit":      "/x/*",
	}
	for in, want := range cases {
		got, _, _ := caddyPaths(in)
		if strings.Join(got, " ") != want {
			t.Errorf("caddyPaths(%q) = %v, want %s", in, got, want)
		}
	}
}

// Clean-room round 5's monitor app registered /x/{a}/{b}/{$}, which v0.13.1
// wrote into the snippet as a literal path, braces and all, so Caddy never
// matched the real pages and the guard on them was the default's.
func TestCaddyWildcardsBeforeEnd(t *testing.T) {
	rt := New(Options{PublicOrigin: origin})
	h := func(http.ResponseWriter, *http.Request) {}
	rt.HandleFunc("GET /checks/{host}/{check}/{$}", access.Role("user"), h)
	rt.HandleFunc("GET /files/{rest...}", access.Role("user"), h)
	rt.HandleFunc("GET /about/{$}", access.Public("about the app"), h)
	out, err := rt.Caddy(Site{Name: "x", Host: "x.{$DOMAIN}"})
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(out, "\n") {
		if t2 := strings.TrimSpace(line); strings.HasPrefix(t2, "path ") || strings.Contains(t2, " path ") {
			if strings.ContainsAny(strings.SplitN(t2, "path", 2)[1], "{}") {
				t.Errorf("a path matcher holds a brace: %s", t2)
			}
		}
	}
	for _, want := range []string{"/checks/*", "/files/*", "/about/"} {
		if !strings.Contains(out, want) {
			t.Errorf("the snippet has no matcher %s:\n%s", want, out)
		}
	}
}

func TestCaddyMembersMarker(t *testing.T) {
	s := testSite
	s.MemberGroups = []string{"coordinators", "leads"}
	out, err := newTestRouter().Caddy(s)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "# scaffold-members: coordinators leads -- ") {
		t.Fatalf("no marker:\n%s", out)
	}
	plain, _ := newTestRouter().Caddy(testSite)
	if strings.Contains(plain, "scaffold-members") {
		t.Fatal("a marker without member groups")
	}
}

// Requests are served concurrently; run with -race.
func TestConcurrentRequests(t *testing.T) {
	rt := newTestRouter()
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			do(rt, "GET", "/home", user, nil)
		}()
	}
	wg.Wait()
	defer func() {
		if recover() == nil {
			t.Fatal("registering after serving must panic")
		}
	}()
	rt.HandleFunc("GET /late", access.Role("user"), func(http.ResponseWriter, *http.Request) {})
}

func TestWebhookRoutesMustVerify(t *testing.T) {
	rt := New(Options{PublicOrigin: origin})
	defer func() {
		if recover() == nil {
			t.Fatal("a webhook route with an unverified handler must panic")
		}
	}()
	rt.HandleFunc("POST /hooks/x", access.Webhook("x"), func(http.ResponseWriter, *http.Request) {})
}

func TestUnbuiltWebhookAnswers404(t *testing.T) {
	rt := New(Options{PublicOrigin: origin})
	var notBuilt *webhook.Endpoint
	rt.Handle("POST /hooks/x", access.Webhook("x"), notBuilt)
	r := httptest.NewRequest("POST", "/hooks/x", nil)
	w := httptest.NewRecorder()
	rt.ServeHTTP(w, r)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status %d", w.Code)
	}
}

func TestPublicOriginMustBeExact(t *testing.T) {
	for _, o := range []string{"https://app.example.org/app", "https://app.example.org/?x=1", "https://app.example.org/#f", "app.example.org"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%q accepted", o)
				}
			}()
			New(Options{PublicOrigin: o})
		}()
	}
	New(Options{PublicOrigin: "https://app.example.org/"})
}

func TestAllPublicSiteCarriesPublicMarker(t *testing.T) {
	rt := New(Options{PublicOrigin: origin})
	rt.HandleFunc("GET /{$}", access.Public("the landing page"), func(http.ResponseWriter, *http.Request) {})
	out, err := rt.Caddy(Site{Name: "x", Host: "x.{$DOMAIN}"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "# scaffold-lint: public -- container health check; the landing page\nx.{$DOMAIN} {") {
		t.Fatalf("no site-level public marker:\n%s", out)
	}
	if strings.Contains(out, "open-path") {
		t.Fatal("an all-public site needs no open-path markers")
	}
}

func TestCaddyCardRoles(t *testing.T) {
	site := Site{Name: "handbook", Host: "handbook.{$DOMAIN}", Label: "Handbook",
		Roles: []RoleDecl{{Name: "curator", Label: "Curator"}, {Name: "emergency", Label: "Emergency card", Card: true}}}
	rt := New(Options{PublicOrigin: origin})
	h := func(http.ResponseWriter, *http.Request) {}
	rt.HandleFunc("GET /c/", access.CardRole("emergency"), h)
	rt.HandleFunc("GET /votes", access.Role("user"), h)
	rt.HandleFunc("GET /curate/", access.Role("curator"), h)
	out, err := rt.Caddy(site)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`# scaffold-roles: curator "Curator" emergency "Emergency card"`,
		"# scaffold-card-roles: emergency",
		`import role "handbook" "emergency" handbook:8080`,
		"# GET /c/: card role emergency",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("snippet lacks %q:\n%s", want, out)
		}
	}

	ordinary := New(Options{PublicOrigin: origin})
	ordinary.HandleFunc("GET /x", access.Role("user"), h)
	ordinary.HandleFunc("GET /c/", access.Role("emergency"), h)
	if _, err := ordinary.Caddy(site); err == nil || !strings.Contains(err.Error(), "use access.CardRole") {
		t.Errorf("access.Role on a card role must be refused, got %v", err)
	}
	undeclared := New(Options{PublicOrigin: origin})
	undeclared.HandleFunc("GET /x", access.Role("user"), h)
	undeclared.HandleFunc("GET /c/", access.CardRole("curator"), h)
	if _, err := undeclared.Caddy(site); err == nil || !strings.Contains(err.Error(), "card: true") {
		t.Errorf("access.CardRole on an ordinary role must be refused, got %v", err)
	}
}

func TestCaddyCardPages(t *testing.T) {
	site := Site{Name: "handbook", Host: "handbook.{$DOMAIN}", Label: "Handbook",
		Roles: []RoleDecl{{Name: "emergency", Label: "Emergency card", Card: true}}}
	h := func(http.ResponseWriter, *http.Request) {}
	build := func() *Router {
		rt := New(Options{PublicOrigin: origin})
		rt.HandleFunc("GET /{$}", access.UserOrNetwork(), h)
		rt.HandleFunc("GET /c/{slug}", access.CardRole("emergency"), h)
		rt.HandleFunc("POST /votes", access.Role("user"), h)
		rt.HandleFunc("GET /about", access.Public("about the database"), h)
		return rt
	}
	site.CardPages = []CardPage{{"/", "Handbook home page"}, {"/c/fire-evacuation", "Fire evacuation"}}
	out, err := build().Caddy(site)
	if err != nil {
		t.Fatal(err)
	}
	if want := `# scaffold-card-pages: / "Handbook home page" /c/fire-evacuation "Fire evacuation"`; !strings.Contains(out, want) {
		t.Errorf("snippet lacks %q:\n%s", want, out)
	}
	for page, want := range map[string]string{
		"/votes":   "cannot open",
		"/about":   "cannot open",
		"/nowhere": "not a registered path",
		"/c/*":     "wildcards",
		"//c":      "segment",
		"/c/../x":  "segment",
		"/c/.":     "segment",
	} {
		site.CardPages = []CardPage{{page, "A page"}}
		if _, err := build().Caddy(site); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("card page %s: got %v, want an error containing %q", page, err, want)
		}
	}
	site.CardPages = []CardPage{{"/", "Home"}, {"/", "Home again"}}
	if _, err := build().Caddy(site); err == nil {
		t.Error("a card page listed twice was accepted")
	}
}

func TestCardRoleAccess(t *testing.T) {
	rt := New(Options{PublicOrigin: origin})
	rt.HandleFunc("GET /c/", access.CardRole("emergency"), func(http.ResponseWriter, *http.Request) {})
	rt.HandleFunc("GET /votes", access.Role("user"), func(http.ResponseWriter, *http.Request) {})
	emergency := ident{"card:ED trolley", "emergency"}
	for _, c := range []struct {
		path string
		who  ident
		want int
	}{
		{"/c/x", emergency, 200},
		{"/c/x", user, 200},
		{"/c/x", reviewer, 200},
		{"/c/x", network, 403}, // A3 admits a network reader only for user
		{"/c/x", card, 200},
		{"/c/x", anon, 401},
		{"/votes", emergency, 403},
		{"/votes", card, 403},
	} {
		if w := do(rt, "GET", c.path, c.who, nil); w.Code != c.want {
			t.Errorf("GET %s as %q %q: status %d, want %d", c.path, c.who.email, c.who.roles, w.Code, c.want)
		}
	}
}

func TestCaddyRoleDeclarations(t *testing.T) {
	undeclared := testSite
	undeclared.Roles = []RoleDecl{{Name: "admin", Label: "Administrator"}}
	if _, err := newTestRouter().Caddy(undeclared); err == nil || !strings.Contains(err.Error(), "reviewer") {
		t.Fatalf("a route needing an undeclared role: %v", err)
	}
	rt := New(Options{PublicOrigin: origin})
	rt.HandleFunc("GET /admin", access.Role("admin"), func(http.ResponseWriter, *http.Request) {})
	if _, err := rt.Caddy(Site{Name: "x", Host: "x.{$DOMAIN}", Roles: []RoleDecl{{Name: "admin", Label: "Administrator"}}}); err == nil {
		t.Fatal("a site with role routes but none for user must be refused, as the renderer refuses it")
	}
	for _, bad := range []RoleDecl{{Name: "user", Label: "User"}, {Name: "Admin", Label: "A"}, {Name: "admin", Label: ""}, {Name: "admin", Label: `say "hi"`}} {
		s := testSite
		s.Roles = append([]RoleDecl{bad}, testSite.Roles...)
		if _, err := newTestRouter().Caddy(s); err == nil {
			t.Errorf("declaration %+v accepted", bad)
		}
	}
}

// A request that carries the headers and signed claims that named a team
// before teams were removed is served exactly as one without them, in every
// assertion mode: the headers never reach the handler, gated or public, and
// the identity is the same. Malformed values change nothing either.
func TestTeamHeadersAndClaimsAreIgnored(t *testing.T) {
	k := signedid.Generate()
	type sent struct {
		code        int
		id          gateway.Identity
		hdr, public string
	}
	send := func(mode gateway.AssertionMode, claims string, headers ...string) sent {
		var v *gateway.Verifier
		if mode != gateway.AssertionOff {
			var err error
			v, err = gateway.NewVerifier(gateway.VerifierOptions{Mode: mode, App: "notes", Keys: gateway.KeySet{k.KID: k.Public()}})
			if err != nil {
				t.Fatal(err)
			}
		}
		rt := New(Options{PublicOrigin: origin, App: "notes", Assertion: v})
		var out sent
		rt.HandleFunc("GET /home", access.Role("user"), func(w http.ResponseWriter, r *http.Request) {
			out.id, _ = gateway.From(r.Context())
			out.hdr = strings.Join(append(r.Header.Values(gateway.HeaderTenant), r.Header.Values(gateway.HeaderTeam)...), ",")
		})
		rt.HandleFunc("GET /open", access.Public("a test page anyone may open"), func(w http.ResponseWriter, r *http.Request) {
			out.public = strings.Join(append(r.Header.Values(gateway.HeaderTenant), r.Header.Values(gateway.HeaderTeam)...), ",")
		})
		req := func(path string) *http.Request {
			r := httptest.NewRequest("GET", path, nil)
			r.Header.Set(gateway.HeaderEmail, "u@example.net")
			r.Header.Set(gateway.HeaderUser, "u@example.net")
			r.Header.Set(gateway.HeaderRoles, "user")
			r.Header.Set(gateway.HeaderReader, gateway.ReaderPerson)
			base, err := json.Marshal(signedid.NewClaims("notes", "u@example.net", "user", "person", time.Now()))
			if err != nil {
				t.Fatal(err)
			}
			body := append(base[:len(base)-1:len(base)-1], claims+"}"...)
			r.Header.Set(gateway.HeaderAssertion, k.MintRaw(`{"alg":"EdDSA","typ":"JWT","kid":"`+k.KID+`"}`, body))
			for _, h := range headers {
				r.Header.Add(gateway.HeaderTenant, h)
				r.Header.Add(gateway.HeaderTeam, h)
			}
			return r
		}
		w := httptest.NewRecorder()
		rt.ServeHTTP(w, req("/home"))
		out.code = w.Code
		rt.ServeHTTP(httptest.NewRecorder(), req("/open"))
		return out
	}
	for _, mode := range []gateway.AssertionMode{gateway.AssertionOff, gateway.AssertionWarn, gateway.AssertionEnforce} {
		want := send(mode, "")
		if want.code != 200 || want.id.Email != "u@example.net" {
			t.Fatalf("mode %v, plain request: %+v", mode, want)
		}
		for _, claims := range []string{"", `,"team":"ws-a"`, `,"tenant":"ws-a"`, `,"team":"ws-a","tenant":"ws-b"`, `,"team":"100"`, `,"team":"{http.reverse_proxy.header.Remote-Tenant}"`} {
			for _, h := range [][]string{nil, {"ws-a"}, {"100"}, {""}, {"ws-a", "ws-b"}} {
				got := send(mode, claims, h...)
				if got.code != want.code || !reflect.DeepEqual(got.id, want.id) || got.hdr != "" || got.public != "" {
					t.Errorf("mode %v, claims %q, headers %q: %+v; want %+v and no header", mode, claims, h, got, want)
				}
			}
		}
	}
}

// A server still configured for teams gets a router that refuses every
// gated request and a health probe that fails, so that a deploy keeps the
// previous release. Every removed setting counts, whatever its value.
func TestRemovedTeamSettingsAreRefused(t *testing.T) {
	get := func(rt *Router, path string) int {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set(gateway.HeaderEmail, "u@example.net")
		r.Header.Set(gateway.HeaderUser, "u@example.net")
		r.Header.Set(gateway.HeaderRoles, "user")
		r.Header.Set(gateway.HeaderReader, gateway.ReaderPerson)
		w := httptest.NewRecorder()
		rt.ServeHTTP(w, r)
		return w.Code
	}
	for _, name := range []string{"GATEWAY_SENDS_TEAM", "GATEWAY_SENDS_TENANT", "KIT_TEAM_TOKEN", "KIT_TENANT_TOKEN", "KIT_TEAM_MAX"} {
		for _, value := range []string{"true", "false"} {
			t.Run(name+"="+value, func(t *testing.T) {
				t.Setenv(name, value)
				rt := New(Options{PublicOrigin: origin, App: "notes"})
				called := false
				rt.HandleFunc("GET /home", access.Role("user"), func(w http.ResponseWriter, r *http.Request) { called = true })
				if got := get(rt, "/home"); got != http.StatusServiceUnavailable || called {
					t.Errorf("a gated route: %d, called %t; want 503 and not called", got, called)
				}
				if got := get(rt, "/healthz"); got != http.StatusServiceUnavailable {
					t.Errorf("/healthz: %d, want 503", got)
				}
			})
		}
	}
	rt := New(Options{PublicOrigin: origin, App: "notes"})
	called := false
	rt.HandleFunc("GET /home", access.Role("user"), func(w http.ResponseWriter, r *http.Request) { called = true })
	if got := get(rt, "/home"); got != http.StatusOK || !called {
		t.Errorf("no setting: %d, called %t; want 200", got, called)
	}
}

// An opening answers only its exact address as written, with no final
// slash (the repair of 16 December 2026). /admin/help/ falls to the folder
// around it and needs the folder's role, in the app and in the snippet:
// the opening's matcher is its exact path, and Caddy keeps a final slash
// when it cleans a path, so /admin/help/ matches only the folder's
// /admin/* matcher. Checked against Caddy 2.11.9, Machine's pinned proxy,
// on 16 December 2026: /admin/help/, /admin/HELP/, /admin/help%2F and
// /admin/./help/ reach the admin guard.
func TestOpeningAnswersOnlyItsExactAddress(t *testing.T) {
	rt := newTestRouter()
	rt.HandleFunc("GET /admin/help", access.Public("help for administrators"), func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("help"))
	})
	for _, c := range []struct {
		path string
		who  ident
		want int
		body string
	}{
		{"/admin/help", anon, 200, "help"},
		{"/admin/help/", anon, 401, ""},
		{"/admin/help/", user, 403, ""},
		{"/admin/help/", admin, 200, "id:a@elsewhere.org"},
		// Caddy's path matcher folds case and cleans the path, so the proxy
		// gives these spellings to the opening, with no identity. The app
		// answers the case forms with 404, and sends the others to the
		// opening's exact address.
		{"/ADMIN/help", anon, 404, ""},
		{"/Admin/Help", anon, 404, ""},
		{"/admin//help", anon, 307, ""},
		{"/admin/help/.", anon, 307, ""},
	} {
		w := do(rt, "GET", c.path, c.who, nil)
		if w.Code != c.want || c.body != "" && w.Body.String() != c.body {
			t.Errorf("GET %s as %q: %d %q, want %d %q", c.path, c.who.roles, w.Code, w.Body.String(), c.want, c.body)
		}
		if w.Code == 307 && w.Header().Get("Location") != "/admin/help" {
			t.Errorf("GET %s: redirected to %q, want /admin/help", c.path, w.Header().Get("Location"))
		}
	}
	out, err := rt.Caddy(testSite)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^\t@r\d+ path /admin/help$`).MatchString(out) || strings.Contains(out, "/admin/help/") {
		t.Errorf("the opening's matcher is not its exact address:\n%s", out)
	}
	if !strings.Contains(out, "path /admin /admin/*\n") {
		t.Errorf("the folder's matcher is missing:\n%s", out)
	}
}

// A route answers only its own methods: Caddy answers any other method at
// the route's address 405, and never hands it to another block (A3). A
// POST to a public address inside an admin folder never reaches the app
// through strip_public (the 16 December 2026 review, Medium 2), and a POST
// to a GET webhook is refused at the proxy. A guarded handle is left to
// its guard, so that a stranger meets the gateway first. Each handle keeps
// its one-line path
// matcher, and an open handle holds no guard, as Machine's renderer
// requires. Checked against Caddy 2.11.9, Machine's pinned proxy, and
// Machine's released renderer through kitgate.
func TestOpeningAnswersOnlyItsMethods(t *testing.T) {
	rt := New(Options{PublicOrigin: origin})
	h := func(http.ResponseWriter, *http.Request) {}
	rt.HandleFunc("GET /{$}", access.Role("user"), h)
	rt.HandleFunc("GET /admin/help", access.Public("help for administrators"), h)
	rt.HandleFunc("GET /admin/", access.Role("admin"), h)
	rt.HandleFunc("POST /admin/{id}", access.Role("admin"), h)
	rt.HandleFunc("/any", access.Public("every method"), h)
	rt.Handle("GET /hooks/verify", access.Webhook("a provider's GET check"),
		webhook.Handler(webhook.NewGitHub(hookKey), &memReplay{}, webhook.Options{}, func(http.ResponseWriter, *http.Request, []byte) {}))
	out, err := rt.Caddy(Site{Name: "x", Host: "x.{$DOMAIN}", Roles: []RoleDecl{{Name: "admin", Label: "Admin"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		// The opening: other methods are answered 405 before the proxy.
		"\t@r2 path /admin/help\n\thandle @r2 {\n\t\t# scaffold-lint: open-path -- /admin/help: help for administrators\n" +
			"\t\t@r2_other not method GET HEAD\n\t\theader @r2_other Allow \"GET, HEAD\"\n\t\trespond @r2_other 405\n" +
			"\t\treverse_proxy x:8080 {\n",
		// The webhook: a POST to a GET webhook is answered 405.
		"\t\t@r1_other not method GET HEAD\n\t\theader @r1_other Allow \"GET, HEAD\"\n\t\trespond @r1_other 405\n\t\trequest_body {\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the snippet lacks %q:\n%s", want, out)
		}
	}
	if i := strings.Index(out, "path /admin /admin/*\n"); i < 0 || strings.Contains(out[i:i+120], "not method") {
		t.Errorf("a guarded handle answers a wrong method before its guard:\n%s", out)
	}
	for _, block := range strings.Split(out, "\thandle ") {
		if strings.Contains(block, "open-path") && strings.Contains(block, "import role") {
			t.Errorf("an open handle holds a guard, which Machine's renderer refuses:\n%s", block)
		}
	}
	// A route that names no method answers every method.
	if i := strings.Index(out, "path /any\n"); i < 0 || strings.Contains(out[i:i+200], "not method") {
		t.Errorf("an opening for every method was limited:\n%s", out)
	}
	if regexp.MustCompile(`(?m)^\t@r\d+ \{`).MatchString(out) {
		t.Errorf("a handle's matcher is a block, which Machine's renderer refuses:\n%s", out)
	}
	if strings.Count(out, "{") != strings.Count(out, "}") {
		t.Error("unbalanced braces")
	}
}

// A card page is matched as any other route is (repair 6, as amended on
// 17 December 2026): an exact address keeps its exact matcher, and its
// slash and suffix forms go to whichever block holds them. An opening is
// matched by its exact spelling only, so with the final review's layout,
// a user card page inside an admin site, /ward/, /ward.json, /ward.x/y,
// /admin/team/ and /admin/team.json reach an admin block, where ServeMux
// would run the admin handler. Checked against Caddy 2.11.9, Machine's
// pinned proxy.
func TestCardPageOpeningKeepsItsExactMatcher(t *testing.T) {
	h := func(http.ResponseWriter, *http.Request) {}
	rt := New(Options{PublicOrigin: origin})
	rt.HandleFunc("GET /", access.Role("admin"), h)
	rt.HandleFunc("GET /ward", access.UserOrNetwork(), h)
	rt.HandleFunc("GET /admin/", access.Role("admin"), h)
	rt.HandleFunc("GET /admin/team", access.UserOrNetwork(), h)
	out, err := rt.Caddy(Site{Name: "app", Host: "app.{$DOMAIN}", Label: "App",
		Roles:     []RoleDecl{{Name: "admin", Label: "Admin"}},
		CardPages: []CardPage{{Path: "/ward", Label: "Ward"}, {Path: "/admin/team", Label: "Team"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`(?m)^\t@r\d+ path /ward$`,
		`(?m)^\t@r\d+ path /admin/team$`,
		`(?m)^\t@r\d+ path /admin /admin/\*$`,
		`(?m)^\t@r\d+ path /\*$`,
	} {
		if !regexp.MustCompile(want).MatchString(out) {
			t.Errorf("the snippet lacks %s:\n%s", want, out)
		}
	}
	if !strings.Contains(out, `# scaffold-card-pages: /ward "Ward" /admin/team "Team"`) {
		t.Errorf("the card pages marker changed:\n%s", out)
	}
}
