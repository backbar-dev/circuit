package gateway

import (
	"bytes"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFromProxy(t *testing.T) {
	for _, c := range []struct {
		proxy, remote string
		want          bool
	}{
		{"10.231.1.2", "10.231.1.2:41000", true},
		{"10.231.1.2", "[::ffff:10.231.1.2]:41000", true},
		{"::ffff:10.231.1.2", "10.231.1.2:41000", true},
		{" 10.231.1.2 ", "10.231.1.2:41000", true},
		{"fd00::2", "[fd00::2]:41000", true},
		{"10.231.1.2", "10.231.1.3:41000", false},
		{"10.231.1.2", "[::1]:41000", false},
		{"10.231.1.2", "10.231.1.2", false},
		{"10.231.1.2", "", false},
		{"10.231.1.2/24", "10.231.1.2:41000", false},
		{"caddy", "10.231.1.2:41000", false},
		{"", "10.231.1.2:41000", false},
	} {
		t.Setenv(EnvProxyAddress, c.proxy)
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if got := FromProxy(r); got != c.want {
			t.Errorf("proxy %q, connection from %q: %v, want %v", c.proxy, c.remote, got, c.want)
		}
	}
}

// A request that is not from the proxy is a stranger's, whatever headers
// it carries.
func TestStrangerWhateverTheHeaders(t *testing.T) {
	t.Setenv(EnvProxyAddress, "10.231.1.2")
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.231.1.9:41000"
	r.Header.Set(HeaderUser, "k7q2")
	r.Header.Set(HeaderEmail, "person@example.org")
	r.Header.Set(HeaderRoles, "user,admin")
	r.Header.Set(HeaderReader, ReaderPerson)
	r.Header.Set("X-Forwarded-For", "10.231.1.2")
	if id, err := FromRequest(r); err != ErrNoIdentity {
		t.Fatalf("got %+v, %v, want ErrNoIdentity", id, err)
	}
	r.RemoteAddr = "10.231.1.2:41000"
	if id, err := FromRequest(r); err != nil || id.Key() != "k7q2" {
		t.Fatalf("from the proxy: %+v, %v", id, err)
	}
}

// Authelia's servers predate the fixed address and do not supply it, so in
// that profile alone a missing setting compares nothing. A setting that is
// present is compared in every profile.
func TestAutheliaProfileWithoutTheSetting(t *testing.T) {
	defer setReaderOptional(true)()
	t.Setenv(EnvProxyAddress, "")
	r := httptest.NewRequest("GET", "/", nil)
	if !FromProxy(r) {
		t.Fatal("Authelia's profile without the setting refused the request")
	}
	t.Setenv(EnvProxyAddress, "10.231.1.2")
	if FromProxy(r) {
		t.Fatal("Authelia's profile with the setting accepted another address")
	}
}

// The router warns once at start when identity is read without a source
// check, or when no identity can be read at all.
func TestWarnSourceCheck(t *testing.T) {
	for _, c := range []struct {
		proxy    string
		authelia bool
		want     string
	}{
		{"", true, "reads identity from any source"},
		{"", false, "reads no identity"},
		{"10.231.1.2/24", false, "is not an address"},
		{"10.231.1.2", true, ""},
		{"10.231.1.2", false, ""},
	} {
		restore := setReaderOptional(c.authelia)
		t.Setenv(EnvProxyAddress, c.proxy)
		resetSourceWarning()
		var buf bytes.Buffer
		log := slog.New(slog.NewTextHandler(&buf, nil))
		WarnSourceCheck(log)
		WarnSourceCheck(log)
		restore()
		got := buf.String()
		if c.want == "" && got != "" || c.want != "" && (!strings.Contains(got, c.want) || strings.Count(got, "\n") != 1) {
			t.Errorf("proxy %q, Authelia %v: logged %q, want one line with %q", c.proxy, c.authelia, got, c.want)
		}
	}
	resetSourceWarning()
}
