package router

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/backbar-dev/circuit/access"
	"github.com/backbar-dev/circuit/gateway"
)

// The app reads identity only on a connection from the proxy's fixed
// address (the round 15 addendum's P2). The server here listens on ::, as a
// container's server does, so an IPv4 connection reaches it on a dual-stack
// socket as an IPv4-mapped address. Go's net package reports that peer as
// plain IPv4, and FromProxy unmaps both sides in any case; TestFromProxy in
// package gateway covers a RemoteAddr written in the mapped form.
func TestIdentityOnlyFromTheProxyAddress(t *testing.T) {
	ln, err := net.Listen("tcp", "[::]:0")
	if err != nil {
		t.Skipf("no IPv6 listener here: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	seen := make(chan string, 1)
	rt := New(Options{PublicOrigin: "https://x.example.org"})
	rt.HandleFunc("GET /me", access.Role("user"), func(w http.ResponseWriter, r *http.Request) {
		id, _ := gateway.From(r.Context())
		io.WriteString(w, id.Key())
	})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case seen <- r.RemoteAddr:
		default:
		}
		rt.ServeHTTP(w, r)
	}), ReadHeaderTimeout: 5 * time.Second}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })

	// get sends a signed-in person's headers from the given local address.
	get := func(t *testing.T, from string, extra map[string]string) (int, string) {
		t.Helper()
		for len(seen) > 0 {
			<-seen
		}
		host := from
		if strings.Contains(from, ":") {
			host = "[" + from + "]"
		}
		d := net.Dialer{Timeout: 5 * time.Second}
		client := &http.Client{Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return d.DialContext(ctx, "tcp", net.JoinHostPort(from, strconv.Itoa(port)))
			},
			DisableKeepAlives: true,
		}, Timeout: 5 * time.Second}
		req, _ := http.NewRequest("GET", "http://"+host+"/me", nil)
		req.Header.Set(gateway.HeaderUser, "k7q2")
		req.Header.Set(gateway.HeaderEmail, "person@example.org")
		req.Header.Set(gateway.HeaderRoles, "user")
		req.Header.Set(gateway.HeaderReader, gateway.ReaderPerson)
		for k, v := range extra {
			req.Header.Set(k, v)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Skipf("cannot connect from %s: %v", from, err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		remote := <-seen
		return resp.StatusCode, remote + " " + string(b)
	}

	t.Run("IPv4 from the proxy on a listener for :: is accepted", func(t *testing.T) {
		t.Setenv(gateway.EnvProxyAddress, "127.0.0.1")
		if a := ln.Addr().(*net.TCPAddr); !a.IP.Equal(net.IPv6unspecified) {
			t.Fatalf("the server listens on %s, not ::", a.IP)
		}
		code, got := get(t, "127.0.0.1", nil)
		remote, _, _ := strings.Cut(got, " ")
		if ap, err := netip.ParseAddrPort(remote); err != nil || ap.Addr().Unmap() != netip.MustParseAddr("127.0.0.1") {
			t.Fatalf("the connection arrived as %s", remote)
		}
		if code != 200 || !strings.HasSuffix(got, " k7q2") {
			t.Fatalf("got %d %q, want 200 and the person's key", code, got)
		}
	})
	t.Run("the setting written mapped matches too", func(t *testing.T) {
		t.Setenv(gateway.EnvProxyAddress, "::ffff:127.0.0.1")
		if code, got := get(t, "127.0.0.1", nil); code != 200 {
			t.Fatalf("got %d %q", code, got)
		}
	})
	for name, c := range map[string]struct {
		proxy, from string
		extra       map[string]string
	}{
		"another address":       {proxy: "127.0.0.2", from: "127.0.0.1"},
		"IPv6 loopback":         {proxy: "127.0.0.1", from: "::1"},
		"a forwarded header":    {proxy: "10.231.1.2", from: "127.0.0.1", extra: map[string]string{"X-Forwarded-For": "10.231.1.2", "X-Real-Ip": "10.231.1.2", "Forwarded": "for=10.231.1.2"}},
		"no setting":            {proxy: "", from: "127.0.0.1"},
		"a setting that is bad": {proxy: "10.231.1.2/24", from: "127.0.0.1"},
	} {
		t.Run(name+" is a stranger", func(t *testing.T) {
			t.Setenv(gateway.EnvProxyAddress, c.proxy)
			if code, got := get(t, c.from, c.extra); code != http.StatusUnauthorized {
				t.Fatalf("got %d %q, want 401", code, got)
			}
		})
	}
}
