package router

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/backbar-dev/circuit/access"
	"github.com/backbar-dev/circuit/gateway"
)

// TestMain gives the tests the proxy address that httptest.NewRequest gives
// every request, as the platform gives an app BACKBAR_PROXY_ADDRESS.
func TestMain(m *testing.M) {
	os.Setenv(gateway.EnvProxyAddress, "192.0.2.1")
	os.Exit(m.Run())
}

// proxyRouter returns a router with one gated route, "/home", and the
// proxy address given in Options (empty reads the environment).
func proxyRouter(proxy string) *Router {
	rt := New(Options{PublicOrigin: origin, ProxyAddress: proxy, MaxInFlight: -1})
	rt.HandleFunc("GET /home", access.Role("user"), func(w http.ResponseWriter, r *http.Request) {
		id, _ := gateway.From(r.Context())
		_, _ = w.Write([]byte(id.Email))
	})
	return rt
}

func fromAddr(rt *Router, remote string, extra map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "/home", nil)
	r.RemoteAddr = remote
	r.Header.Set(gateway.HeaderUser, "u@example.net")
	r.Header.Set(gateway.HeaderEmail, "u@example.net")
	r.Header.Set(gateway.HeaderRoles, "user")
	r.Header.Set("Remote-Reader", "someone")
	for k, v := range extra {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	rt.ServeHTTP(w, r)
	return w
}

func TestIdentityHeadersAreBelievedOnlyFromTheProxy(t *testing.T) {
	rt := proxyRouter("10.232.1.2")
	for _, c := range []struct {
		name, remote string
		extra        map[string]string
		want         int
	}{
		{"another address, all four headers", "10.232.1.9:5000", nil, 401},
		{"the proxy", "10.232.1.2:5000", nil, 200},
		{"the proxy, IPv4-mapped IPv6", "[::ffff:10.232.1.2]:5000", nil, 200},
		{"another address claiming the proxy in X-Forwarded-For", "10.232.1.9:5000", map[string]string{"X-Forwarded-For": "10.232.1.2"}, 401},
		{"another address claiming the proxy in Forwarded and X-Real-IP", "10.232.1.9:5000", map[string]string{"Forwarded": "for=10.232.1.2", "X-Real-IP": "10.232.1.2"}, 401},
		{"no address at all", "", nil, 401},
	} {
		if got := fromAddr(rt, c.remote, c.extra).Code; got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}

func TestStrangerHeadersAreDeleted(t *testing.T) {
	rt := proxyRouter("10.232.1.2")
	var seen http.Header
	rt.HandleFunc("GET /open", access.Public("seen"), func(w http.ResponseWriter, r *http.Request) { seen = r.Header.Clone() })
	r := httptest.NewRequest("GET", "/open", nil)
	r.RemoteAddr = "10.232.1.9:5000"
	r.Header.Set(gateway.HeaderEmail, "u@example.net")
	rt.ServeHTTP(httptest.NewRecorder(), r)
	if seen.Get(gateway.HeaderEmail) != "" {
		t.Errorf("a stranger's Remote-Email reached a public handler")
	}
}

// requireProxy makes the routers built in t behave as in a binary that does
// (true) or does not (false) require a proxy address.
func requireProxy(t *testing.T, on bool) {
	t.Helper()
	old := proxyRequired
	proxyRequired = func() bool { return on }
	t.Cleanup(func() { proxyRequired = old })
}

func TestUnsetProxyAddressInDevOrTestBuildKeepsTodaysBehaviourAndLogsOnce(t *testing.T) {
	requireProxy(t, false)
	t.Setenv(gateway.EnvProxyAddress, "")
	var buf bytes.Buffer
	rt := New(Options{PublicOrigin: origin, MaxInFlight: -1, Log: slog.New(slog.NewTextHandler(&buf, nil))})
	rt.HandleFunc("GET /home", access.Role("user"), func(w http.ResponseWriter, r *http.Request) {})
	for _, remote := range []string{"10.232.1.2:5000", "10.232.1.9:5000"} {
		if got := fromAddr(rt, remote, nil).Code; got != 200 {
			t.Errorf("no BACKBAR_PROXY_ADDRESS, from %s: %d, want 200", remote, got)
		}
	}
	if n := strings.Count(buf.String(), "BACKBAR_PROXY_ADDRESS is not set"); n != 1 {
		t.Errorf("the start-up log names the unset address %d times, want 1: %s", n, buf.String())
	}
}

func TestProxyAddressFromTheEnvironment(t *testing.T) {
	t.Setenv(gateway.EnvProxyAddress, "10.232.1.2")
	rt := proxyRouter("")
	if got := fromAddr(rt, "10.232.1.2:5000", nil).Code; got != 200 {
		t.Errorf("the environment's proxy: %d, want 200", got)
	}
	if got := fromAddr(rt, "10.232.1.9:5000", nil).Code; got != 401 {
		t.Errorf("another address: %d, want 401", got)
	}
}

func TestMalformedProxyAddressStopsTheApp(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("a proxy address that is not an IP address did not stop the app")
		}
	}()
	proxyRouter("not-an-address")
}

func TestUnsetProxyAddressInProductionRefusesEveryGatedRequest(t *testing.T) {
	requireProxy(t, true)
	t.Setenv(gateway.EnvProxyAddress, "")
	var buf bytes.Buffer
	rt := New(Options{PublicOrigin: origin, MaxInFlight: -1, Log: slog.New(slog.NewTextHandler(&buf, nil))})
	reached := false
	rt.HandleFunc("GET /home", access.Role("user"), func(w http.ResponseWriter, r *http.Request) { reached = true })
	var seen http.Header
	rt.HandleFunc("GET /open", access.Public("seen"), func(w http.ResponseWriter, r *http.Request) { seen = r.Header.Clone() })
	for _, remote := range []string{"10.232.1.2:5000", "10.232.1.9:5000", "192.0.2.1:1234"} {
		if got := fromAddr(rt, remote, nil).Code; got != http.StatusServiceUnavailable {
			t.Errorf("production, no BACKBAR_PROXY_ADDRESS, from %s: %d, want 503", remote, got)
		}
	}
	if reached {
		t.Error("a gated handler ran with no proxy address in a production binary")
	}
	if n := strings.Count(buf.String(), "BACKBAR_PROXY_ADDRESS is not set, and GET /home is a protected route"); n != 1 {
		t.Errorf("the refusal is logged %d times, want 1: %s", n, buf.String())
	}
	if strings.Contains(buf.String(), "accepted from any source") {
		t.Errorf("a production binary claims to accept identity headers from any source: %s", buf.String())
	}
	// A public route still answers, with every identity header deleted.
	r := httptest.NewRequest("GET", "/open", nil)
	r.Header.Set(gateway.HeaderEmail, "u@example.net")
	w := httptest.NewRecorder()
	rt.ServeHTTP(w, r)
	if w.Code != 200 || seen.Get(gateway.HeaderEmail) != "" {
		t.Errorf("public route with no proxy address: %d, Remote-Email %q; want 200 and none", w.Code, seen.Get(gateway.HeaderEmail))
	}
}

func TestProxyAddressInProductionIsBelievedOnlyFromTheProxy(t *testing.T) {
	requireProxy(t, true)
	rt := proxyRouter("10.232.1.2")
	if got := fromAddr(rt, "10.232.1.2:5000", nil).Code; got != 200 {
		t.Errorf("production, the proxy: %d, want 200", got)
	}
	if got := fromAddr(rt, "10.232.1.9:5000", nil).Code; got != 401 {
		t.Errorf("production, another address: %d, want 401", got)
	}
}
