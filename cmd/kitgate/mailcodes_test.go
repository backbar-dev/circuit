package main

import (
	"reflect"
	"testing"
)

func TestMailedCodesReadsJSONAndTextLogs(t *testing.T) {
	logs := `auth-1  | {"time":"2026-12-14T02:10:00Z","level":"INFO","msg":"[email:log]","to":"boss@admins.example","subject":"26167294 is your sign-in code","text":"..."}
auth-1  | time=2026-12-14T02:10:01Z level=INFO msg=[email:log] to=boss@admins.example subject="11223344 is your sign-in code" text=...
auth-1  | {"time":"2026-12-14T02:10:02Z","level":"INFO","msg":"[email:log]","to":"other@admins.example","subject":"99999999 is your sign-in code"}
auth-1  | {"time":"2026-12-14T02:10:03Z","level":"INFO","msg":"[email:log]","to":"boss@admins.example","subject":"55667788 is your sign-in code"}
`
	got := mailedCodes(logs, "boss@admins.example")
	want := []string{"26167294", "11223344", "55667788"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("mailedCodes = %v, want %v", got, want)
	}
	if got := mailedCodes(logs, "nobody@admins.example"); len(got) != 0 {
		t.Fatalf("codes for an address that was mailed nothing: %v", got)
	}
}
