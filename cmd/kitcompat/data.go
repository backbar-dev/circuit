package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/backbar-dev/circuit/sqlitex"
)

// The previous suite still covers older apps without a fixture or definition.
// A previous Go store can exist without numbered SQL or either artifact.
func needsDataTrial(prev, root, pkg string, hadSQL bool) (bool, error) {
	for _, dir := range []string{prev, root} {
		for _, name := range []string{filepath.Join("deploy", "data.json"), filepath.Join(pkg, "release_data_test.go")} {
			_, err := os.Stat(filepath.Join(dir, name))
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return false, err
			}
			if dir == prev || hadSQL {
				return true, nil
			}
			// On first adoption, look for the previous store package.
			files, err := os.ReadDir(filepath.Join(prev, pkg))
			if errors.Is(err, os.ErrNotExist) {
				return false, nil
			}
			for _, file := range files {
				if !file.IsDir() && strings.HasSuffix(file.Name(), ".go") && !strings.HasSuffix(file.Name(), "_test.go") {
					return true, nil
				}
			}
			return false, err
		}
	}
	return false, nil
}

// Run before replacing any SQL in the exported tree. Both releases open
// the same disposable file using their own migrations and storage code.
func dataTrial(prev, root, pkg string) error {
	const fixture = "release_data_test.go"
	// Go resolves the working directory before matching overlay paths.
	realPrev, err := filepath.EvalSymlinks(prev)
	if err != nil {
		return err
	}
	old := filepath.Join(realPrev, pkg, fixture)
	current := filepath.Join(root, pkg, fixture)
	if _, err := os.Stat(current); err != nil {
		return fmt.Errorf("the app needs %s with TestReleaseData: %w", filepath.Join(pkg, fixture), err)
	}
	dir, err := os.MkdirTemp("", "kitcompat-data-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	// One scenario must drive both real store versions, even when the
	// app changes which workflow it exercises. A Go test overlay leaves
	// the previous checkout and its own full test suite untouched.
	overlay := filepath.Join(dir, "scenario.json")
	spec, err := json.Marshal(map[string]map[string]string{"Replace": {old: current}})
	if err != nil {
		return err
	}
	if err := os.WriteFile(overlay, spec, 0600); err != nil {
		return err
	}
	path := filepath.Join(dir, "app.db")
	for step, version := range []string{prev, root, prev, root} {
		phase := []string{"previous release seed", "candidate update", "previous release rollback", "candidate reopen"}[step]
		cmd := exec.Command("go", "test", "-overlay", overlay, "-tags", "kittest", "-count=1", "-json", "-run", "^TestReleaseData$", "./"+filepath.ToSlash(pkg))
		cmd.Dir = version
		cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=", "KITCOMPAT_DB="+path, "KITCOMPAT_STEP="+strconv.Itoa(step))
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("%s: %w\n%s", phase, err, tail(string(out), 20))
		}
		// go test also succeeds when the test did not run or was skipped.
		passed := false
		for _, line := range bytes.Split(out, []byte{'\n'}) {
			var e struct{ Action, Test string }
			if json.Unmarshal(line, &e) == nil && e.Action == "pass" && e.Test == "TestReleaseData" {
				passed = true
			}
		}
		stat, err := os.Stat(path)
		if !passed || err != nil || !stat.Mode().IsRegular() || stat.Size() == 0 {
			return fmt.Errorf("%s: TestReleaseData must pass using the shared database in KITCOMPAT_DB", phase)
		}
		if err := storedValues(version, path); err != nil {
			return fmt.Errorf("%s: %w", phase, err)
		}
	}
	return nil
}

// Check the fixture *after* each real writer has closed its store. A
// previous version may predate data.json. Its own reader still runs.
func storedValues(version, path string) error {
	b, err := os.ReadFile(filepath.Join(version, "deploy", "data.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var d sqlitex.Definition
	if err := json.Unmarshal(b, &d); err != nil {
		return err
	}
	if len(d.Allowed) == 0 {
		return nil
	}
	db, err := sqlitex.Open(path)
	if err != nil {
		return err
	}
	defer db.Close()
	return sqlitex.CheckValues(context.Background(), db, d.Allowed)
}
