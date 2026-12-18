// Package proxyaddr keeps a production app from believing identity headers
// from any source. A router that registers a protected route with no proxy
// address notes it here, and serve refuses to start such an app. The router
// also refuses every protected request, for an app that starts its router
// some other way.
//
// The requirement is fixed when the program is compiled. A binary built
// with -tags dev (make run, which serves only on loopback) or -tags kittest
// (the app's tests, which serve refuses outright) believes the headers from
// any source when no address is set, as before. Every other binary, which
// includes every image, requires the address.
package proxyaddr

import (
	"fmt"
	"sync/atomic"

	"github.com/backbar-dev/circuit/gateway"
)

// Required reports whether this binary requires a proxy address before it
// believes identity headers on a protected route.
func Required() bool { return required }

// missing holds the first protected route registered with no proxy address
// in a binary that requires one.
var missing atomic.Pointer[string]

// Note records pattern as a protected route registered with no proxy
// address. The first one noted is kept.
func Note(pattern string) {
	p := pattern
	missing.CompareAndSwap(nil, &p)
}

// Check returns the error that stops the app when a protected route was
// registered with no proxy address, and nil otherwise.
func Check() error {
	if p := missing.Load(); p != nil {
		return Missing(*p)
	}
	return nil
}

// Missing is the error for a protected route, pattern, with no proxy
// address.
func Missing(pattern string) error {
	return fmt.Errorf("%s is not set, and %s is a protected route, so the app cannot tell the proxy's identity headers from forged ones and will not serve it; "+
		"the platform sets %s in every copy rendered from backbar.yaml, and a copy wired by hand must set it to the proxy's fixed address on the network that only the proxy and the app share",
		gateway.EnvProxyAddress, pattern, gateway.EnvProxyAddress)
}
