// target: internal/c1reviewer/plain (package plain_test)
//
// An app ignores every claim and header that named a team before teams
// were removed from Backbar: it never reads them and never refuses a
// request because of them. Its background jobs see the same context they
// did on main.
package plain_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/backbar-dev/circuit/access"
	"github.com/backbar-dev/circuit/gateway"
	"github.com/backbar-dev/circuit/internal/signedid"
	"github.com/backbar-dev/circuit/internal/verified"
	"github.com/backbar-dev/circuit/jobs"
	"github.com/backbar-dev/circuit/router"
	"github.com/backbar-dev/circuit/sqlitex"
)

const plainApp = "teamdemo"

// TestMain gives the router the proxy address that httptest.NewRequest gives
// every request, as the platform gives an app BACKBAR_PROXY_ADDRESS.
func TestMain(m *testing.M) {
	os.Setenv(gateway.EnvProxyAddress, "192.0.2.1")
	os.Exit(m.Run())
}

func plainRouter(t *testing.T, k signedid.Key) *router.Router {
	t.Helper()
	plainPolicy(t) // the plain manifest is loaded, as at start-up
	v, err := gateway.NewVerifier(gateway.VerifierOptions{Mode: gateway.AssertionEnforce, App: plainApp, Keys: gateway.KeySet{k.KID: k.Public()},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	rt := router.New(router.Options{PublicOrigin: "https://teamdemo.example.org", App: plainApp, Assertion: v})
	rt.HandleFunc("GET /mine", access.Role("user"), func(w http.ResponseWriter, r *http.Request) {
		id, _ := gateway.From(r.Context())
		_ = json.NewEncoder(w).Encode(map[string]any{"email": id.Email, "roles": id.Roles, "tenant": r.Header.Values(gateway.HeaderTenant), "team": r.Header.Values(gateway.HeaderTeam)})
	})
	return rt
}

func plainSigned(k signedid.Key, rawTeam string) *http.Request {
	c := signedid.NewClaims(plainApp, "ann@example.org", "user", "person", time.Now())
	b, _ := json.Marshal(c)
	if rawTeam != "" {
		b = append(b[:len(b)-1], []byte(`,"team":`+rawTeam+`}`)...)
	}
	r := httptest.NewRequest("GET", "/mine", nil)
	r.Header.Set(gateway.HeaderUser, "ann@example.org")
	r.Header.Set(gateway.HeaderEmail, "ann@example.org")
	r.Header.Set(gateway.HeaderRoles, "user")
	r.Header.Set(gateway.HeaderAssertion, k.MintRaw(`{"alg":"EdDSA","typ":"JWT","kid":"`+k.KID+`"}`, b))
	return r
}

func TestPlainAppIgnoresTeamClaimsAndHeaders(t *testing.T) {
	k := signedid.Generate()
	rt := plainRouter(t, k)
	for _, c := range []struct {
		name   string
		claim  string
		header []string
	}{
		{"no claim, no header", "", nil},
		{"valid claim", `"alpha"`, nil},
		{"malformed claim (number)", `5`, nil},
		{"malformed claim (upper case)", `"ALPHA"`, nil},
		{"malformed claim (null)", `null`, nil},
		{"claim with a differing header", `"alpha"`, []string{"beta"}},
		{"header only", "", []string{"beta"}},
		{"repeated header", "", []string{"alpha", "beta"}},
	} {
		r := plainSigned(k, c.claim)
		for _, h := range c.header {
			r.Header.Add(gateway.HeaderTenant, h)
			r.Header.Add(gateway.HeaderTeam, h)
		}
		w := httptest.NewRecorder()
		rt.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Errorf("%s: %d; a plain app must not refuse a request over a team", c.name, w.Code)
			continue
		}
		if got := strings.TrimSpace(w.Body.String()); got != `{"email":"ann@example.org","roles":["user"],"team":null,"tenant":null}` {
			t.Errorf("%s: the app saw %s", c.name, got)
		}
	}
}

// On main the runner attaches no identity to a job's context. A plain app's
// jobs must see the same: gateway.From answers false, whether or not the
// enqueuing request carried an identity.
func TestPlainJobsSeeNoIdentity(t *testing.T) {
	db, err := sqlitex.Open(filepath.Join(t.TempDir(), "q.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	q, err := jobs.New(context.Background(), db, jobs.Options{Poll: 5 * time.Millisecond, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	got := map[string]bool{}
	q.Handle("work", func(ctx context.Context, j jobs.Job) error {
		_, ok := gateway.From(ctx)
		mu.Lock()
		got[string(j.Payload)] = ok
		mu.Unlock()
		return nil
	})
	for p, ctx := range map[string]context.Context{
		"none":   context.Background(),
		"person": verified.MarkPerson(gateway.WithIdentity(context.Background(), gateway.Identity{Email: "ann@example.org", Roles: []string{"user"}}), "ann@example.org", "", []string{"user"}),
	} {
		if _, _, err := q.Enqueue(ctx, "work", []byte(p)); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = q.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the jobs did not run")
		}
		time.Sleep(5 * time.Millisecond)
	}
	for p, ok := range got {
		if ok {
			t.Errorf("job %q: the runner attached an identity in a plain app", p)
		}
	}
}
