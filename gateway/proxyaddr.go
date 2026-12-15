package gateway

import (
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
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

// sourceWarned makes WarnSourceCheck log at most once in a process.
var sourceWarned sync.Once

// WarnSourceCheck logs, once in a process, when the app will read identity
// other than from the proxy's address alone. The router calls it at start.
//   - In Authelia's profile without BACKBAR_PROXY_ADDRESS, identity is read
//     from any source: a known gap that closes when the server moves to the
//     fixed address.
//   - In Backbar's profile without the setting, or with a setting that is
//     not an address, the app reads no identity at all, and every gated
//     route sends its readers to sign in.
func WarnSourceCheck(log *slog.Logger) {
	if log == nil {
		log = slog.Default()
	}
	want := strings.TrimSpace(os.Getenv(EnvProxyAddress))
	_, err := netip.ParseAddr(want)
	switch {
	case want == "" && readerOptional:
		sourceWarned.Do(func() {
			log.Warn("gateway: BACKBAR_PROXY_ADDRESS is not set, so in Authelia's profile the app reads identity from any source. " +
				"Any container that can reach the app can sign in as anyone until the server gives the proxy a fixed address.")
		})
	case want == "":
		sourceWarned.Do(func() {
			log.Error("gateway: BACKBAR_PROXY_ADDRESS is not set, so the app reads no identity, and every gated route sends its readers to sign in.")
		})
	case err != nil:
		sourceWarned.Do(func() {
			log.Error("gateway: BACKBAR_PROXY_ADDRESS is not an address, so the app reads no identity, and every gated route sends its readers to sign in.",
				"value", want)
		})
	}
}

// resetSourceWarning lets a test see the warning again. Only this
// package's tests call it.
func resetSourceWarning() { sourceWarned = sync.Once{} }
