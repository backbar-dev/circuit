//go:build dev || kittest

package proxyaddr

// required is false in a binary built with -tags dev, which serves only on
// loopback, or -tags kittest, which never serves.
const required = false
