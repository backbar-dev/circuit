// Command kitcompat checks whether the previous release still works on
// the data left behind by a candidate. A fingerprinted app runs its store
// fixture on a shared database before, during and after rollback. When
// migrations change, the previous release also runs its test suite against
// the new migrations in a temporary export of the base commit.
//
//	kitcompat -base origin/main .
//
// Exit status: 0 when the tests pass or there is nothing to check, 1
// on a failed check, 2 on a usage or setup error.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/backbar-dev/circuit/sqlitex"
)

type result struct {
	Checked  bool     // a previous release test ran
	Problems []string // failures in the migration history or store checks
}

func main() {
	base := flag.String("base", "", "the git ref of the previous release, such as origin/main (required)")
	migrations := flag.String("migrations", "internal/store/migrations", "the migrations folder, relative to the app's root")
	flag.Parse()
	dir := "."
	if flag.NArg() > 0 {
		dir = flag.Arg(0)
	}
	if *base == "" {
		fmt.Fprintln(os.Stderr, "kitcompat: -base is required, such as -base origin/main")
		os.Exit(2)
	}
	r, err := check(dir, *base, *migrations)
	if err != nil {
		fmt.Fprintln(os.Stderr, "kitcompat:", err)
		os.Exit(2)
	}
	if len(r.Problems) > 0 {
		for _, p := range r.Problems {
			fmt.Println("kitcompat:", p)
		}
		os.Exit(1)
	}
}

func check(dir, base, migrations string) (result, error) {
	return checkAll(dir, base, migrations)
}

// checkAll is check for one or more folders of migrations. The previous
// release's tests run against the databases as this release's migrations
// leave them.
func checkAll(dir, base string, folders ...string) (result, error) {
	var r result
	root, err := filepath.Abs(dir)
	if err != nil {
		return r, err
	}
	sha, err := gitOut(root, "rev-parse", "--verify", "--quiet", base+"^{commit}")
	if err != nil || sha == "" {
		return r, fmt.Errorf("the base %q is not a commit in %s", base, dir)
	}
	short := sha
	if len(short) > 12 {
		short = short[:12]
	}
	prev, err := os.MkdirTemp("", "kitcompat-")
	if err != nil {
		return r, err
	}
	defer os.RemoveAll(prev)
	if err := exportTree(root, sha, prev); err != nil {
		return r, err
	}

	type folder struct {
		name      string
		now, then map[string][]byte
	}
	var fs []folder
	changed := false
	for _, name := range folders {
		now, err := readMigrations(filepath.Join(root, name))
		if err != nil {
			return r, err
		}
		then, err := readMigrations(filepath.Join(prev, name))
		if err != nil {
			return r, err
		}
		fs = append(fs, folder{name, now, then})
		changed = changed || (then != nil && len(now) != len(then))
	}
	for _, f := range fs {
		// Historical migrations cannot be edited. Require targets only on
		// newly added files, even when no example row matches their WHERE.
		history := slices.Sorted(maps.Keys(f.then))
		for _, name := range slices.Sorted(maps.Keys(f.now)) {
			if _, old := f.then[name]; old {
				continue
			}
			// Existing stores run only new files. Keep their order identical
			// to a fresh install, including after another branch merges.
			if len(history) > 0 && name < history[len(history)-1] {
				r.Problems = append(r.Problems, fmt.Sprintf("the migration %s/%s sorts before %s from %s. Rename the new file to run after all merged migrations.", f.name, name, history[len(history)-1], base))
				continue
			}
			change, err := sqlitex.ParseMigrationChanges(name, f.now[name])
			if err != nil {
				r.Problems = append(r.Problems, err.Error())
			} else if change.Reason != "" && len(change.Targets) == 0 {
				r.Problems = append(r.Problems, fmt.Sprintf("%s has a destroys-data reason. Add -- changes-data: table.column for each change or table.* for removing rows or a table.", name))
			}
		}
		for _, n := range history {
			b, ok := f.now[n]
			switch {
			case !ok:
				r.Problems = append(r.Problems, fmt.Sprintf("the migration %s/%s, which %s has, is gone; a merged migration is never removed", f.name, n, base))
			case !bytes.Equal(b, f.then[n]):
				r.Problems = append(r.Problems, fmt.Sprintf("the migration %s/%s has changed since %s; a merged migration is never edited, so add a new numbered file instead", f.name, n, base))
			}
		}
	}
	if len(r.Problems) > 0 {
		return r, nil
	}
	for _, f := range fs {
		pkg := filepath.Dir(f.name)
		trial, err := needsDataTrial(prev, root, pkg, len(f.then) > 0)
		if err != nil {
			return r, err
		}
		if !trial {
			continue
		}
		r.Checked = true
		if err := dataTrial(prev, root, pkg); err != nil {
			r.Problems = append(r.Problems, fmt.Sprintf("data round trip with %s (%s) failed: %v", base, short, err))
			return r, nil
		}
		fmt.Printf("kitcompat: both releases read the populated database through update and rollback against %s (%s)\n", base, short)
	}
	if !changed {
		fmt.Printf("kitcompat: no prior migration suite to rerun for %s\n", base)
		return r, nil
	}
	// The previous release, built with this release's migrations.
	for _, f := range fs {
		if len(f.now) == 0 {
			continue
		}
		dst := filepath.Join(prev, f.name)
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return r, err
		}
		for n, b := range f.now {
			if err := os.WriteFile(filepath.Join(dst, n), b, 0o644); err != nil {
				return r, err
			}
		}
	}
	// The decisions travel with the migrations they explain. Keep the
	// previous release's own code, fixtures and tests for this phase.
	log := filepath.Join("design-docs", "_index.md")
	if data, err := os.ReadFile(filepath.Join(root, log)); err == nil {
		if err := os.MkdirAll(filepath.Join(prev, "design-docs"), 0755); err != nil {
			return r, err
		}
		if err := os.WriteFile(filepath.Join(prev, log), data, 0644); err != nil {
			return r, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return r, err
	}
	r.Checked = true
	cmd := exec.Command("go", "test", "-tags", "kittest", "-count=1", "./...")
	cmd.Dir = prev
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
	out, err := cmd.CombinedOutput()
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			return r, fmt.Errorf("running the previous release's tests: %v", err)
		}
		fmt.Println(tail(string(out), 200))
		r.Problems = append(r.Problems, fmt.Sprintf("the previous release (%s, %s) fails its tests against this release's migrations. Add what the new code needs first and remove what the old code needs in a later release.", base, short))
		return r, nil
	}
	fmt.Printf("kitcompat: the previous release (%s, %s) passes its tests against this release's migrations\n", base, short)
	return r, nil
}

// readMigrations reads the *.sql files in dir, or returns nil when dir
// does not exist.
func readMigrations(dir string) (map[string][]byte, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		out[e.Name()] = b
	}
	return out, nil
}

func gitOut(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

// exportTree writes the tree at sha into dst, without touching the app's
// working tree or index.
func exportTree(root, sha, dst string) error {
	archive := exec.Command("git", "archive", "--format=tar", sha)
	archive.Dir = root
	var tarball bytes.Buffer
	var stderr bytes.Buffer
	archive.Stdout, archive.Stderr = &tarball, &stderr
	if err := archive.Run(); err != nil {
		return fmt.Errorf("exporting %s: %v: %s", sha, err, strings.TrimSpace(stderr.String()))
	}
	untar := exec.Command("tar", "-x", "-f", "-", "-C", dst)
	untar.Stdin = &tarball
	if out, err := untar.CombinedOutput(); err != nil {
		return fmt.Errorf("unpacking %s: %v: %s", sha, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func tail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
