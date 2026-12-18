//go:build !dev && !kittest

package proxyaddr

// required is true in every binary built without -tags dev or -tags kittest,
// which includes every image.
const required = true
