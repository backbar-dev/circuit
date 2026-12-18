package proxyaddr

import (
	"strings"
	"testing"
)

func TestCheckNamesTheSettingAndTheFirstRoute(t *testing.T) {
	t.Cleanup(func() { missing.Store(nil) })
	if err := Check(); err != nil {
		t.Fatalf("nothing noted: %v", err)
	}
	Note("GET /admin")
	Note("GET /notes")
	err := Check()
	if err == nil {
		t.Fatal("a protected route with no proxy address did not stop the app")
	}
	for _, want := range []string{"BACKBAR_PROXY_ADDRESS is not set", "GET /admin is a protected route", "will not serve"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not say %q: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "/notes") {
		t.Errorf("the error names a later route: %v", err)
	}
}
