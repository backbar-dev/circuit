package router_test

// The kit keeps every path under /_kit for itself. The router refuses to
// register one and answers 404 for every request under it, whatever
// catch-all route the app registers.

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/backbar-dev/circuit/access"
	"github.com/backbar-dev/circuit/router"
)

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func panics(f func()) (did bool) {
	defer func() {
		if recover() != nil {
			did = true
		}
	}()
	f()
	return false
}

// The router refuses at start-up any pattern under /_kit/, with or without
// a method, for every access level.
func TestTheRouterRefusesKitPaths(t *testing.T) {
	patterns := []string{
		"/_kit/", "/_kit/x/expire", "/_kit/x/usage", "POST /_kit/x/expire",
		"GET /_kit/{rest...}", "/_kit/{$}", "/_kit/x/",
	}
	for _, p := range patterns {
		rt := router.New(router.Options{PublicOrigin: "https://plaindemo.example.org", App: "plaindemo", Log: quiet()})
		if !panics(func() {
			rt.HandleFunc(p, access.Public("reviewer test"), func(http.ResponseWriter, *http.Request) {})
		}) {
			t.Errorf("the router accepted %q", p)
		}
		if !panics(func() {
			rt.HandleFunc(p, access.Role("user"), func(http.ResponseWriter, *http.Request) {})
		}) {
			t.Errorf("the router accepted %q at role user", p)
		}
	}
}

// Stricter: "/_kit" itself is refused too, since it is the same reserved
// name and a later ServeMux redirect could join the two. (Finding.)
func TestTheRouterRefusesTheBareKitPath(t *testing.T) {
	rt := router.New(router.Options{PublicOrigin: "https://plaindemo.example.org", App: "plaindemo", Log: quiet()})
	if !panics(func() {
		rt.HandleFunc("/_kit", access.Public("reviewer test"), func(http.ResponseWriter, *http.Request) {})
	}) {
		t.Error("the router accepted /_kit")
	}
}

// The reservation is exact: neighbouring paths an app may well use are
// still accepted, so existing apps keep starting.
func TestTheRouterStillAcceptsNeighbouringPaths(t *testing.T) {
	for _, p := range []string{"/kit/", "/_kitchen/", "/x/_kit/", "/_kits", "GET /k_it/", "/_KIT_NOTES/"} {
		rt := router.New(router.Options{PublicOrigin: "https://plaindemo.example.org", App: "plaindemo", Log: quiet()})
		if panics(func() {
			rt.HandleFunc(p, access.Public("reviewer test"), func(http.ResponseWriter, *http.Request) {})
		}) {
			t.Errorf("the router refused %q, which is not under /_kit/", p)
		}
	}
}

// A wildcard route registered by the app cannot answer under /_kit/ at run
// time. (Finding: refusing the literal prefix at registration does not
// cover "/{a}/x/expire" or a catch-all "/"; the router should answer
// 404 for every /_kit/ request before its mux.)
func TestNoAppRouteAnswersUnderKitAtRunTime(t *testing.T) {
	for _, pattern := range []string{"/", "/{a}/x/expire", "/{a}/{b...}", "POST /{a}/x/{op}"} {
		rt := router.New(router.Options{PublicOrigin: "https://plaindemo.example.org", App: "plaindemo", Log: quiet(), MaxInFlight: -1})
		rt.HandleFunc(pattern, access.Public("reviewer catch-all"), func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, "app answered")
		})
		for _, path := range []string{"/_kit/x/expire", "/_kit/x/usage", "/_kit/"} {
			r := httptest.NewRequest("POST", path, strings.NewReader("a=b"))
			r.Header.Set("Origin", "https://plaindemo.example.org")
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			w := httptest.NewRecorder()
			rt.ServeHTTP(w, r)
			if strings.Contains(w.Body.String(), "app answered") {
				t.Errorf("route %q answered %s", pattern, path)
			}
		}
	}
}

// Routes() and the Caddy snippet never list a /_kit/ path.
func TestRoutesNeverListKitPaths(t *testing.T) {
	rt := router.New(router.Options{PublicOrigin: "https://plaindemo.example.org", App: "plaindemo", Log: quiet()})
	for _, r := range rt.Routes() {
		if strings.HasPrefix(r.Path, "/_kit") {
			t.Errorf("Routes lists %s", r.Path)
		}
	}
	if strings.Contains(rt.Table(), "/_kit") {
		t.Error("the route table names /_kit")
	}
}
