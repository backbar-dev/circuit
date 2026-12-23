package testkit

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/backbar-dev/circuit/sqlitex"
)

// MigrationOptions tune Migrations.
type MigrationOptions struct {
	// Rows is how many rows testkit generates in each table before each
	// migration runs. Default 3.
	Rows int
	// Seed, when set, adds the app's own rows to db before the migration
	// next runs. db holds the schema the migrations in applied built, in
	// order. testkit's generated rows are added after.
	Seed func(t *testing.T, db *sql.DB, applied []string, next string)
	// From is the first migration checked, by name or number, such as
	// "0004" or "0004_x.sql": migrations whose names sort before it still
	// run, but are not checked, because they ran on a server before the app
	// adopted the check. Set it once, when the app adopts the check, to the
	// number after its newest migration, and never move it. Default: every
	// migration.
	From string
	// Decisions is the file that records each migration allowed to destroy
	// data, such as "../../design-docs/_index.md", the app's decisions log.
	// It is read only when a migration that loses rows carries the
	// destroys-data marker.
	Decisions string
}

var (
	migrationFile = regexp.MustCompile(`^\d{4}_[a-z0-9_]+\.sql$`)
	// provisionalInSQL is a provisional marker inside a migration, which can
	// never be removed once the migration has merged.
	provisionalInSQL = regexp.MustCompile(`(?:^|[\s#/*<!-])provisional:`)
	// decisionRe is a decision line in the decisions log naming a
	// migration, provisional and hard, or confirmed.
	decisionRe = regexp.MustCompile(`(?:^|[\s#/*<!(-])(provisional:\s*HARD:\s*)?destroys-data:\s*(\d{4}_[a-z0-9_]+\.sql)(?:\s*(?::|—|–|-)\s*|\s+)(\S.*)$`)
)

