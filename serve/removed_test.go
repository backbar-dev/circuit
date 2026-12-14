package serve

import (
	"context"
	"net"
	"strings"
	"testing"
)

// A server still configured for teams does not start: RunWith refuses
// before it serves a request.
func TestRunWithRefusesARemovedTeamSetting(t *testing.T) {
	t.Setenv("GATEWAY_SENDS_TEAM", "true")
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	err = RunWith(context.Background(), Options{Listener: ln, DrainDelay: -1})
	if err == nil || !strings.Contains(err.Error(), "teams have been removed from Backbar") {
		t.Fatalf("RunWith with GATEWAY_SENDS_TEAM set: %v", err)
	}
}
