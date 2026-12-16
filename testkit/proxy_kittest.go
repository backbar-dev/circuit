//go:build kittest

package testkit

import (
	"os"

	"github.com/backbar-dev/circuit/gateway"
)

// The environment is set only in a binary built with the kittest tag, so no
// production binary that imports testkit can trust this address.
func init() {
	if os.Getenv(gateway.EnvProxyAddress) == "" {
		_ = os.Setenv(gateway.EnvProxyAddress, ProxyAddress)
	}
}
