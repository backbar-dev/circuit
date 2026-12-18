//go:build !dev && !kittest

package proxyaddr

import "testing"

// A binary built without -tags dev or -tags kittest, as every image is,
// requires the proxy's address. CI runs this file with no tags.
func TestProductionBuildRequiresTheAddress(t *testing.T) {
	if !Required() {
		t.Fatal("a production build does not require BACKBAR_PROXY_ADDRESS")
	}
}
