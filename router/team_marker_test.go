package router

import (
	"strings"
	"testing"
)

const teamMarkerLine = "# scaffold-team -- the gateway signs the person's team in the identity note\n"

// An app that declares teams carries the marker from which the server's
// role renderer writes "@team", without which the gateway signs no team and
// every visitor finds no team open. The server reads the exact form
// "# scaffold-team -- <why>", above the site block.
func TestCaddyTeamMarker(t *testing.T) {
	site := Site{Name: "notes", Host: "notes.{$DOMAIN}", Teams: true}
	out, err := signedSnippet(t, "notes", true, site)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(out, teamMarkerLine) != 1 || strings.Index(out, teamMarkerLine) > strings.Index(out, "notes.{$DOMAIN} {") {
		t.Fatalf("one team marker above the site block, please:\n%s", out)
	}
	site.Teams = false
	if out, _ := signedSnippet(t, "notes", true, site); strings.Contains(out, "scaffold-team") {
		t.Fatalf("an app without teams carries the marker:\n%s", out)
	}
}

// The server refuses a team app with no gated route, a card role or a card
// page, so the snippet is refused here first.
func TestCaddyTeamRefusals(t *testing.T) {
	if _, err := signedSnippet(t, "notes", false, Site{Name: "notes", Host: "notes.{$DOMAIN}", Teams: true}); err == nil || !strings.Contains(err.Error(), "teams") {
		t.Errorf("an all-public team app: %v", err)
	}
	roles := []RoleDecl{{Name: "emergency", Label: "Emergency", Card: true}}
	if _, err := signedSnippet(t, "notes", true, Site{Name: "notes", Host: "notes.{$DOMAIN}", Teams: true, Roles: roles}); err == nil || !strings.Contains(err.Error(), "card role") {
		t.Errorf("a team app with a card role: %v", err)
	}
	pages := []CardPage{{Path: "/notes", Label: "Notes"}}
	if _, err := signedSnippet(t, "notes", true, Site{Name: "notes", Host: "notes.{$DOMAIN}", Teams: true, CardPages: pages}); err == nil || !strings.Contains(err.Error(), "card page") {
		t.Errorf("a team app with a card page: %v", err)
	}
}
