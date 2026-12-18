package serve

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/backbar-dev/circuit/internal/proxyaddr"
)

// A production app whose router has a gated route and no proxy address
// does not start: RunWith refuses before it serves a request. The note is
// process-wide, so the check runs in a child process of its own.
func TestRunWithRefusesAGatedRouteWithNoProxyAddress(t *testing.T) {
	if os.Getenv("SERVE_TEST_NO_PROXY_CHILD") == "1" {
		proxyaddr.Note("GET /admin")
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			fmt.Println("listen:", err)
			os.Exit(2)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		fmt.Println("RunWith:", RunWith(ctx, Options{Listener: ln, DrainDelay: -1}))
		os.Exit(0)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestRunWithRefusesAGatedRouteWithNoProxyAddress$")
	cmd.Env = append(os.Environ(), "SERVE_TEST_NO_PROXY_CHILD=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("child: %v\n%s", err, out)
	}
	want := "RunWith: serve: BACKBAR_PROXY_ADDRESS is not set, and GET /admin is a protected route"
	if !strings.Contains(string(out), want) {
		t.Fatalf("RunWith with a gated route and no proxy address:\n%s\nwant %q", out, want)
	}
}
