// Package gateway reads the identity that the platform's sign-in gateway
// passes to an app.
//
// The proxy asks the sign-in service about every request to a gated route,
// naming the app, the role the route needs and the kinds of reader it admits
// (backbar.yaml version 1, A10.2). When the service admits the request, the
// proxy copies these headers onto the request it forwards to the app, after
// deleting any copies the client sent (A3):
//
//	Remote-User    the key the app stores with a record: for a person, the
//	               signed-in address; for a break-glass card, "card:" and
//	               the card's number; empty for a network reader
//	Remote-Email   the address to show and to mail; empty for a card and
//	               for a network reader
//	Remote-Roles   a comma-separated set: every role the reader holds in
//	               this app, such as "user,admin"; for a card, its one role;
//	               empty for a network reader
//	Remote-Reader  person, network or card
//	Remote-Assertion
//	               with the bundled sign-in service, a short-lived token it
//	               signs, whose claims repeat the headers above for this app
//	               (see assertion.go)
//
// Backbar's sign-in service sends Remote-Reader on every admitted request,
// and the proxy refuses a 2xx without it (A10.2), so a request without it
// is refused. The one exception is a server whose sign-in service is
// Authelia, which admits people only and sends no Remote-Reader. Such a
// server sets GATEWAY_PROFILE=authelia for the app, and then a request
// with an address and no Remote-Reader is read as a person. A network
// reader or a card is read only from an explicit Remote-Reader, in either
// profile.
//
// The headers are trustworthy only because the proxy replaces them, and
// because the app reads them only on a connection from the proxy's fixed
// address, BACKBAR_PROXY_ADDRESS (see FromProxy). Another container of the
// copy can reach the app, but not from that address, so it cannot pass as
// anyone. An app therefore reads them
// only on gated routes; on a public or webhook route the router deletes them
// before the handler runs (see package router). With GATEWAY_ASSERTION set
// to enforce, the router also refuses a gated request unless
// Remote-Assertion verifies against the gateway's published keys and
// repeats the headers exactly, so a request that reaches the container some
// other way cannot pass as anyone (see Verifier).
package gateway

import (
	"context"
	"errors"
	"net/http"
	"net/mail"
	"os"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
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
	// Name is Remote-User for a person.
	Name string
	// key is the record key FromRequest read: Remote-User, lower-cased,
	// from Backbar's sign-in service, or the address in Authelia's
	// profile. See Key.
	key string
	// Card is the number of the break-glass card that made the request, from
	// Remote-User after "card:", or "". A card names no person: it holds
	// exactly one role, the user role or a card role, Named is false, and
	// the number must never be stored as an address.
	Card string
	// Roles are the roles the person holds in this app, lower-cased, in the
	// order sent. A request admitted by the gateway always holds at least
	// one.
	Roles []string
	// Reader is the kind of reader the sign-in service admitted, from
	// Remote-Reader: person, network or card. It is empty for a person when
	// the service sends no Remote-Reader, as one that admits people only
	// may. With the signed assertion checked, it equals the assertion's
	// reader claim.
	Reader string
	// Dev is true when the identity came from the local dev stand-in, which
	// exists only in binaries built with the "dev" tag.
	Dev bool
}

// The kinds of reader, as Remote-Reader names them (A3).
const (
	ReaderPerson  = "person"
	ReaderNetwork = "network"
	ReaderCard    = "card"
)

// Errors returned by FromRequest. Each means the request must be refused.
var (
	ErrNoIdentity     = errors.New("gateway: no identity on request")
	ErrRepeatedHeader = errors.New("gateway: identity header sent more than once")
	ErrBadRole        = errors.New("gateway: Remote-Roles holds a name that is not a role")
	ErrBadEmail       = errors.New("gateway: Remote-Email is not a single address")
	ErrBadReader      = errors.New("gateway: Remote-Reader does not agree with the other identity headers")
)

// cardPrefix marks a break-glass card in Remote-User (A3).
const cardPrefix = "card:"

// EnvProfile names the setting that says which sign-in service fronts the
// app. Empty means Backbar's own, which sends Remote-Reader on every
// admitted request. ProfileAuthelia means Authelia, which admits people
// only and sends no Remote-Reader.
const (
	EnvProfile      = "GATEWAY_PROFILE"
	ProfileAuthelia = "authelia"
)

// readerOptional is true in the Authelia profile, where a request without
// Remote-Reader is a person. It is read once, at start-up; a value other
// than empty or authelia leaves it false, so the header stays required.
var readerOptional = os.Getenv(EnvProfile) == ProfileAuthelia

// setReaderOptional sets whether a missing Remote-Reader is read as a
// person, as GATEWAY_PROFILE=authelia does, and returns a function that
// restores the previous value. Only this package's tests call it.
func setReaderOptional(v bool) (restore func()) {
	prev := readerOptional
	readerOptional = v
	return func() { readerOptional = prev }
}

