package backbar

import (
	"os"
	"path/filepath"

	"github.com/backbar-dev/circuit/manifest"
)

// ManifestFile names the file that declares the app whose root is dir:
// backbar.yaml when dir holds one, and app.yaml otherwise, so that an app
// whose repository holds backbar.yaml alone builds, and an app not yet
// moved still does. The kit's tools find the app's declaration through it.
func ManifestFile(dir string) string {
	if _, err := os.Stat(filepath.Join(dir, FileName)); err == nil {
		return FileName
	}
	return "app.yaml"
}

// LoadManifest reads the declaration of the app whose root is dir as a
// manifest.Manifest, from the file ManifestFile names, and returns that
// file's name beside it.
func LoadManifest(dir string) (*manifest.Manifest, string, error) {
	name := ManifestFile(dir)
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
	_, err := os.Stat(filepath.Join(dir, ManifestFile(dir)))
	return err == nil
}
