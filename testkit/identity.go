// Package testkit tests what happens inside an app's pages: which records
// each kind of person may read, change and list. kitgate already proves,
// through the real gateway, who may open each page; testkit drives the
// app's http.Handler in process, so the whole matrix runs in seconds.
//
// The app keeps its access matrix in design-docs/access-matrix.md, a
// Markdown table published with its design docs, which the person who
// owns the app can read and approve. Actions run down the
// side in plain words, each tagged with an id in backticks, and the six
// fixture identities run across. A cell reads yes, no or own: own means
// allowed on the person's own record and refused on anyone else's.
//
// The app's test registers one Action per row id. Run fails when a row has
// no Action or an Action has no row, so the matrix and the tests cannot
// drift apart, and then adds the tampering cases to every action without the
// author writing them: another person's record, a record that does not
// exist (which must answer exactly as another person's record does), forged
// owner fields in the form, the same requests as htmx partials, and a check
// that no response carries a marker from a record its reader may not see.
package testkit

import (
	"context"
	"net"
	"net/http"
	"os"
	"strings"

	"github.com/backbar-dev/circuit/gateway"
	"github.com/backbar-dev/circuit/internal/verified"
)

// The six fixture identities, by the key each has in the matrix.
const (
	// Owner is a signed-in person holding the app's ordinary roles.
	Owner = "owner"
	// Peer is another signed-in person with the same roles as Owner.
	Peer = "peer"
	// Admin is a signed-in person who also holds the administrator role.
	Admin = "admin"
	// Anonymous is a visitor who is not signed in. The gateway sends no
	// identity.
	Anonymous = "anonymous"
	// Network is a network reader: a request the sign-in service admitted
	// from a network granted to the copy, with nobody signed in and no role
	// (A3).
	Network = "network"
	// Card is a break-glass card's session.
	Card = "card"
)

// Keys lists the identities in the order the matrix's columns take.
var Keys = []string{Owner, Peer, Admin, Anonymous, Network, Card}

// Identity is one fixture identity.
type Identity struct {
	// Key is the identity's key in the matrix, such as "owner".
	Key string
	// Email is the address the gateway sends, or "" for an identity that
	// names nobody.
	Email string
	// Roles are the roles the gateway sends.
	Roles []string
	// CardNumber is the break-glass card's number, which the sign-in service
	// sends after "card:" in Remote-User, for Card. The card's label stays
	// at the sign-in service and is never sent (A3).
	CardNumber string
}

// Named reports whether the identity is a signed-in person, who can own
// records.
func (i Identity) Named() bool { return i.Email != "" }

// ProxyAddress is the proxy's address that Run supplies as
// BACKBAR_PROXY_ADDRESS when the test has not set it. It is in a range
// reserved for documentation, and differs from httptest's own client
// address, so a request that Sign has not touched is not the proxy's.
const ProxyAddress = "192.0.2.2"

// Sign sets the identity headers the gateway would send, after deleting any
// the request already carries, and sends the request from the proxy's
// address, BACKBAR_PROXY_ADDRESS, as every request through the proxy is.
func (i Identity) Sign(r *http.Request) {
	gateway.StripHeaders(r)
	if a := strings.TrimSpace(os.Getenv(gateway.EnvProxyAddress)); a != "" {
		r.RemoteAddr = net.JoinHostPort(a, "41000")
	}
	// The forms of A3: a card is "card:" and its number in Remote-User with
	// no address, and a network reader has no user, address or role.
	switch {
	case i.Key == Anonymous:
		return
	case i.CardNumber != "":
		r.Header.Set(gateway.HeaderUser, "card:"+i.CardNumber)
		r.Header.Set(gateway.HeaderReader, gateway.ReaderCard)
	case i.Email != "":
		r.Header.Set(gateway.HeaderEmail, i.Email)
		r.Header.Set(gateway.HeaderUser, i.Email)
		r.Header.Set(gateway.HeaderReader, gateway.ReaderPerson)
	default:
		r.Header.Set(gateway.HeaderReader, gateway.ReaderNetwork)
	}
	if len(i.Roles) > 0 {
		r.Header.Set(gateway.HeaderRoles, strings.Join(i.Roles, ","))
	}
}

// Gateway returns the identity as the router would attach it, for seeding
// records through the app's own store.
func (i Identity) Gateway() gateway.Identity {
	g := gateway.Identity{Email: i.Email, Name: i.Email, Card: i.CardNumber, Roles: append([]string(nil), i.Roles...)}
	switch {
	case i.CardNumber != "":
		g.Reader = gateway.ReaderCard
	case i.Email != "":
		g.Reader = gateway.ReaderPerson
	case i.Key == Network:
		g.Reader = gateway.ReaderNetwork
	}
	return g
}

// Context returns ctx carrying the identity, as a handler would receive it.
func (i Identity) Context(ctx context.Context) context.Context {
	if i.Key == Anonymous {
		return ctx
	}
	g := i.Gateway()
	return verified.MarkForTest(gateway.WithIdentity(ctx, g), g.Email, g.Card, g.Roles)
}

// Identities builds the six fixture identities. userRoles are the roles
// Owner and Peer hold (default user), adminRole the role Admin holds besides
// them (default admin), and cardRole the one role the card holds (default
// user).
func Identities(userRoles []string, adminRole, cardRole string) map[string]Identity {
	if len(userRoles) == 0 {
		userRoles = []string{gateway.RoleUser}
	}
	if adminRole == "" {
		adminRole = "admin"
	}
	if cardRole == "" {
		cardRole = gateway.RoleUser
	}
	adminRoles := append(append([]string(nil), userRoles...), adminRole)
	return map[string]Identity{
		Owner:     {Key: Owner, Email: "owner@example.org", Roles: append([]string(nil), userRoles...)},
		Peer:      {Key: Peer, Email: "peer@example.org", Roles: append([]string(nil), userRoles...)},
		Admin:     {Key: Admin, Email: "admin@example.org", Roles: adminRoles},
		Anonymous: {Key: Anonymous},
		Network:   {Key: Network},
		Card:      {Key: Card, CardNumber: "1001", Roles: []string{cardRole}},
	}
}
