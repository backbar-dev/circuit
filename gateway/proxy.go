package gateway

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// EnvProxyAddress names the setting in which the platform gives an app the
// fixed address of its proxy (Machine's backbar.yaml specification, A6).
const EnvProxyAddress = "BACKBAR_PROXY_ADDRESS"

// Proxy is the one address from which an app accepts the identity headers.
// The zero value has no address (see Trusts).
type Proxy struct {
	addr netip.Addr
}

// ParseProxy reads the proxy's address. An empty string gives a Proxy with no
// address, and anything else that is not an IP address is an error.
func ParseProxy(s string) (Proxy, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Proxy{}, nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return Proxy{}, fmt.Errorf("gateway: %s is %q, which is not an IP address", EnvProxyAddress, s)
	}
	return Proxy{addr: a.Unmap()}, nil
}

// Set reports whether the proxy has an address.
func (p Proxy) Set() bool { return p.addr.IsValid() }

// Trusts reports whether the identity headers on r may be believed. It looks
// only at the address of the connection itself, r.RemoteAddr, and never at a
// forwarded header, which any client can write. An IPv4-mapped IPv6 address
// such as ::ffff:10.232.1.2 is compared as its IPv4 address.
//
// With no proxy address, Trusts is true for every source. The router never
// relies on that in a production binary: with a protected route and no
// address, serve refuses to start the app, and the router refuses every
// protected request. Only a binary built with -tags dev or -tags kittest
// believes the headers from any source.
func (p Proxy) Trusts(r *http.Request) bool {
	if !p.Set() {
		return true
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if i := strings.IndexByte(host, '%'); i >= 0 {
		host = host[:i] // an IPv6 zone
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	return a.Unmap() == p.addr
}
