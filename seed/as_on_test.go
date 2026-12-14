//go:build kitseed || kittest

package seed_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/backbar-dev/circuit/gateway"
	"github.com/backbar-dev/circuit/internal/verified"
	"github.com/backbar-dev/circuit/manifest"
	"github.com/backbar-dev/circuit/ownership"
	"github.com/backbar-dev/circuit/seed"
	"github.com/backbar-dev/circuit/sqlitex"
)

const head = "name: demo\ntitle: Demo\nsubdomain: demo\ndata_class: personal\n"

var person = gateway.Identity{Email: "seed@example.org", Roles: []string{"user"}}

// A seeding command acts as a person through seed.As: Create takes the
// owner from the context, and a context built with gateway.WithIdentity
// alone names nobody.
func TestAsSeedsAnApp(t *testing.T) {
	t.Setenv(gateway.EnvAssertion, "enforce")
	db, err := sqlitex.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE notes (id INTEGER PRIMARY KEY, author_email TEXT NOT NULL, body TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	m, err := manifest.Parse([]byte(head + "records:\n  - {table: notes, label: Notes, owner: author_email, read: private, change: private}\n"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := ownership.New(context.Background(), db, m)
	if err != nil {
		t.Fatal(err)
	}
	ctx := seed.As(context.Background(), person)
	g, err := p.Create(ctx, "notes")
	if err != nil {
		t.Fatalf("Create as the seeded person: %v", err)
	}
	if owner, err := g.Owner("notes"); err != nil || owner != person.Email {
		t.Errorf("owner %q, %v", owner, err)
	}
	if _, err := p.Create(gateway.WithIdentity(context.Background(), person), "notes"); err == nil {
		t.Error("an identity without the verified mark created a record")
	}
}

// As marks the context with the person the identity names and a token.
func TestAsMarksThePerson(t *testing.T) {
	ctx := seed.As(context.Background(), person)
	email, _, roles, ok := verified.Person(ctx)
	if !ok || email != person.Email || len(roles) != 1 || roles[0] != "user" || verified.Token(ctx) == nil {
		t.Errorf("verified person %q %v (marked %t), token %v", email, roles, ok, verified.Token(ctx))
	}
}
