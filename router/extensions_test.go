package router

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/backbar-dev/circuit/access"
	"github.com/backbar-dev/circuit/gateway"
)

// Network readers and cards are optional extensions of the sign-in service
// (A3, A10.5). An app whose routes admit them runs whether or not the
// service offers them. With the extension, the service admits the reader and
// the app serves it. Without it, the proxy shows the reader the sign-in page
// and the app never sees the request; people are served as before, and a
// request that reaches the app with no identity is refused with 401, whose
// page links to sign-in.
func extensionsRouter(t *testing.T, denied *[]string) *Router {
	t.Helper()
	rt := New(Options{PublicOrigin: origin, Deny: func(w http.ResponseWriter, r *http.Request, status int) {
		if status == http.StatusUnauthorized {
			*denied = append(*denied, SignInPath(r))
		}
		http.Error(w, http.StatusText(status), status)
	}})
	ok := func(w http.ResponseWriter, r *http.Request) {
		id, _ := gateway.From(r.Context())
		w.Write([]byte(id.Reader))
	}
	rt.HandleFunc("GET /board", access.UserOrNetwork(), ok)
	rt.HandleFunc("GET /today", access.CardRole("oncall"), ok)
	rt.HandleFunc("GET /lists/", access.Role("user"), ok)
	return rt
}

func send(rt http.Handler, path string, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	rt.ServeHTTP(w, r)
	return w
}

var (
	person      = map[string]string{gateway.HeaderUser: "ann@example.org", gateway.HeaderEmail: "ann@example.org", gateway.HeaderRoles: "user", gateway.HeaderReader: "person"}
	networkRead = map[string]string{gateway.HeaderReader: "network"}
	cardRead    = map[string]string{gateway.HeaderUser: "card:7", gateway.HeaderRoles: "oncall", gateway.HeaderReader: "card"}
)

func TestServiceWithTheExtensions(t *testing.T) {
	var denied []string
	rt := extensionsRouter(t, &denied)
	for _, c := range []struct {
		path    string
		headers map[string]string
		want    int
		reader  string
	}{
		{"/board", networkRead, 200, "network"},
		{"/today", cardRead, 200, "card"},
		{"/board", person, 200, "person"},
		{"/today", person, 200, "person"},
		{"/lists/", networkRead, 403, ""},
		{"/lists/", cardRead, 403, ""},
	} {
		w := send(rt, c.path, c.headers)
		if w.Code != c.want || (c.want == 200 && w.Body.String() != c.reader) {
			t.Errorf("GET %s as %v: %d %q, want %d %q", c.path, c.headers, w.Code, w.Body.String(), c.want, c.reader)
		}
	}
	if len(denied) != 0 {
		t.Errorf("sent to sign-in: %v", denied)
	}
}

func TestServiceWithoutTheExtensions(t *testing.T) {
	var denied []string
	rt := extensionsRouter(t, &denied) // the app starts as it always does
	// People are served on every route.
	for _, p := range []string{"/board", "/today", "/lists/"} {
		if w := send(rt, p, person); w.Code != 200 {
			t.Errorf("GET %s as a person: %d", p, w.Code)
		}
	}
	// The service admits no network reader or card, so the proxy sends them
	// to sign in. Should such a request reach the app with no identity, it
	// is refused with 401, and the refusal page links to sign-in for the
	// same path.
	for _, p := range []string{"/board", "/today?x=1"} {
		if w := send(rt, p, nil); w.Code != http.StatusUnauthorized {
			t.Errorf("GET %s with no identity: %d, want 401", p, w.Code)
		}
	}
	want := []string{"/_backbar/start?rd=%2Fboard", "/_backbar/start?rd=%2Ftoday%3Fx%3D1"}
	if strings.Join(denied, " ") != strings.Join(want, " ") {
		t.Errorf("sign-in links %v, want %v", denied, want)
	}
}

func TestSignInPathStaysOnTheAddress(t *testing.T) {
	for in, want := range map[string]string{
		"/a/b?c=d":         "/_backbar/start?rd=%2Fa%2Fb%3Fc%3Dd",
		"//evil.example/x": "/_backbar/start?rd=%2F",
	} {
		r := httptest.NewRequest("GET", "http://app.example.org/", nil)
		r.URL.Path, r.URL.RawQuery = in, ""
		if i := strings.IndexByte(in, '?'); i >= 0 {
			r.URL.Path, r.URL.RawQuery = in[:i], in[i+1:]
		}
		if got := SignInPath(r); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}
