package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckMigrationsAgainstTheBase(t *testing.T) {
	repo := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.org", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	// The app is in a folder of the repository, which need not be its root.
	root := filepath.Join(repo, "app")
	first := filepath.Join(root, "internal", "store", "migrations", "0001_first.sql")
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(name, base, want string) {
		t.Helper()
		got := checkMigrations(root, base)
		if want == "" && len(got) != 0 {
			t.Errorf("%s: %v, want no finding", name, got)
		}
		if want != "" && (len(got) != 1 || !strings.Contains(got[0].msg, want)) {
			t.Errorf("%s: %v, want one finding with %q", name, got, want)
		}
	}
	git("init", "-q")
	write(filepath.Join(root, "go.mod"), "module app\n")
	git("add", ".")
	git("commit", "-q", "-m", "no migrations")
	git("tag", "empty")
	write(first, "CREATE TABLE a (id INTEGER);\n")
	check("no migrations in the base", "empty", "")
	git("add", ".")
	git("commit", "-q", "-m", "first migration")
	check("unchanged", "HEAD", "")
	check("a base that does not exist", "origin/missing", "could not read the base")
	write(first, "CREATE TABLE b (id INTEGER);\n")
	check("edited", "HEAD", "has been edited")
	if err := os.Remove(first); err != nil {
		t.Fatal(err)
	}
	check("deleted", "HEAD", "has been deleted")

	// A migration in a folder of its own is compared as a file.
	write(first, "CREATE TABLE a (id INTEGER);\n")
	nested := filepath.Join(filepath.Dir(first), "old", "0000_start.sql")
	write(nested, "CREATE TABLE c (id INTEGER);\n")
	git("add", ".")
	git("commit", "-q", "-m", "a folder of migrations")
	check("unchanged in a folder", "HEAD", "")
	write(nested, "CREATE TABLE d (id INTEGER);\n")
	check("edited in a folder", "HEAD", "has been edited")
	write(nested, "CREATE TABLE c (id INTEGER);\n")

	// The base lists the migration, but its text is missing from the clone.
	write(first, "CREATE TABLE a (id INTEGER);\n")
	id := git("rev-parse", "HEAD:app/internal/store/migrations/0001_first.sql")
	if err := os.Remove(filepath.Join(repo, ".git", "objects", id[:2], id[2:])); err != nil {
		t.Fatal(err)
	}
	check("a migration that cannot be read", "HEAD", "could not read this migration")
}
