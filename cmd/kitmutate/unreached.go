package main

import (
	"fmt"
	"go/scanner"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// tableNameRe matches the table named after a keyword that reads or
// writes its records.
func tableNameRe(table string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)\b(?:from|join|into|update)\s+(?:[a-z_][a-z0-9_]*\.)?["` + "`" + `\[]?` + regexp.QuoteMeta(table) + `(?:[^a-z0-9_]|$)`)
}

// leadingNameRe matches a literal that is the table's name, or begins with
// it as a word.
func leadingNameRe(table string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)^\s*["` + "`" + `\[]?` + regexp.QuoteMeta(table) + `(?:[^a-z0-9_]|$)`)
}

// namesTable lists the places in the app's source under root that name the
// table as a table the app queries, as "file:line".
func namesTable(root, table string) ([]string, error) {
	inQuery, leading := tableNameRe(table), leadingNameRe(table)
	var out []string
	err := walkSource(root, func(path string) error {
		rel, err := filepath.Rel(root, path)
		if err != nil {
			rel = path
		}
		rel = filepath.ToSlash(rel)
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.HasSuffix(path, ".sql") {
			for i, line := range strings.Split(string(src), "\n") {
				if inQuery.MatchString(line) {
					out = append(out, fmt.Sprintf("%s:%d", rel, i+1))
				}
			}
			return nil
		}
		fset := token.NewFileSet()
		file := fset.AddFile(path, -1, len(src))
		var s scanner.Scanner
		// An error in the file is left to the compiler; the scanner goes
		// on past it.
		s.Init(file, src, nil, 0)
		for {
			pos, tok, lit := s.Scan()
			if tok == token.EOF {
				return nil
			}
			if tok != token.STRING {
				continue
			}
			text, err := strconv.Unquote(lit)
			if err != nil {
				text = lit
			}
			if inQuery.MatchString(text) || leading.MatchString(text) {
				out = append(out, fmt.Sprintf("%s:%d", rel, fset.Position(pos).Line))
			}
		}
	})
	return out, err
}

// walkSource calls f for each Go file other than a test, and each .sql
// file, under root, in the directories nestedDeclarations searches.
func walkSource(root string, f func(path string) error) error {
	return filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == root {
				return nil
			}
			if skipDir(path, d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if (strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go")) || strings.HasSuffix(name, ".sql") {
			return f(path)
		}
		return nil
	})
}

// skipDir reports whether a directory below the app's root is left out of
// the search: the directories kitlint skips, the hidden and underscored
// directories the go command ignores, and nested modules.
func skipDir(path, name string) bool {
	switch {
	case name == ".git", name == "vendor", name == "node_modules", name == "testdata",
		strings.HasPrefix(name, "."), strings.HasPrefix(name, "_"):
		return true
	}
	_, err := os.Stat(filepath.Join(path, "go.mod"))
	return err == nil
}

// unreached decides a run of every check on a table that no test reached,
// once every operation run on the table (ops, by name) is known: unused
// when each was unused and the app's source never names the table, and
// MISSED otherwise. It reports false while an operation run is still to
// come.
func unreached(r *result, ops []string, done map[string]result, root string) (bool, error) {
	if len(ops) == 0 {
		return true, nil
	}
	for _, name := range ops {
		pr, ok := done[name]
		if !ok {
			return false, nil
		}
		if pr.outcome != unused {
			return true, nil
		}
	}
	where, err := namesTable(root, r.table)
	if err != nil {
		return true, err
	}
	if len(where) > 0 {
		if len(where) > 3 {
			where = append(where[:3], "...")
		}
		r.message += fmt.Sprintf(". The app's source names %s at %s, so a page may reach it", r.table, strings.Join(where, ", "))
		return true, nil
	}
	r.outcome = unused
	r.message = fmt.Sprintf("no test reached %s, no run of one operation on %s reached its check, and no Go code outside the tests and no .sql file names %s as a table it queries, so no code path reaches the table. A table kept without a page, such as one left for a rollback, has nothing for the matrix to test; once a page reads or changes %s, this run is judged as any other", r.what(), r.table, r.table, r.table)
	return true, nil
}
