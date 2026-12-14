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

// wordRe matches the table's name as a whole word, in any case and however
// it is quoted: inside a FROM list after a comma, in brackets, after a
// schema, or on a later line than the keyword.
func wordRe(table string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)(?:^|[^a-z0-9_])` + regexp.QuoteMeta(table) + `(?:[^a-z0-9_]|$)`)
}

// sqlRe matches text that reads as SQL that touches records.
var sqlRe = regexp.MustCompile(`(?i)\b(?:select|insert|update|delete|replace|from|join|with)\b`)

// schemaOnlyRe matches a statement that only defines the schema, which
// names a table without reading or changing its records.
var schemaOnlyRe = regexp.MustCompile(`(?i)^\s*(?:create\s+(?:unique\s+)?(?:table|index)|alter\s+table|drop\s+(?:table|index))\b`)

// sqlComments matches a -- comment to the end of its line, which is
// removed before a statement is tested for being schema only.
var sqlComments = regexp.MustCompile(`--[^\n]*`)

// selectRe matches SELECT, which makes a CREATE ... AS SELECT read records.
var selectRe = regexp.MustCompile(`(?i)\bselect\b`)

// statementNames reports the byte offset at which a statement names the
// table as one it queries, or -1. The rule leans towards naming: a
// statement that only defines the schema is the one thing passed over, and
// any other statement that reads as SQL and has the table's name as a word
// counts, so a query the narrower patterns miss keeps the run MISSED.
func statementNames(stmt string, inQuery, leading, word *regexp.Regexp) int {
	if schemaOnlyRe.MatchString(sqlComments.ReplaceAllString(stmt, "")) && !selectRe.MatchString(stmt) {
		return -1
	}
	if loc := inQuery.FindStringIndex(stmt); loc != nil {
		return loc[0]
	}
	if loc := leading.FindStringIndex(stmt); loc != nil {
		return loc[0]
	}
	if sqlRe.MatchString(stmt) {
		if loc := word.FindStringIndex(stmt); loc != nil {
			return loc[0]
		}
	}
	return -1
}

// textNames reports the byte offset at which text, split into statements
// at semicolons, first names the table, or -1.
func textNames(text string, inQuery, leading, word *regexp.Regexp) int {
	at := 0
	for _, stmt := range strings.Split(text, ";") {
		if i := statementNames(stmt, inQuery, leading, word); i >= 0 {
			return at + i
		}
		at += len(stmt) + 1
	}
	return -1
}

// namesTable lists the places in the app's source under root that name the
// table as a table the app queries, as "file:line".
func namesTable(root, table string) ([]string, error) {
	inQuery, leading, word := tableNameRe(table), leadingNameRe(table), wordRe(table)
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
			// The whole file, a statement at a time, so a query whose
			// keyword and table sit on different lines is still seen.
			at := 0
			for _, stmt := range strings.Split(string(src), ";") {
				if i := statementNames(stmt, inQuery, leading, word); i >= 0 {
					out = append(out, fmt.Sprintf("%s:%d", rel, 1+strings.Count(string(src[:at+i]), "\n")))
				}
				at += len(stmt) + 1
			}
			return nil
		}
		fset := token.NewFileSet()
		file := fset.AddFile(path, -1, len(src))
		var s scanner.Scanner
		// An error in the file is left to the compiler; the scanner goes
		// on past it.
		s.Init(file, src, nil, 0)
		// Literals joined with + are one piece of text, so a statement
		// wrapped across them is read whole. Each literal is also read on
		// its own, as before.
		var chain strings.Builder
		var chainPos token.Pos
		var last token.Token
		flush := func() {
			if chain.Len() > 0 && textNames(chain.String(), inQuery, leading, word) >= 0 {
				out = append(out, fmt.Sprintf("%s:%d", rel, fset.Position(chainPos).Line))
			}
			chain.Reset()
		}
		for {
			pos, tok, lit := s.Scan()
			if tok == token.EOF {
				flush()
				return nil
			}
			if tok == token.ADD && last == token.STRING {
				last = tok
				continue
			}
			if tok != token.STRING {
				flush()
				last = tok
				continue
			}
			text, err := strconv.Unquote(lit)
			if err != nil {
				text = lit
			}
			if last != token.ADD || chain.Len() == 0 {
				flush()
				chainPos = pos
			}
			chain.WriteString(text)
			last = tok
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
