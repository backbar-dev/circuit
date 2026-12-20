// Package gateway reads the identity that the platform's sign-in gateway
// passes to an app.
//
// Caddy asks the gateway about every request to a gated route, naming the
// app and the role the route needs (import role "<app>" "<role>"). When the
// person holds that role, the gateway answers with these headers, which Caddy
// copies onto the request it forwards to the app, after deleting any copies
// the client sent:
//
//	Remote-User    the signed-in address, or "card:" and a card's number
//	Remote-Email   the signed-in address, empty for a card or a network
//	Remote-Roles   a comma-separated set: the roles the person holds in this
//	               app, such as "user" or "admin"
//	Remote-Assertion
//	               a short-lived token the gateway signs, whose claims repeat
//	               the three headers above for this app (see assertion.go)
//
// The gateway's admin pages decide who holds each role: a domain group, a
// list, named people, a break-glass card, a network or guests. A role given
// to a network admits a request with no signed-in person, so Remote-Email is
// then empty and only Remote-Roles is set. A break-glass card's session sends
// "card:" and the card's number in Remote-User, with Remote-Email empty
// (Machine's spec, A3): the kit reads it as a card, with no address, holding
// one role, user or one of the app's card roles. The card's label stays at
// the gateway.
//
// The headers are trustworthy only because Caddy is the sole way into the
// container and Caddy replaces them. An app therefore reads them only on
// gated routes; on a public or webhook route the router deletes them before
// the handler runs (see package router). With GATEWAY_ASSERTION set to
// enforce, the router also refuses a gated request unless Remote-Assertion
// verifies against the gateway's published keys and repeats the headers
// exactly, so a request that reaches the container some other way cannot
// pass as anyone (see Verifier).
package gateway

import (
	"context"
	"errors"
	"net/http"
	"net/mail"
	"regexp"
	"strings"
)

// RoleUser is the role every app has. The gateway admits a person who holds
// any of the app's roles wherever the user role is needed.
const RoleUser = "user"

// Header names, exported so tests and the dev stand-in use the same spelling.
const (
	HeaderUser  = "Remote-User"
	HeaderEmail = "Remote-Email"
	HeaderRoles = "Remote-Roles"
	// HeaderTenant and HeaderTeam name the team headers of the releases
	// before teams were removed from Backbar. Interlock never sends either,
	// nothing reads them, and the router deletes both on every route, so a
	// copy sent by a client can never be mistaken for something the gateway
	// said.
	HeaderTenant = "Remote-Tenant"
	HeaderTeam   = "Remote-Team"
	// HeaderGroups is the header older gateways sent. The current gateway
	// sends it empty; it is deleted on public routes and never read.
	HeaderGroups = "Remote-Groups"
)

// RoleNameRe is the shape of a role name, as the gateway's manifest accepts
// it.
var RoleNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// Identity is who the gateway says is making the request.
type Identity struct {
	// Email is the signed-in address, lower-cased. It is empty when the
	// request was admitted by a role given to a network, with nobody signed
	// in, and for a break-glass card; see Named.
	Email string
	Name  string
	// Card is the number of the break-glass card whose session made the
	// request, in decimal, or "". A card names no person: it holds exactly one role, the
	// user role or a card role, Named is false, and the label must never be
	// stored as an address.
	Card string
	// Roles are the roles the person holds in this app, lower-cased, in the
	// order sent. A request admitted by the gateway always holds at least
	// one.
	Roles []string
	// Reader is the kind of reader the gateway admitted, from the signed
	// assertion: person, network or card. It is empty when the assertion
	// was not checked or did not verify.
	Reader string
	// Dev is true when the identity came from the local dev stand-in, which
	// exists only in binaries built with the "dev" tag.
	Dev bool
}

// Errors returned by FromRequest. Each means the request must be refused.
var (
	ErrNoIdentity     = errors.New("gateway: no identity on request")
	ErrRepeatedHeader = errors.New("gateway: identity header sent more than once")
	ErrBadRole        = errors.New("gateway: Remote-Roles holds a name that is not a role")
	ErrBadEmail       = errors.New("gateway: Remote-Email is not a single address")
)

// CardPrefix marks a break-glass card's session in Remote-User: "card:"
// and the card's number.
const CardPrefix = "card:"

// IsCardUser reports whether a Remote-User value, or an assertion's sub,
// names a card: it begins "card:", in any case.
func IsCardUser(user string) bool {
	return len(user) >= len(CardPrefix) && strings.EqualFold(user[:len(CardPrefix)], CardPrefix)
}

// FromRequest parses the identity headers. It refuses a request that carries
// more than one value for any of them, rather than picking one: Caddy sets
// each exactly once, so a second value means something else added it.
func FromRequest(r *http.Request) (Identity, error) {
	for _, h := range []string{HeaderUser, HeaderEmail, HeaderRoles} {
		if len(r.Header.Values(h)) > 1 {
			return Identity{}, ErrRepeatedHeader
		}
	}
	raw := strings.TrimSpace(r.Header.Get(HeaderEmail))
	user := strings.TrimSpace(r.Header.Get(HeaderUser))
	roles := strings.TrimSpace(r.Header.Get(HeaderRoles))
	if raw == "" && roles == "" {
		if id, ok := devIdentity(r); ok {
			return id, nil
		}
		return Identity{}, ErrNoIdentity
	}
	if IsCardUser(user) {
		// A card carries no address. An address beside a card's
		// Remote-User means the headers did not come from the gateway.
		if raw != "" {
			return Identity{}, ErrBadEmail
		}
		return parseCard(user[len(CardPrefix):], roles)
	}
	return parse(strings.ToLower(raw), user, roles)
}

