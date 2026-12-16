package backbar

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/backbar-dev/circuit/manifest"
)

// ErrTwoDeclarations is the message for an app root that holds both
// backbar.yaml and app.yaml. One app has one declaration, and a tool that
// read either file while the other stood beside it could check one and
// build from the other.
const ErrTwoDeclarations = "%s holds both backbar.yaml and app.yaml, and an app is declared by one file: remove app.yaml, because backbar.yaml replaces it"

// ManifestFile names the file that declares the app whose root is dir:
// backbar.yaml when dir holds one, and app.yaml otherwise, so that an app
// whose repository holds backbar.yaml alone builds, and an app not yet
// moved still does. It refuses a root that holds both. The kit's tools find
// the app's declaration through it.
func ManifestFile(dir string) (string, error) {
	_, errB := os.Stat(filepath.Join(dir, FileName))
	_, errA := os.Stat(filepath.Join(dir, "app.yaml"))
	switch {
	case errB == nil && errA == nil:
		return "", fmt.Errorf(ErrTwoDeclarations, displayDir(dir))
	case errB == nil:
		return FileName, nil
	}
	return "app.yaml", nil
}

func displayDir(dir string) string {
	if dir == "." || dir == "" {
		return "the app's root"
	}
	return dir
}

// LoadManifest reads the declaration of the app whose root is dir as a
// manifest.Manifest, from the file ManifestFile names, and returns that
// file's name beside it.
func LoadManifest(dir string) (*manifest.Manifest, string, error) {
	name, err := ManifestFile(dir)
	if err != nil {
		return nil, "backbar.yaml", err
	}
	if name == "app.yaml" {
		m, err := manifest.Load(filepath.Join(dir, name))
		return m, name, err
	}
	f, err := LoadDir(dir)
	if err != nil {
		return nil, name, err
	}
	m, err := f.Manifest()
	return m, name, err
}

// HasDeclaration reports whether dir holds backbar.yaml or app.yaml.
func HasDeclaration(dir string) bool {
	for _, name := range []string{FileName, "app.yaml"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return true
		}
	}
	return false
}
