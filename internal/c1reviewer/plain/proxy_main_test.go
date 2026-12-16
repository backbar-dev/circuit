package plain_test

import (
	"os"
	"testing"
)

// TestMain runs the tests with httptest's client address as the proxy's,
// so a request built with httptest.NewRequest comes from the proxy. A test
// of another source sets BACKBAR_PROXY_ADDRESS itself.
func TestMain(m *testing.M) {
	os.Setenv("BACKBAR_PROXY_ADDRESS", "192.0.2.1")
	os.Exit(m.Run())
}
