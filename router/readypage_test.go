package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/backbar-dev/circuit/access"
	"github.com/backbar-dev/circuit/gateway"
	"github.com/backbar-dev/circuit/internal/signedid"
	"github.com/backbar-dev/circuit/internal/verified"
)

func TestReadyPageReadsTheRouteAsASignedInReader(t *testing.T) {
	rt := New(Options{PublicOrigin: origin})
	var id gateway.Identity
	var pattern, value, query, person string
	rt.HandleFunc("GET /admin/{id}", access.Role("admin"), func(w http.ResponseWriter, r *http.Request) {
		id, _ = gateway.From(r.Context())
		person, _, _, _ = verified.Person(r.Context())
		pattern, value, query = r.Pattern, r.PathValue("id"), r.URL.Query().Get("q")
		if w.Header().Get("Content-Security-Policy") == "" || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("the page lacks the route's headers: %v", w.Header())
		}
		w.WriteHeader(http.StatusEarlyHints)
		w.WriteHeader(http.StatusNoContent)
	})
	if err := rt.ReadyPage("/admin/7?q=x")(context.Background()); err != nil {
		t.Fatal(err)
	}
	if id.Email != readyReader || person != readyReader || !id.HasRole("admin") || id.Dev {
		t.Errorf("identity %+v, verified person %q", id, person)
	}
	if pattern != "GET /admin/{id}" || value != "7" || query != "x" {
		t.Errorf("pattern %q, id %q, q %q", pattern, value, query)
	}
}

func TestReadyPageAcceptsOnlyA2xx(t *testing.T) {
	for status, want := range map[int]bool{200: true, 204: true, 301: false, 303: false, 304: false, 401: false, 403: false, 404: false, 500: false, 503: false} {
		rt := New(Options{PublicOrigin: origin})
		rt.HandleFunc("GET /notes", access.Role("user"), func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) })
		if err := rt.ReadyPage("/notes")(context.Background()); (err == nil) != want {
			t.Errorf("%d: %v", status, err)
		}
	}
}

// shortened returns the check of a page with the times a test can wait for.
func shortened(h http.HandlerFunc, timeout, retry time.Duration) *readyPage {
	return &readyPage{page: h, path: "/notes", timeout: timeout, retry: retry,
		request: func(ctx context.Context) *http.Request {
			return httptest.NewRequest("GET", "/notes", nil).WithContext(ctx)
		}}
}

func TestReadyPageTimesOutAndNeverStartsASecondAttemptBesideAStuckOne(t *testing.T) {
	var opened atomic.Int32
	release := make(chan struct{})
	p := shortened(func(http.ResponseWriter, *http.Request) { opened.Add(1); <-release }, 20*time.Millisecond, 0)
	for i := 0; i < 5; i++ {
		if err := p.check(context.Background()); err == nil || !strings.Contains(err.Error(), "did not answer") {
			t.Fatalf("a page that never answers: %v", err)
		}
	}
	if n := opened.Load(); n != 1 {
		t.Errorf("the page was opened %d times while the first attempt was still running", n)
	}
	close(release)
	for end := time.Now().Add(5 * time.Second); p.check(context.Background()) != nil; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the page answers now, but the check never passed")
		}
	}
}

