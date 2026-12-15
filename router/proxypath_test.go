package router_test

// The proxy keeps /_backbar for the sign-in service on every address (A3).
// The router refuses to register a route there and answers 404 for every
// request under it, in any case, whatever catch-all route the app
// registers, so a sign-out never reaches the app in the sign-in service's
// place.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/backbar-dev/circuit/access"
	"github.com/backbar-dev/circuit/router"
)

func TestTheRouterRefusesProxyPaths(t *testing.T) {
	for _, p := range []string{"/_backbar", "/_backbar/", "POST /_backbar/sign-out", "GET /_backbar/{rest...}", "/_BACKBAR/x"} {
		rt := router.New(router.Options{PublicOrigin: "https://plaindemo.example.org", App: "plaindemo", Log: quiet()})
		if !panics(func() {
			rt.HandleFunc(p, access.Role("user"), func(http.ResponseWriter, *http.Request) {})
		}) {
			t.Errorf("the router accepted %q", p)
		}
	}
	for _, p := range []string{"/backbar/", "/_backbarx", "/x/_backbar/"} {
		rt := router.New(router.Options{PublicOrigin: "https://plaindemo.example.org", App: "plaindemo", Log: quiet()})
		if panics(func() {
			rt.HandleFunc(p, access.Role("user"), func(http.ResponseWriter, *http.Request) {})
		}) {
			t.Errorf("the router refused %q, which is not under /_backbar/", p)
		}
	}
}

func TestNoAppRouteAnswersUnderTheProxyPath(t *testing.T) {
	rt := router.New(router.Options{PublicOrigin: "https://plaindemo.example.org", App: "plaindemo", Log: quiet(), MaxInFlight: -1})
	rt.HandleFunc("/", access.Public("reviewer catch-all"), func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "app answered")
	})
	for _, path := range []string{"/_backbar/sign-out", "/_BACKBAR/sign-out", "/_Backbar/start", "/_backbar"} {
		for _, method := range []string{"GET", "POST"} {
			r := httptest.NewRequest(method, path, strings.NewReader("a=b"))
			r.Header.Set("Origin", "https://plaindemo.example.org")
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			w := httptest.NewRecorder()
			rt.ServeHTTP(w, r)
			if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "app answered") {
				t.Errorf("%s %s: %d %q", method, path, w.Code, w.Body.String())
			}
		}
	}
}