// Migrations checks every migration in fsys (NNNN_name.sql files at its
// root, the FS sqlitex.Migrate takes) against a database that already holds
// rows. For each migration, testkit builds a fresh database with the
// migrations before it, adds rows to every table (Seed's, then generated
// ones that respect each column's type, NOT NULL, foreign keys, UNIQUE and
// CHECK (col IN (...))), runs the migration, and fails when a table that
// existed lost rows or columns, a column lost values, the rows can no
// longer be read, or the migration fails on a database that holds rows.
//
// The app's other tests start from an empty database, so without this a
// migration that deletes every record passes them all.
//
// A migration that is meant to destroy data passes only when it carries a
// line of its own
//
//	-- destroys-data: <the reason>
//
// and the decisions log (Decisions) has a line naming it. A migration
// that also declares changes-data targets can change only the named
// pre-migration columns; table.* is required to remove rows or a table.
// Its decisions log reason must match the SQL reason. Historical migrations
// with only a destroys-data marker still use the original decision check.
// An unattended build writes the decision as hard to undo:
//
//	provisional: HARD: destroys-data: 0007_new_season.sql: <the reason>
//
// Testkit accepts the provisional decision so the author can test it.
// Kitlint warns and publication remains held until a person confirms it
// by removing "provisional: HARD: ". The marker
// is in the log, not the migration, because a merged migration can never be
// edited.
func Migrations(t *testing.T, fsys fs.FS, o MigrationOptions) {
	t.Helper()
	if o.Rows <= 0 {
		o.Rows = 3
	}
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		t.Fatalf("migrations: %v", err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && migrationFile.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	files := map[string][]byte{}
	for _, n := range names {
		b, err := fs.ReadFile(fsys, n)
		if err != nil {
			t.Fatalf("migrations: %v", err)
		}
		files[n] = b
	}
	for i, n := range names {
		if n < o.From {
			continue
		}
		checkMigration(t, files, names[:i], n, o)
	}
}

// subFS holds the named migrations only.
func subFS(files map[string][]byte, names []string) fs.FS {
	m := fstest.MapFS{}
	for _, n := range names {
		m[n] = &fstest.MapFile{Data: files[n], Mode: 0o644}
	}
	return m
}

func checkMigration(t *testing.T, files map[string][]byte, before []string, next string, o MigrationOptions) {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "migrations.db")
	db, err := sqlitex.Open(path)
	if err != nil {
		t.Fatalf("migrations: %v", err)
	}
	defer db.Close()
	if err := sqlitex.Migrate(ctx, db, subFS(files, before)); err != nil {
		t.Errorf("migrations: %s: the migrations before it fail: %v", next, err)
		return
	}
	if o.Seed != nil {
		o.Seed(t, db, append([]string(nil), before...), next)
	}
	if err := generateRows(ctx, db, o.Rows); err != nil {
		t.Errorf("migrations: %s: %v", next, err)
		return
	}
	pre, err := snapshotTables(ctx, db)
	if err != nil {
		t.Errorf("migrations: %s: reading the seeded rows: %v", next, err)
		return
	}
	for _, tb := range pre {
		if tb.readErr != nil {
			t.Errorf("migrations: %s: reading seeded table %s: %v", next, tb.name, tb.readErr)
			return
		}
		if tb.rows == 0 {
			t.Errorf("migrations: %s: testkit could not add a row to %s before it, so the check cannot see what the migration does to it; add rows for %s in MigrationOptions.Seed", next, tb.name, tb.name)
			return
		}
	}
	if err := sqlitex.Migrate(ctx, db, subFS(files, append(append([]string(nil), before...), next))); err != nil {
		t.Errorf("migrations: %s: fails on a database that holds rows: %v", next, err)
		return
	}
	post, err := snapshotTables(ctx, db)
	if err != nil {
		t.Errorf("migrations: %s: reading the rows after it ran: %v", next, err)
		return
	}
	for _, tb := range post {
		if tb.readErr != nil {
			t.Errorf("migrations: %s: reading migrated table %s: %v", next, tb.name, tb.readErr)
			return
		}
	}
	change, err := sqlitex.ParseMigrationChanges(next, files[next])
	if err != nil {
		t.Errorf("migrations: %s: %v", next, err)
		return
	}
	targets := make(map[string]bool, len(change.Targets))
	for _, target := range change.Targets {
		table, column, _ := strings.Cut(target, ".")
		if st := pre[table]; st == nil || (column != "*" && !slices.Contains(st.columns, column)) {
			t.Errorf("migrations: %s: changes-data target %s was not present before the migration", next, target)
			return
		}
		targets[target] = true
	}
	losses := compareTables(pre, post, nil)
	src := string(files[next])
	if provisionalInSQL.MatchString(src) {
		for _, line := range strings.Split(src, "\n") {
			if provisionalInSQL.MatchString(line) && strings.HasPrefix(strings.TrimSpace(line), "--") {
				t.Errorf("migrations: %s: a provisional decision is written inside the migration, where nobody can remove it once the migration has merged; write it in the decisions log instead, naming %s", next, next)
				break
			}
		}
	}
	// A scoped change can affect real rows missing from the seed.
	if len(losses) == 0 && len(targets) == 0 {
		return
	}
	reason := change.Reason
	if reason == "" {
		t.Errorf("migrations: %s: destroys existing data: %s. If the migration is meant to do this, add the line \"-- destroys-data: <the reason>\" to it, and the line \"provisional: HARD: destroys-data: %s: <the reason>\" to the decisions log, so that a person confirms it before the app is published. If the app has never been deployed, change the migration that made the table instead.", next, strings.Join(losses, "; "), next)
		return
	}
	if len(targets) > 0 {
		if outside := compareTables(pre, post, targets); len(outside) > 0 {
			t.Errorf("migrations: %s: destroys existing data outside changes-data targets: %s", next, strings.Join(outside, "; "))
			return
		}
	}
	decision, err := findDecision(o.Decisions, next)
	if err != nil {
		t.Errorf("migrations: %s: the marker says this destroys existing data, but %v", next, err)
		return
	}
	if len(targets) > 0 && strings.TrimSpace(decisionRe.FindStringSubmatch(decision)[3]) != strings.TrimSpace(reason) {
		t.Errorf("migrations: %s: the hard destroys-data decision reason does not match the SQL marker", next)
		return
	}
	t.Logf("migrations: %s destroys existing data, as its marker says (%s): %s. The decisions log reads: %s", next, reason, strings.Join(losses, "; "), decision)
}

// findDecision returns the decisions log's line naming the migration.
func findDecision(path, name string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("MigrationOptions.Decisions names no decisions log; set it to the app's log and add the line \"provisional: HARD: destroys-data: %s: <the reason>\" there", name)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("the decisions log cannot be read: %v", err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		m := decisionRe.FindStringSubmatch(line)
		if m == nil || m[2] != name {
			continue
		}
		if strings.TrimSpace(m[3]) == "" {
			continue
		}
		return strings.TrimSpace(line), nil
	}
	return "", fmt.Errorf("%s has no line naming it; add \"provisional: HARD: destroys-data: %s: <the reason>\" to it, so that a person confirms it before the app is published", path, name)
}

