//go:build dev || kittest

package proxyaddr

import "testing"

// Only a binary built with -tags dev (make run, on loopback) or -tags
// kittest (the app's tests) may run without the proxy's address.
func TestDevAndTestBuildsDoNotRequireTheAddress(t *testing.T) {
	if Required() {
		t.Fatal("a dev or kittest build requires BACKBAR_PROXY_ADDRESS")
	}
}
