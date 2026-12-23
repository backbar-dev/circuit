package sqlitex

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

func valuesDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`CREATE TABLE "request log" (id INTEGER PRIMARY KEY, "state" TEXT, title TEXT)`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO "request log" (state, title) VALUES (?, ?), (?, ?), (?, ?)`, "submitted", "wheel", "in_progress", "ramp", nil, "legacy nullable"); err != nil {
		db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestCheckedValuesCanonicalCopy(t *testing.T) {
	db := valuesDB(t)
	input := []AllowedValues{{Table: "request log", Column: "state", Values: []string{"in_progress", "submitted"}}}
	got, err := checkedValues(context.Background(), db, input)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || strings.Join(got[0].Values, ",") != "in_progress,submitted" {
		t.Fatalf("checked values = %#v", got)
	}
	if input[0].Values[0] != "in_progress" || input[0].Values[1] != "submitted" {
		t.Fatalf("input was mutated: %#v", input)
	}
	empty, err := checkedValues(context.Background(), db, nil)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty result = %#v, %v", empty, err)
	}
}

func TestCheckedValuesRejectsInvalidDefinitionsAndRows(t *testing.T) {
	db := valuesDB(t)
	cases := []struct {
		name string
		sets []AllowedValues
	}{
		{"empty set", []AllowedValues{{Table: "request log", Column: "state"}}},
		{"duplicate values", []AllowedValues{{Table: "request log", Column: "state", Values: []string{"submitted", "submitted"}}}},
		{"duplicate column", []AllowedValues{{Table: "request log", Column: "state", Values: []string{"submitted"}}, {Table: "REQUEST LOG", Column: "STATE", Values: []string{"submitted"}}}},
		{"missing table", []AllowedValues{{Table: "missing", Column: "state", Values: []string{"submitted"}}}},
		{"missing column", []AllowedValues{{Table: "request log", Column: "missing", Values: []string{"submitted"}}}},
		{"non text column", []AllowedValues{{Table: "request log", Column: "id", Values: []string{"1"}}}},
		{"unknown stored value", []AllowedValues{{Table: "request log", Column: "state", Values: []string{"submitted"}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := checkedValues(context.Background(), db, tc.sets)
			if err == nil {
				t.Fatal("checkedValues succeeded")
			}
			if strings.Contains(err.Error(), "in_progress") || strings.Contains(err.Error(), "wheel") {
				t.Fatalf("error exposed row content: %v", err)
			}
		})
	}
}

func TestCheckValuesThinWrapper(t *testing.T) {
	if err := CheckValues(context.Background(), valuesDB(t), []AllowedValues{{Table: "request log", Column: "state", Values: []string{"in_progress", "submitted"}}}); err != nil {
		t.Fatal(err)
	}
}