// FromRequest parses the identity headers. It refuses a request that carries
// more than one value for any of them, rather than picking one: the proxy
// sets each exactly once, so a second value means something else added it.
//
// A request whose connection is not from the proxy's address is a
// stranger's, whatever headers it carries (FromProxy).
func FromRequest(r *http.Request) (Identity, error) {
	if !FromProxy(r) {
		if !hasIdentityHeaders(r) {
			if id, ok := devIdentity(r); ok {
				return id, nil
			}
		}
		return Identity{}, ErrNoIdentity
	}
	for _, h := range []string{HeaderUser, HeaderEmail, HeaderRoles, HeaderReader} {
		if len(r.Header.Values(h)) > 1 {
			return Identity{}, ErrRepeatedHeader
		}
	}
	user := strings.TrimSpace(r.Header.Get(HeaderUser))
	raw := strings.TrimSpace(r.Header.Get(HeaderEmail))
	roles := strings.TrimSpace(r.Header.Get(HeaderRoles))
	reader := strings.TrimSpace(r.Header.Get(HeaderReader))
	// A3 writes the prefix in lower case; a value that begins with any
	// other case of it is still never a person, and is refused below.
	isCard := strings.HasPrefix(user, cardPrefix)
	if !isCard && len(user) >= len(cardPrefix) && strings.EqualFold(user[:len(cardPrefix)], cardPrefix) {
		return Identity{}, ErrBadReader
	}
	switch {
	case reader == ReaderNetwork:
		// A network reader holds no role and names nobody (A3).
		if user != "" || raw != "" || roles != "" {
			return Identity{}, ErrBadReader
		}
		return Identity{Reader: ReaderNetwork}, nil
	case reader == ReaderCard || isCard:
		if reader != ReaderCard || !isCard || raw != "" {
			return Identity{}, ErrBadReader
		}
		id, err := parseCard(strings.TrimSpace(user[len(cardPrefix):]), roles)
		id.Reader = ReaderCard
		return id, err
	case reader != "" && reader != ReaderPerson:
		return Identity{}, ErrBadReader
	}
	if raw == "" && roles == "" && user == "" {
		if id, ok := devIdentity(r); ok {
			return id, nil
		}
		return Identity{}, ErrNoIdentity
	}
	if raw == "" {
		// A person is always named; only a network reader or a card
		// arrives without an address, and each says so in Remote-Reader.
		return Identity{}, ErrNoIdentity
	}
	if reader == "" && !readerOptional {
		// Only Authelia's profile sends a person without Remote-Reader.
		return Identity{}, ErrBadReader
	}
	if reader != "" && user == "" {
		// From Backbar's sign-in service, Remote-User is the person's key
		// (A3), so a person always has one.
		return Identity{}, ErrBadReader
	}
	if strings.Contains(user, ":") {
		// A value that contains a colon is never a person (A3).
		return Identity{}, ErrBadReader
	}
	id, err := parse(strings.ToLower(raw), user, roles)
	id.Reader = ReaderPerson
	if err == nil {
		id.key = id.Email
		if reader != "" {
			id.key = strings.ToLower(user)
		}
	}
	return id, err
}

// hasIdentityHeaders reports whether r carries any identity header with a
// value.
func hasIdentityHeaders(r *http.Request) bool {
	for _, h := range []string{HeaderUser, HeaderEmail, HeaderRoles, HeaderReader} {
		for _, v := range r.Header.Values(h) {
			if strings.TrimSpace(v) != "" {
				return true
			}
		}
	}
	return false
}

// parseCard reads a break-glass card. The sign-in service gives a card
// exactly one role in the one app it opens: the user role, or one of the
// app's card roles. More or fewer means the headers did not come from it.
//
// The card's number (Remote-User after "card:") is accepted on the gateway's
// own rule for a card's name: no @, comma or control character, and at most
// 200 characters. Circuit reads it as a number and never as a label, which
// the sign-in service does not send (A3).
func parseCard(label, roles string) (Identity, error) {
	if label == "" || utf8.RuneCountInString(label) > 200 || !utf8.ValidString(label) {
		return Identity{}, ErrBadEmail
	}
	for _, c := range label {
		if c == '@' || c == ',' || unicode.IsControl(c) {
			return Identity{}, ErrBadEmail
		}
	}
	id, err := parse("", "", roles)
	if err != nil {
		return Identity{}, err
	}
	if len(id.Roles) != 1 {
		return Identity{}, ErrBadRole
	}
	id.Card = label
	return id, nil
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

// Key is the value an app stores with a person's records (A3): Remote-User,
// lower-cased, which the sign-in service never changes for an account and
// never gives to another (A10.2). Interlock and oauth2-proxy with
// --user-id-claim=email send the address in Remote-User, so records keyed
// by the address before revision 11 need no migration. In Authelia's
// profile, whose Remote-User is a user name, the key stays the address. An
// identity built in code, as in a test, has the address as its key. A card
// and a network reader have no key.
func (id Identity) Key() string {
	if id.key != "" {
		return id.key
	}
	return id.Email
}

// IsCard reports whether a break-glass card's session made the request.
func (id Identity) IsCard() bool { return id.Card != "" }

// Display is the name to show, falling back to the address. A break-glass
// card is shown as "Card" and its number: the card's own label stays at the
// sign-in service and is never sent (A3).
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
