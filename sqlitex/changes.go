package sqlitex

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// MigrationChanges identifies a migration by its name and exact file bytes.
// Only its explicitly named targets may change existing data in a rehearsal.
// The reason belongs in the SQL and the decision log, never the image label.
type MigrationChanges struct {
	Migration string   `json:"migration"`
	SHA256    string   `json:"sha256"`
	Targets   []string `json:"targets,omitempty"`
	Reason    string   `json:"-"`
}

var dataMarker = regexp.MustCompile(`^\s*--\s*(destroys-data|changes-data):\s*(.*?)\s*$`)
var changeTarget = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*\.([a-zA-Z_][a-zA-Z0-9_]*|\*)$`)

// ParseMigrationChanges reads a separate -- changes-data: table.column line
// for each intended change, using the names before the migration. Only a
// table.* target covers removal of rows or a table. A historical reason alone
// confers no permission to change data.
func ParseMigrationChanges(name string, source []byte) (MigrationChanges, error) {
	if !migrationName.MatchString(name) {
		return MigrationChanges{}, fmt.Errorf("sqlitex: invalid migration name %q", name)
	}
	m := MigrationChanges{Migration: name, SHA256: fmt.Sprintf("%x", sha256.Sum256(source))}
	for _, line := range commentLines(string(source)) {
		parts := dataMarker.FindStringSubmatch(line)
		if parts == nil {
			continue
		}
		value := strings.TrimSpace(parts[2])
		if parts[1] == "destroys-data" {
			// The original checker read the first non-empty reason.
			// Previously merged migrations must stay byte-for-byte intact.
			if m.Reason == "" {
				m.Reason = value
			}
			continue
		}
		if !changeTarget.MatchString(value) || slices.Contains(m.Targets, value) {
			return MigrationChanges{}, fmt.Errorf("%s needs a distinct table.column or table.* on each changes-data line, got %q", name, value)
		}
		m.Targets = append(m.Targets, value)
	}
	if len(m.Targets) > 0 && m.Reason == "" {
		return MigrationChanges{}, fmt.Errorf("%s needs a destroys-data reason for its changes-data targets", name)
	}
	slices.Sort(m.Targets)
	return m, nil
}

// commentLines returns the lines of src that begin outside a string
// literal, a quoted identifier and a block comment.
func commentLines(src string) []string {
	var out []string
	var quote byte
	block := false
	lines := strings.Split(src, "\n")
	for _, line := range lines {
		if quote == 0 && !block {
			out = append(out, line)
		}
		for i := 0; i < len(line); i++ {
			c := line[i]
			switch {
			case block:
				if c == '*' && i+1 < len(line) && line[i+1] == '/' {
					block = false
					i++
				}
			case quote != 0:
				if c == quote {
					if quote != ']' && i+1 < len(line) && line[i+1] == quote {
						i++
					} else {
						quote = 0
					}
				}
			case c == '-' && i+1 < len(line) && line[i+1] == '-':
				i = len(line) // the rest of the line is a comment
			case c == '/' && i+1 < len(line) && line[i+1] == '*':
				block = true
				i++
			case c == '\'' || c == '"' || c == '`':
				quote = c
			case c == '[':
				quote = ']'
			}
		}
	}
	return out
}
