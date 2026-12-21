package main

import (
	"net/http"
	"testing"
)

func TestGuardRedirect(t *testing.T) {
	const host = "notes." + domain
	for _, tt := range []struct {
		location string
		refused  bool
	}{
		{"https://" + host + "/_backbar/start?rd=%2Fnotes", true},
		{"https://auth." + domain + "/denied", true},
		{"https://" + host + "/notes", false},
		{"/notes", false},
		{"https://other." + domain + "/_backbar/start?rd=%2F", false},
	} {
		r := reply{status: http.StatusFound, host: host, location: tt.location}
		if gatewayRefused(r) != tt.refused || admittedBy(r) == tt.refused {
			t.Errorf("unexpected gateway or app result for %s", tt.location)
		}
	}
	// An application denial is still distinct from the gateway's redirect.
	r := reply{status: http.StatusForbidden}
	if gatewayRefused(r) || admittedBy(r) {
		t.Fatal("a plain 403 credited the gateway or counted as admission")
	}
}