// An attempt sends its result and then ends its context. When both have
// happened before the caller looks, the result must win every time.
func TestReadyPageNeverMistakesAFinishedAttemptForATimeout(t *testing.T) {
	p := shortened(nil, time.Second, 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for i := 0; i < 1000; i++ {
		done := make(chan error, 1)
		done <- nil
		if err := p.wait(ctx, done); err != nil {
			t.Fatalf("attempt %d had finished: %v", i, err)
		}
	}
}

func TestReadyPageRetriesAtABoundedRateAndKeepsAPass(t *testing.T) {
	var opened, broken atomic.Int32
	broken.Store(1)
	p := shortened(func(w http.ResponseWriter, r *http.Request) {
		opened.Add(1)
		if broken.Load() == 1 {
			w.WriteHeader(500)
		}
	}, time.Second, time.Hour)
	// A caller who has gone away does not cut the attempt short.
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	for i := 0; i < 20; i++ {
		if p.check(gone) == nil {
			t.Fatal("a page that answers 500 passed")
		}
	}
	if n := opened.Load(); n != 1 {
		t.Errorf("20 probes within the wait opened the page %d times, want 1", n)
	}
	broken.Store(0)
	p.next = time.Time{}
	if err := p.check(gone); err != nil {
		t.Fatal(err)
	}
	broken.Store(1)
	p.next = time.Time{}
	if err := p.check(gone); err != nil || opened.Load() != 2 {
		t.Errorf("a page that broke after passing: %v, opened %d times, want 2", err, opened.Load())
	}
}

func TestReadyPageRefusesAPathItCannotCheck(t *testing.T) {
	rt := New(Options{PublicOrigin: origin})
	none := func(http.ResponseWriter, *http.Request) {}
	rt.HandleFunc("GET /{$}", access.Public("home"), none)
	rt.HandleFunc("POST /notes", access.Role("user"), none)
	rt.HandleFunc("GET /night", access.CardRole("night"), none)
	for _, path := range []string{"", "notes", "https://app.example.org/notes", "/", "/healthz", "/notes", "/night", "/missing"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("ReadyPage(%q) did not panic", path)
				}
			}()
			rt.ReadyPage(path)
		}()
	}
}

// Nothing a request carries makes it the check's: not the reader's address,
// not the probe's path, and not coming from this machine. A request the
// gateway did not sign is refused, and one it did sign is an ordinary one.
func TestNoOutsideRequestTakesTheReadyReadersPlace(t *testing.T) {
	k, stranger := signedid.Generate(), signedid.Generate()
	v, err := gateway.NewVerifier(gateway.VerifierOptions{Mode: gateway.AssertionEnforce, App: "notes", Keys: gateway.KeySet{k.KID: k.Public()}})
	if err != nil {
		t.Fatal(err)
	}
	rt := New(Options{PublicOrigin: origin, App: "notes", Assertion: v, ProxyAddress: "192.0.2.1"})
	var reached, special int
	rt.HandleFunc("GET /notes", access.Role("user"), func(w http.ResponseWriter, r *http.Request) {
		reached++
		if verified.ReadOnly(r.Context()) {
			special++
		}
	})
	check := rt.ReadyPage("/notes")
	mint := func(k signedid.Key, sub string) string {
		return k.Mint(signedid.NewClaims("notes", sub, "user", "person", time.Now()))
	}
	try := func(when string) {
		t.Helper()
		for _, c := range []struct{ name, remote, sub, tok string }{
			{"no headers", "192.0.2.1:1", "", ""},
			{"the reader's address, no signature, from the proxy", "192.0.2.1:1", readyReader, ""},
			{"the reader's address, no signature, from this machine", "127.0.0.1:0", readyReader, ""},
			{"the reader's address, a stranger's signature", "192.0.2.1:1", readyReader, mint(stranger, readyReader)},
			{"the reader's address over another person's signature", "192.0.2.1:1", readyReader, mint(k, "ann@example.org")},
		} {
			r := httptest.NewRequest("GET", "/notes", nil)
			if c.sub != "" {
				r = signedRequest("/notes", c.sub, "user", c.tok)
			}
			r.RemoteAddr = c.remote
			r.Header.Set("User-Agent", "ready-check")
			w := httptest.NewRecorder()
			rt.ServeHTTP(w, r)
			if w.Code != http.StatusUnauthorized {
				t.Errorf("%s, %s: %d, want 401", when, c.name, w.Code)
			}
		}
	}
	try("before the check")
	if reached != 0 {
		t.Fatalf("%d outside requests reached the page", reached)
	}
	if err := check(context.Background()); err != nil || reached != 1 || special != 1 {
		t.Fatalf("the check itself: %v, reached %d, marked %d", err, reached, special)
	}
	try("after the check")
	if reached != 1 {
		t.Fatalf("%d outside requests reached the page after the check", reached-1)
	}
	w := httptest.NewRecorder()
	rt.ServeHTTP(w, signedRequest("/notes", readyReader, "user", mint(k, readyReader)))
	if w.Code != 200 || special != 1 {
		t.Errorf("a request the gateway signed for the address: %d, treated as the check's: %t", w.Code, special != 1)
	}
}
