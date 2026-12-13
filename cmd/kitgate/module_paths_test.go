package main

import (
	"runtime/debug"
	"testing"
)

func TestBinaryKitPaths(t *testing.T) {
	const old = "github.com/uppertoe/vps-app-kit"
	const current = "github.com/backbar-dev/circuit"
	dep := func(path, version string) *debug.Module { return &debug.Module{Path: path, Version: version} }
	local := dep(old, "v0.12.0")
	local.Replace = dep("../kit", "")
	for _, tc := range []struct {
		name string
		deps []*debug.Module
		want string
	}{
		{"absent", nil, ""},
		{"unrelated", []*debug.Module{dep(old+"/extras", "v1.0.0"), dep(current+"-extra", "v0.30.1")}, ""},
		{"monitor", []*debug.Module{dep(old, "v0.28.0")}, "v0.28.0"},
		{"bookings", []*debug.Module{dep(old, "v0.30.1")}, "v0.30.1"},
		{"current", []*debug.Module{dep(current, "v0.13.0")}, "v0.13.0"},
		{"legacy-newer", []*debug.Module{dep(old, "v0.13.0"), dep(current, "v0.13.0-rc.1")}, "v0.13.0"},
		{"current-newer", []*debug.Module{dep(current, "v0.13.1-0.20261207000000-abcdef123456"), dep(old, "v0.12.0")}, "v0.13.1-0.20261207000000-abcdef123456"},
		{"replaced", []*debug.Module{dep(current, "v0.12.0"), local}, "(devel)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for range 2 {
				got, ok := binaryKitVersion(&debug.BuildInfo{Deps: tc.deps})
				if got != tc.want || ok != (tc.want != "") {
					t.Errorf("got %q, %t, want %q", got, ok, tc.want)
				}
				if len(tc.deps) != 2 {
					break
				}
				tc.deps[0], tc.deps[1] = tc.deps[1], tc.deps[0]
			}
		})
	}
}
