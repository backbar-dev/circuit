package backbar

import (
	"path/filepath"
	"strings"
	"testing"
)

// complete-r15 is #30's complete example with revision 15's rewrite (B15),
// which moves the approve action out of /requests/**. It goes when #30's
// revision 15 head is pinned.
func TestManifestFromComplete(t *testing.T) {
	f, err := Load("testdata/complete-r15.backbar.yaml")
	if err != nil {
		t.Fatal(err)
	}
	m, err := f.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	if !m.FromBackbarFile() || m.Name != "requests" || m.Subdomain != "requests" || m.Port != 8080 || m.DataClass != "personal" {
		t.Fatalf("manifest %+v", m)
	}
	if len(m.Roles) != 1 || m.Roles[0].Name != "admin" || m.Roles[0].Label != "Approver" {
		t.Fatalf("roles %+v", m.Roles)
	}
	if hs := m.Hosts(); len(hs) != 1 || hs[0] != "api.bom.gov.au" {
		t.Fatalf("hosts %v", hs)
	}
	if len(m.Webhooks) != 1 || m.Webhooks[0].Path != "/hooks/mail" {
		t.Fatalf("webhooks %+v", m.Webhooks)
	}
	if len(m.Members) != 1 || m.Members[0] != "volunteers" {
		t.Fatalf("members %v", m.Members)
	}
	if m.Email == nil || m.Email.Purpose == "" {
		t.Fatal("email lost")
	}
}

func TestManifestFromEveryValidExample(t *testing.T) {
	valid, _ := filepath.Glob("testdata/examples/valid/*.backbar.yaml")
	for _, p := range valid {
		f, err := Load(p)
		if err != nil {
			continue // a third-party product, refused above
		}
		if _, err := f.Manifest(); err != nil {
			t.Errorf("%s: %v", filepath.Base(p), err)
		}
	}
}

func TestManifestCardPagesAndRecords(t *testing.T) {
	f, err := parse(t, `roles: [{ name: oncall, label: On call, card: true }]
routes:
  - { path: /, methods: [GET], who: user }
  - { path: /today, methods: [GET], who: oncall, readers: [person, card], card_page: "Today's list" }
circuit:
  records:
    - { table: notes, label: Notes, owner: owner_email, read: private, change: private }
`)
	if err != nil {
		t.Fatal(err)
	}
	m, err := f.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	if len(m.CardPages) != 1 || m.CardPages[0].Path != "/today" || m.CardPages[0].Label != "Today's list" {
		t.Fatalf("card pages %+v", m.CardPages)
	}
	if r, ok := m.RecordFor("notes"); !ok || r.Owner != "owner_email" {
		t.Fatalf("records %+v", m.Records)
	}
}

func TestManifestMessagesNameBackbarYAML(t *testing.T) {
	f, err := parse(t, `routes:
  - { path: /, methods: [GET], who: user }
circuit:
  records:
    - { table: notes, label: Notes, read: private, change: private }
`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.Manifest()
	if err == nil || !strings.Contains(err.Error(), "backbar.yaml: ") {
		t.Fatalf("a private table with no owner column: %v", err)
	}
}
