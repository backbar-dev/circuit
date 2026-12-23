package sqlitex

import (
	"strings"
	"testing"
)

func TestMigrationChangesJSON(t *testing.T) {
	const source = `-- changes-data: requests.status
-- destroys-data: replace obsolete status values
-- changes-data: legacy.*
SELECT 'first line
-- changes-data: hidden.string
';
/*
-- changes-data: hidden.comment
*/
`
	var definition Definition
	for _, migration := range []struct {
		name, source, reason string
	}{
		{"0001_init.sql", "SELECT 1;", ""},
		{"0002_historical.sql", "-- destroys-data: \n-- destroys-data: historical decision\n-- destroys-data: legacy detail\nSELECT 2;", "historical decision"},
		{"0003_update.sql", source, "replace obsolete status values"},
	} {
		change, err := ParseMigrationChanges(migration.name, []byte(migration.source))
		if err != nil {
			t.Fatal(err)
		}
		if change.Reason != migration.reason {
			t.Fatalf("%s reason = %q, want %q", migration.name, change.Reason, migration.reason)
		}
		definition.Migrations = append(definition.Migrations, change)
	}

	got, err := definition.ChangesJSON()
	if err != nil {
		t.Fatal(err)
	}
	const want = `[{"migration":"0003_update.sql","sha256":"27b12957a19bda1a076cafd2c8286577f6c15d6ee3efc16edc8b5dc17fcb3ad5","targets":["legacy.*","requests.status"]}]`
	if string(got) != want {
		t.Fatalf("ChangesJSON() = %s, want %s", got, want)
	}
}

func TestParseMigrationChangesRejectsInvalidDeclarations(t *testing.T) {
	const reason = "-- destroys-data: replace obsolete status values\n"
	for _, tc := range []struct {
		name, source, wantError string
	}{
		{"malformed", reason + "-- changes-data: requests", "needs a distinct table.column or table.*"},
		{"overly broad", reason + "-- changes-data: *.*", "needs a distinct table.column or table.*"},
		{"duplicate", reason + "-- changes-data: requests.status\n-- changes-data: requests.status", "needs a distinct table.column or table.*"},
		{"missing reason", "-- changes-data: requests.status", "needs a destroys-data reason"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseMigrationChanges("0001_update.sql", []byte(tc.source))
			if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("ParseMigrationChanges() error = %v, want %q", err, tc.wantError)
			}
		})
	}
}

func TestMigrationChangesReportsMisspeltMarkers(t *testing.T) {
	for _, tc := range []struct{ declaration, repair string }{
		{"-- change-data: requests.status", "-- changes-data: table.column"},
		{"-- chnages-data: requests.status", "-- changes-data: table.column"},
		{"  -- changes_data: requests.status", "-- changes-data: table.column"},
		{"-- changes-data requests.status", "-- changes-data: table.column"},
		{"-- changes-data : requests.status", "-- changes-data: table.column"},
		{"-- DESTROYS-DATA: replace obsolete status values", "-- destroys-data: <reason>"},
		{"-- destroy-data: replace obsolete status values", "-- destroys-data: <reason>"},
		{"-- destroys-data", "-- destroys-data: <reason>"},
	} {
		t.Run(tc.declaration, func(t *testing.T) {
			_, err := ParseMigrationChanges("0002_update.sql", []byte(tc.declaration+"\nSELECT 1;"))
			if err == nil || !strings.Contains(err.Error(), "0002_update.sql") || !strings.Contains(err.Error(), tc.repair) {
				t.Fatalf("ParseMigrationChanges() error = %v, want a repair showing %q", err, tc.repair)
			}
		})
	}
}

func TestMigrationChangesIgnoresOrdinaryCommentsAndQuotedSQL(t *testing.T) {
	const source = `-- change data in the next release
-- revision-date: next January
-- sample: use -- change-data: requests.status
SELECT 'sample
-- change-data: hidden.string
';
/*
-- destroy-data: hidden reason
*/
`
	change, err := ParseMigrationChanges("0001_old.sql", []byte(source))
	if err != nil || len(change.Targets) != 0 || change.Reason != "" {
		t.Fatalf("ParseMigrationChanges() = %+v, %v", change, err)
	}
}
