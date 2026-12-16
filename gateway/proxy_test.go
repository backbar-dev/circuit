package gateway

import (
	"net/http/httptest"
	"testing"
)

func TestProxyTrusts(t *testing.T) {
	p, err := ParseProxy("10.232.1.2")
	if err != nil {
		t.Fatal(err)
	}
	for remote, want := range map[string]bool{
		"10.232.1.2:5000":          true,
		"[::ffff:10.232.1.2]:5000": true,
		"10.232.1.9:5000":          false,
		"[::1]:5000":               false,
		"":                         false,
		"garbage":                  false,
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = remote
		r.Header.Set("X-Forwarded-For", "10.232.1.2")
		if got := p.Trusts(r); got != want {
			t.Errorf("%q: %v, want %v", remote, got, want)
		}
	}
	if _, err := ParseProxy("proxy.example"); err == nil {
		t.Error("a host name was accepted as the proxy address")
	}
	none, _ := ParseProxy("")
	r := httptest.NewRequest("GET", "/", nil)
	if none.Trusts(r) != DevEnabled {
		t.Errorf("no proxy address trusts %v, want %v", none.Trusts(r), DevEnabled)
	}
}