// parseCard reads a break-glass card's session. The gateway gives a card
// exactly one role in the one app it opens: the user role, or one of the
// app's card roles. More or fewer means the headers did not come from the
// gateway.
//
// The number is a positive decimal with no sign and no leading zero, as the
// gateway writes it, and fits in 63 bits.
func parseCard(num, roles string) (Identity, error) {
	if !cardNumber(num) {
		return Identity{}, ErrBadEmail
	}
	id, err := parse("", "", roles)
	if err != nil {
		return Identity{}, err
	}
	if len(id.Roles) != 1 {
		return Identity{}, ErrBadRole
	}
	id.Card = num
	return id, nil
}

// cardNumber accepts a card's number as the gateway writes it.
func cardNumber(s string) bool {
	if s == "" || len(s) > 18 || s[0] == '0' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func parse(email, name, roles string) (Identity, error) {
	if email != "" {
		if _, ok := domainOf(email); !ok {
			return Identity{}, ErrBadEmail
		}
	} else {
		// With nobody signed in there is nobody to name.
		name = ""
	}
	id := Identity{Email: email, Name: name}
	seen := map[string]bool{}
	for _, r := range strings.Split(roles, ",") {
		r = strings.ToLower(strings.TrimSpace(r))
		if r == "" {
			continue
		}
		if !RoleNameRe.MatchString(r) {
			return Identity{}, ErrBadRole
		}
		if !seen[r] {
			seen[r] = true
			id.Roles = append(id.Roles, r)
		}
	}
	if len(id.Roles) == 0 {
		// The gateway admits nobody to a role guard without a role.
		return Identity{}, ErrNoIdentity
	}
	return id, nil
}

// Named reports whether a person is signed in. It is false when a role given
// to a network admitted the request, and for a break-glass card.
func (id Identity) Named() bool { return id.Email != "" }

// HasRole reports whether the identity holds the role in this app. Any role
// satisfies the user role, as the gateway's own check does.
func (id Identity) HasRole(role string) bool {
	role = strings.ToLower(strings.TrimSpace(role))
	if role == "" {
		return false
	}
	for _, r := range id.Roles {
		if r == role {
			return true
		}
	}
	return role == RoleUser && len(id.Roles) > 0
}

// Domain returns the lower-cased domain of the address, or "" when nobody is
// signed in or the address does not parse as exactly one address.
func (id Identity) Domain() string {
	d, _ := domainOf(id.Email)
	return d
}

// AtDomain reports whether the address is at one of the given domains,
// compared exactly (a subdomain does not match).
func (id Identity) AtDomain(domains ...string) bool {
	d := id.Domain()
	if d == "" {
		return false
	}
	for _, want := range domains {
		if d == strings.ToLower(strings.TrimSpace(want)) {
			return true
		}
	}
	return false
}

// IsCard reports whether a break-glass card's session made the request.
func (id Identity) IsCard() bool { return id.Card != "" }

// Display is the name to show, falling back to the address, or "Card" and
// the card's number for a break-glass card.
func (id Identity) Display() string {
	if id.Card != "" {
		return "Card " + id.Card
	}
	if id.Name != "" && !strings.Contains(id.Name, "@") {
		return id.Name
	}
	return id.Email
}

// domainOf accepts exactly one bare address with exactly one "@", so that
// "a@gmail.com@example.org" or a display-name form is not read as a domain.
func domainOf(email string) (string, bool) {
	if email == "" {
		return "", false
	}
	a, err := mail.ParseAddress(email)
	if err != nil || a.Name != "" || !strings.EqualFold(a.Address, email) {
		return "", false
	}
	if strings.Count(a.Address, "@") != 1 {
		return "", false
	}
	at := strings.LastIndex(a.Address, "@")
	if at <= 0 || at == len(a.Address)-1 {
		return "", false
	}
	return strings.ToLower(a.Address[at+1:]), true
}

type ctxKey struct{}

// WithIdentity returns a context carrying id. The router calls it; handlers
// read the identity back with From.
func WithIdentity(ctx context.Context, id Identity) context.Context {
	return context.WithValue(ctx, ctxKey{}, id)
}

// WithoutIdentity returns ctx with no identity, whatever ctx carried, so that
// From reports none. The job queue runs every job through it.
func WithoutIdentity(ctx context.Context) context.Context {
	return context.WithValue(ctx, ctxKey{}, nil)
}

// From returns the identity the router attached. ok is false on public and
// webhook routes, which carry none.
func From(ctx context.Context) (Identity, bool) {
	id, ok := ctx.Value(ctxKey{}).(Identity)
	return id, ok
}

// StripHeaders deletes every identity header from r. The router calls it on
// public and webhook routes, so that a handler there can never read one.
func StripHeaders(r *http.Request) {
	for _, h := range []string{HeaderUser, HeaderEmail, HeaderRoles, HeaderGroups, HeaderTenant, HeaderTeam, HeaderAssertion, HeaderReader, "Remote-Name"} {
		DeleteHeader(r.Header, h)
	}
}

// DeleteHeader deletes every value of the header name, under its
// canonical key and under any other spelling of it. A request parsed from
// the wire always uses the canonical key, but code that builds a request
// can set the map directly, under a key Header.Del would miss.
func DeleteHeader(h http.Header, name string) {
	h.Del(name)
	for k := range h {
		if strings.EqualFold(k, name) {
			delete(h, k)
		}
	}
}