// --- what the tables hold ---------------------------------------------------

type tableState struct {
	name    string
	rows    int64
	columns []string
	nonNull map[string]int64
	// Counts locate columns by their values, including after a rename.
	// Compare whole rows too. A declared key can be nullable or added later.
	values  map[string]map[string]int
	keys    map[string]int
	primary map[string]bool
	tuples  [][]string
	readErr error
}

// SQLite knows which tables are virtual or shadow tables. A shared
// prefix alone says nothing about who owns an ordinary app table.
func userTables(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT name FROM pragma_table_list
		WHERE "schema" = 'main' AND type = 'table'
		  AND name NOT GLOB 'sqlite_*' AND name <> 'kit_migrations'
		ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		tables = append(tables, name)
	}
	return tables, rows.Err()
}

type column struct {
	name, typ string
	notNull   bool
	hasDflt   bool
	pk        int
	hidden    int
}

func tableColumns(ctx context.Context, db *sql.DB, table string) ([]column, error) {
	rows, err := db.QueryContext(ctx, `SELECT name, type, "notnull", dflt_value IS NOT NULL, pk, hidden FROM pragma_table_xinfo(?)`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []column
	for rows.Next() {
		var c column
		if err := rows.Scan(&c.name, &c.typ, &c.notNull, &c.hasDflt, &c.pk, &c.hidden); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func snapshotTables(ctx context.Context, db *sql.DB) (map[string]*tableState, error) {
	names, err := userTables(ctx, db)
	if err != nil {
		return nil, err
	}
	out := map[string]*tableState{}
	for _, n := range names {
		st := &tableState{name: n, nonNull: map[string]int64{}, values: map[string]map[string]int{}}
		out[n] = st
		cols, err := tableColumns(ctx, db, n)
		if err != nil {
			st.readErr = err
			continue
		}
		for _, c := range cols {
			if c.hidden != 1 {
				st.columns = append(st.columns, c.name)
			}
		}
		st.readErr = st.readValues(ctx, db, cols)
	}
	return out, nil
}

// readValues records every cell, including NULL, and the primary keys. Type
// tags distinguish SQLite storage classes, and hex preserves embedded NULs.
func (st *tableState) readValues(ctx context.Context, db *sql.DB, cols []column) error {
	var selected []string
	var primary []column
	for _, c := range cols {
		if c.pk > 0 {
			primary = append(primary, c)
		}
	}
	sort.Slice(primary, func(i, j int) bool { return primary[i].pk < primary[j].pk })
	names := append([]string(nil), st.columns...)
	st.primary = make(map[string]bool, len(primary))
	st.keys = map[string]int{}
	for _, c := range primary {
		names = append(names, c.name)
		st.primary[c.name] = true
	}
	for _, c := range names {
		q := quoteIdent(c)
		selected = append(selected, "CASE typeof("+q+") WHEN 'null' THEN '' WHEN 'text' THEN 't:'||hex("+q+
			") WHEN 'blob' THEN 'b:'||hex("+q+") WHEN 'real' THEN 'r:'||printf('%!.26g', "+q+") ELSE 'i:'||quote("+q+") END")
	}
	rows, err := db.QueryContext(ctx, "SELECT "+strings.Join(selected, ", ")+" FROM "+quoteIdent(st.name))
	if err != nil {
		return err
	}
	defer rows.Close()
	vals := make([]string, len(names))
	dest := make([]any, len(names))
	for i := range vals {
		dest[i] = &vals[i]
	}
	for _, c := range st.columns {
		st.values[c] = map[string]int{}
	}
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return err
		}
		st.rows++
		st.tuples = append(st.tuples, slices.Clone(vals[:len(st.columns)]))
		key := strings.Join(vals[len(st.columns):], "|")
		if len(primary) > 0 {
			st.keys[key]++
		}
		for i, c := range st.columns {
			st.values[c][vals[i]]++
			if vals[i] != "" {
				st.nonNull[c]++
			}
		}
	}
	return rows.Err()
}

func preservesValues(after, before map[string]int) bool {
	for value, count := range before {
		if after[value] < count {
			return false
		}
	}
	return true
}

// Compare complete rows on the retained columns. Encoded cells never
// contain '|'. Counts preserve duplicate rows even without a primary key.
func projectedRows(rows [][]string, columns []int) map[string]int {
	counts := make(map[string]int, len(rows))
	values := make([]string, len(columns))
	for _, row := range rows {
		for i, column := range columns {
			values[i] = row[column]
		}
		counts[strings.Join(values, "|")]++
	}
	return counts
}

// compareTables lists what the migration lost.
func compareTables(pre, post map[string]*tableState, targets map[string]bool) []string {
	var losses []string
	var names []string
	for n := range pre {
		names = append(names, n)
	}
	sort.Strings(names)
	renamedTo := map[string]bool{}
	for _, n := range names {
		b := pre[n]
		if targets[n+".*"] {
			continue
		}
		a, ok := post[n]
		if !ok {
			// A rename: a table that is new holds every row and value.
			found := ""
			var cands []string
			for m := range post {
				cands = append(cands, m)
			}
			sort.Strings(cands)
			for _, m := range cands {
				if _, existed := pre[m]; existed || renamedTo[m] {
					continue
				}
				if post[m].readErr == nil && post[m].rows >= b.rows && len(compareTableValues(b, post[m], targets)) == 0 {
					found = m
					break
				}
			}
			if found == "" {
				losses = append(losses, fmt.Sprintf("the table %s, which held %d rows, is gone", n, b.rows))
				continue
			}
			renamedTo[found] = true
			a = post[found]
		}
		if a.readErr != nil {
			losses = append(losses, fmt.Sprintf("the rows of %s can no longer be read (%v)", n, a.readErr))
			continue
		}
		if a.rows < b.rows {
			// Lost rows take their values with them; the columns are not
			// listed again.
			losses = append(losses, fmt.Sprintf("%s held %d rows and now holds %d", n, b.rows, a.rows))
			continue
		}
		losses = append(losses, compareTableValues(b, a, targets)...)
	}
	return losses
}

func compareTableValues(before, after *tableState, targets map[string]bool) []string {
	var losses []string
	if !preservesValues(after.keys, before.keys) {
		losses = append(losses, fmt.Sprintf("the table %s no longer preserves its existing primary keys", before.name))
	}
	var oldColumns, newColumns, removed []int
	var names []string
	used := make([]bool, len(after.columns))
	for i, c := range before.columns {
		j := slices.Index(after.columns, c)
		if j >= 0 {
			used[j] = true
		}
		if targets[before.name+"."+c] && !before.primary[c] {
			continue
		}
		names = append(names, before.name+"."+c)
		if j < 0 {
			removed = append(removed, i)
			continue
		}
		oldColumns = append(oldColumns, i)
		newColumns = append(newColumns, j)
		if after.nonNull[c] < before.nonNull[c] {
			losses = append(losses, fmt.Sprintf("the column %s.%s held %d values and now holds %d", before.name, c, before.nonNull[c], after.nonNull[c]))
		} else if !preservesValues(after.values[c], before.values[c]) {
			losses = append(losses, fmt.Sprintf("the column %s.%s no longer preserves its existing values", before.name, c))
		}
	}
	if len(losses) == 0 && !preservesValues(projectedRows(after.tuples, newColumns), projectedRows(before.tuples, oldColumns)) {
		losses = append(losses, fmt.Sprintf("the table %s no longer preserves its existing row tuples (%s)", before.name, strings.Join(names, ", ")))
	}
	// Try renames against the rows already matched. Two columns can have
	// the same counts but assign their values to different records.
	for _, i := range removed {
		c := before.columns[i]
		oldColumns = append(oldColumns, i)
		want := projectedRows(before.tuples, oldColumns)
		found := false
		for j, next := range after.columns {
			if used[j] || !preservesValues(after.values[next], before.values[c]) {
				continue
			}
			columns := append(newColumns, j)
			if preservesValues(projectedRows(after.tuples, columns), want) {
				newColumns = columns
				found, used[j] = true, true
				break
			}
		}
		if !found {
			oldColumns = oldColumns[:len(oldColumns)-1]
			losses = append(losses, fmt.Sprintf("the column %s.%s, which held %d values, is gone", before.name, c, before.nonNull[c]))
		}
	}
	return losses
}
