package main

import (
	"fmt"
	"testing"
)

func TestRequirementOrder(t *testing.T) {
	for _, v := range [][2]string{{"v0.30.1", "v0.30.0"}, {"v0.30.1", "v0.30.1-rc.2"}, {"v0.30.1-rc.2", "v0.30.1-rc.1"}, {"v0.0.0-20261212082440-1e8996715017", "v0.0.0-20261211082440-aaaaaaaaaaaa"}} {
		for _, names := range [][2]string{{legacyKitModule, kitModule}, {kitModule, legacyKitModule}} {
			a, b := names[0]+" "+v[0], names[1]+" "+v[1]
			x := kitVersionIn(fmt.Sprintf("require (\n%s\n%s\n)", a, b))
			y := kitVersionIn(fmt.Sprintf("require (\n%s\n%s\n)", b, a))
			if x != v[1] || y != v[1] {
				t.Errorf("pair %v gives %s vs %s", v, x, y)
			}
		}
	}
}
