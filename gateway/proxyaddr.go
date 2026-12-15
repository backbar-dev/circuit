package gateway

import (
	"net/http"
	"net/netip"
	"os"
	"strings"
)

// EnvProxyAddress names the setting that holds the proxy's fixed address on
// the copy's proxy network, such as 10.231.1.2. Machine supplies it to every
// copy (A6).
const EnvProxyAddress = "BACKBAR_PROXY_ADDRESS"

// FromProxy reports whether r arrived on a connection whose source address
// is the proxy's (A3, the round 15 addendum's P2). It compares the
// connection's own address, r.RemoteAddr, and never a forwarded header. An
// IPv4 address that arrives IPv4-mapped, as it does on a listener for ::,
// is compared as IPv4.
//
// Without the setting, no connection is the proxy's, so the app reads no
// identity at all. The one exception is Authelia's profile
// (GATEWAY_PROFILE=authelia), whose servers predate the fixed address and
// do not supply it: there a request from any source is read as before.
// When the setting is present, every profile compares the address.
//
// The setting is read on each request, so that a test can set it with
// t.Setenv.
func FromProxy(r *http.Request) bool {
	want := strings.TrimSpace(os.Getenv(EnvProxyAddress))
	if want == "" {
		return readerOptional
	}
	proxy, err := netip.ParseAddr(want)
	if err != nil {
		return false
	}
	from, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	return from.Addr().Unmap() == proxy.Unmap()
}
