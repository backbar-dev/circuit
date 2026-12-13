package main

import (
	"github.com/backbar-dev/circuit/manifest"
	"path/filepath"
	"testing"
)

func TestMigrationModules(t *testing.T) {
	const old = "github.com/uppertoe/vps-app-kit"
	for _, path := range []string{old, kitModule} {
		t.Run(path, func(t *testing.T) {
			root := t.TempDir()
			for _, c := range []struct {
				body     string
				findings int
			}{
				{"require " + path + " v0.29.0", 0},
				{"require (\n" + path + " v0.7.0\n)", 1},
				{"replace " + path + " => ./local", 1},
				{"require " + path + "-extra v0.30.0", 1},
				{"require " + path + "/tools v0.30.0", 1},
			} {
				write(t, root, "go.mod", "module example.org/site\n"+c.body+"\n")
				if got := checkGoMod(root, &manifest.Manifest{}, "v0.8.0"); len(got) != c.findings {
					t.Errorf("%q: %v, want %d", c.body, got, c.findings)
				}
			}
			write(t, root, "sample.go", "package sample\nimport gw \""+path+"/gateway\"\nvar _ = gw.ErrBadTenant\n")
			if got, err := lintDeprecatedFile(filepath.Join(root, "sample.go"), "sample.go"); err != nil || len(got) != 1 {
				t.Fatalf("rename diagnostic: %v, %v", got, err)
			}
		})
	}
	for _, m := range []string{old + " v0.8.0\n" + kitModule + " v0.30.0", kitModule + " v0.30.0\n" + old + " v0.8.0"} {
		if v := kitVersionIn("require (\n" + m + "\n)\n"); v != "v0.8.0" {
			t.Errorf("minimum of mixed requirements = %q", v)
		}
	}
}
