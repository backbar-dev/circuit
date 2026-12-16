package gateway

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestFromRequest(t *testing.T) {
	cases := []struct {
		name    string
		headers map[string][]string
		want    Identity
		err     error
	}{
		{"user", map[string][]string{
			HeaderEmail: {"Ann@EXAMPLE.org"}, HeaderUser: {"ann@example.org"}, HeaderRoles: {"user"},
		}, Identity{Email: "ann@example.org", Name: "ann@example.org", Roles: []string{"user"}}, nil},
		{"several roles, tidied", map[string][]string{HeaderEmail: {"a@x.org"}, HeaderRoles: {" Admin ,user,admin,"}},
			Identity{Email: "a@x.org", Roles: []string{"admin", "user"}}, nil},
		{"person with Remote-Reader and no Remote-User", map[string][]string{HeaderEmail: {"a@x.org"}, HeaderUser: {""}, HeaderRoles: {"user"}, HeaderReader: {"person"}}, Identity{}, ErrBadReader},
		{"person with Remote-Reader", map[string][]string{HeaderEmail: {"a@x.org"}, HeaderUser: {"a@x.org"}, HeaderRoles: {"user"}, HeaderReader: {"person"}},
			Identity{Email: "a@x.org", Name: "a@x.org", Roles: []string{"user"}, Reader: "person"}, nil},
		{"network reader", map[string][]string{HeaderEmail: {""}, HeaderUser: {""}, HeaderRoles: {""}, HeaderReader: {"network"}},
			Identity{Reader: "network"}, nil},
		{"network reader with a role", map[string][]string{HeaderRoles: {"user"}, HeaderReader: {"network"}}, Identity{}, ErrBadReader},
		{"network reader with an address", map[string][]string{HeaderEmail: {"a@x.org"}, HeaderReader: {"network"}}, Identity{}, ErrBadReader},
		{"the form before A3: no address, the user role", map[string][]string{HeaderEmail: {""}, HeaderUser: {""}, HeaderRoles: {"user"}},
			Identity{}, ErrNoIdentity},
		{"an unknown reader", map[string][]string{HeaderEmail: {"a@x.org"}, HeaderRoles: {"user"}, HeaderReader: {"robot"}}, Identity{}, ErrBadReader},
		{"repeated reader", map[string][]string{HeaderEmail: {"a@x.org"}, HeaderRoles: {"user"}, HeaderReader: {"person", "person"}}, Identity{}, ErrRepeatedHeader},
		{"a person whose Remote-User has a colon", map[string][]string{HeaderEmail: {"a@x.org"}, HeaderUser: {"x:a@x.org"}, HeaderRoles: {"user"}}, Identity{}, ErrBadReader},
		{"a person who says card", map[string][]string{HeaderEmail: {"a@x.org"}, HeaderRoles: {"user"}, HeaderReader: {"card"}}, Identity{}, ErrBadReader},
		{"groups are ignored", map[string][]string{HeaderEmail: {"a@x.org"}, HeaderGroups: {"admin"}, HeaderRoles: {"user"}},
			Identity{Email: "a@x.org", Roles: []string{"user"}}, nil},
		{"nothing", map[string][]string{}, Identity{}, ErrNoIdentity},
		{"an older gateway's groups alone", map[string][]string{HeaderEmail: {"a@x.org"}, HeaderGroups: {"admin"}}, Identity{}, ErrNoIdentity},
		{"empty roles", map[string][]string{HeaderEmail: {"a@x.org"}, HeaderRoles: {" , "}}, Identity{}, ErrNoIdentity},
		{"repeated email", map[string][]string{HeaderEmail: {"a@x.org", "b@x.org"}, HeaderRoles: {"user"}}, Identity{}, ErrRepeatedHeader},
		{"repeated roles", map[string][]string{HeaderEmail: {"a@x.org"}, HeaderRoles: {"user", "admin"}}, Identity{}, ErrRepeatedHeader},
		{"not a role name", map[string][]string{HeaderEmail: {"a@x.org"}, HeaderRoles: {"user,a b"}}, Identity{}, ErrBadRole},
		{"two @", map[string][]string{HeaderEmail: {"a@gmail.com@example.org"}, HeaderRoles: {"user"}}, Identity{}, ErrBadEmail},
		{"display name", map[string][]string{HeaderEmail: {"Ann <a@x.org>"}, HeaderRoles: {"user"}}, Identity{}, ErrBadEmail},
		{"break-glass card", map[string][]string{HeaderUser: {"card:Front desk cabinet"}, HeaderRoles: {"user"}, HeaderReader: {"card"}},
			Identity{Card: "Front desk cabinet", Roles: []string{"user"}, Reader: "card"}, nil},
		{"card prefix in capitals", map[string][]string{HeaderUser: {"CARD:ED"}, HeaderRoles: {"user"}, HeaderReader: {"card"}}, Identity{}, ErrBadReader},
		{"a person whose Remote-User begins Card:", map[string][]string{HeaderEmail: {"a@x.org"}, HeaderUser: {"Card:x"}, HeaderRoles: {"user"}}, Identity{}, ErrBadReader},
		{"card with a card role", map[string][]string{HeaderReader: {"card"}, HeaderUser: {"card:ED"}, HeaderRoles: {"emergency"}},
			Identity{Card: "ED", Roles: []string{"emergency"}, Reader: "card"}, nil},
		{"card with an extra role", map[string][]string{HeaderReader: {"card"}, HeaderUser: {"card:ED"}, HeaderRoles: {"user,admin"}}, Identity{}, ErrBadRole},
		{"card without a label", map[string][]string{HeaderReader: {"card"}, HeaderUser: {"card:"}, HeaderRoles: {"user"}}, Identity{}, ErrBadEmail},
		{"card label with a control character", map[string][]string{HeaderReader: {"card"}, HeaderUser: {"card:a\x01b"}, HeaderRoles: {"user"}}, Identity{}, ErrBadEmail},
		{"card label with a zero-width joiner", map[string][]string{HeaderReader: {"card"}, HeaderUser: {"card:Room 4\u200dB"}, HeaderRoles: {"user"}},
			Identity{Card: "Room 4\u200dB", Roles: []string{"user"}, Reader: "card"}, nil},
		{"card label of 200 characters", map[string][]string{HeaderReader: {"card"}, HeaderUser: {"card:" + strings.Repeat("é", 200)}, HeaderRoles: {"user"}},
			Identity{Card: strings.Repeat("é", 200), Roles: []string{"user"}, Reader: "card"}, nil},
		{"card label of 201 characters", map[string][]string{HeaderReader: {"card"}, HeaderUser: {"card:" + strings.Repeat("é", 201)}, HeaderRoles: {"user"}}, Identity{}, ErrBadEmail},
		{"card label with @", map[string][]string{HeaderReader: {"card"}, HeaderUser: {"card:a@b"}, HeaderRoles: {"user"}}, Identity{}, ErrBadEmail},
		{"card label with a comma", map[string][]string{HeaderReader: {"card"}, HeaderUser: {"card:a,b"}, HeaderRoles: {"user"}}, Identity{}, ErrBadEmail},
		{"card without Remote-Reader", map[string][]string{HeaderUser: {"card:ED"}, HeaderRoles: {"user"}}, Identity{}, ErrBadReader},
		{"card with an address", map[string][]string{HeaderUser: {"card:ED"}, HeaderEmail: {"a@x.org"}, HeaderRoles: {"user"}, HeaderReader: {"card"}}, Identity{}, ErrBadReader},
		{"the card form before A3", map[string][]string{HeaderEmail: {"breakglass:ED"}, HeaderUser: {"breakglass:ED"}, HeaderRoles: {"user"}}, Identity{}, ErrBadReader},
		{"card without roles", map[string][]string{HeaderReader: {"card"}, HeaderUser: {"card:ED"}}, Identity{}, ErrNoIdentity},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			for k, vs := range c.headers {
				for _, v := range vs {
					r.Header.Add(k, v)
				}
			}
			// A case that names a person without saying so is sent as
			// Backbar's sign-in service sends it, with Remote-Reader:
			// person.
			want := c.want
			if _, ok := c.headers[HeaderReader]; !ok && r.Header.Get(HeaderEmail) != "" {
				r.Header.Set(HeaderReader, ReaderPerson)
				if c.err == nil {
					want.Reader = ReaderPerson
				}
				if _, ok := c.headers[HeaderUser]; !ok {
					r.Header.Set(HeaderUser, r.Header.Get(HeaderEmail))
					want.Name = r.Header.Get(HeaderEmail)
				}
			}
			got, err := FromRequest(r)
			if !errors.Is(err, c.err) {
				t.Fatalf("err = %v, want %v", err, c.err)
			}
			if err != nil {
				return
			}
			if got.Email != want.Email || got.Name != want.Name || got.Card != want.Card || got.Reader != want.Reader || !slices.Equal(got.Roles, want.Roles) {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}
}

// Backbar's sign-in service sends Remote-Reader on every admitted request
// (A10.2), so a person without it is refused. Only in Authelia's profile
// (GATEWAY_PROFILE=authelia), which admits people only, is a request with
// an address and no Remote-Reader read as a person; a network reader or a
// card still needs an explicit Remote-Reader there.
func TestReaderRequiredOutsideAuthelia(t *testing.T) {
	person := func() *http.Request {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set(HeaderEmail, "a@x.org")
		r.Header.Set(HeaderUser, "a@x.org")
		r.Header.Set(HeaderRoles, "user")
		return r
	}
	if _, err := FromRequest(person()); !errors.Is(err, ErrBadReader) {
		t.Fatalf("a person without Remote-Reader: %v, want ErrBadReader", err)
	}
	defer setReaderOptional(true)()
	id, err := FromRequest(person())
	if err != nil || id.Reader != ReaderPerson || id.Email != "a@x.org" {
		t.Fatalf("in Authelia's profile: %+v, %v", id, err)
	}
	for name, h := range map[string]map[string]string{
		"the form before A3":         {HeaderRoles: "user"},
		"a card without the header":  {HeaderUser: "card:ED", HeaderRoles: "user"},
		"a network reader's headers": {},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		for k, v := range h {
			r.Header.Set(k, v)
		}
		if _, err := FromRequest(r); err == nil {
			t.Errorf("in Authelia's profile, %s was accepted", name)
		}
	}
}

func TestHasRole(t *testing.T) {
	admin := Identity{Email: "a@example.org", Roles: []string{"admin"}}
	if !admin.HasRole("admin") || !admin.HasRole("ADMIN") || !admin.HasRole("user") {
		t.Fatal("an admin holds admin, and any role satisfies user")
	}
	if admin.HasRole("editor") || admin.HasRole("") {
		t.Fatal("a role must be held exactly")
	}
	if (Identity{Email: "a@x.org"}).HasRole("user") {
		t.Fatal("no roles satisfies nothing")
	}
	net := Identity{Reader: ReaderNetwork}
	if net.Named() || net.Domain() != "" || net.AtDomain("") {
		t.Fatal("a network request names nobody")
	}
	u := Identity{Email: "u@sub.example.org", Roles: []string{"user"}}
	if u.AtDomain("example.org") || !u.AtDomain("sub.example.org") {
		t.Fatal("a domain must match exactly")
	}
}

func TestStripHeaders(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	all := []string{HeaderUser, HeaderEmail, HeaderRoles, HeaderGroups, HeaderTenant, HeaderAssertion, HeaderReader, "Remote-Name"}
	for _, h := range all {
		r.Header.Add(h, "x")
		r.Header.Add(h, "y")
	}
	StripHeaders(r)
	for _, h := range all {
		if r.Header.Get(h) != "" {
			t.Errorf("%s survived", h)
		}
	}
}

func TestDevBuildAbsent(t *testing.T) {
	if DevEnabled || DevHandler != nil {
		t.Fatal("the default build must not contain the dev stand-in")
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Cookie", "kit_dev_identity=a%40x.org%7Cadmin")
	if _, err := FromRequest(r); !errors.Is(err, ErrNoIdentity) {
		t.Fatal("a dev cookie must mean nothing outside a dev build")
	}
}

// FuzzFromRequest sends all four identity headers, in either profile, and
// checks that whatever FromRequest accepts is exactly one kind of reader,
// in A3's form for that kind. (Adopted from the independent review of
// #23.)
func FuzzFromRequest(f *testing.F) {
	f.Add("a@x.org", "a@x.org", "user", "person", "", false)
	f.Add("a@x.org", "a@x.org", "user,admin", "", "team-a", true)
	f.Add("", "", "", "network", "", false)
	f.Add("card:ED", "", "user", "card", "", false)
	f.Add("breakglass:ED", "breakglass:ED", "user", "", "", true)
	f.Add("", "", "user", "", "", true)
	f.Add("CARD:ED", "", "user", "card", "", false)
	f.Fuzz(func(t *testing.T, user, email, roles, reader, team string, authelia bool) {
		defer setReaderOptional(authelia)()
		r := httptest.NewRequest("GET", "/", nil)
		r.Header[HeaderUser] = []string{user}
		r.Header[HeaderEmail] = []string{email}
		r.Header[HeaderRoles] = []string{roles}
		r.Header[HeaderReader] = []string{reader}
		r.Header[HeaderTenant] = []string{team}
		id, err := FromRequest(r)
		if err != nil {
			return
		}
		for _, role := range id.Roles {
			if !RoleNameRe.MatchString(role) {
				t.Fatalf("accepted role %q", role)
			}
		}
		rd := strings.TrimSpace(reader)
		u := strings.TrimSpace(user)
		switch id.Reader {
		case ReaderNetwork:
			if rd != ReaderNetwork || id.Named() || id.Card != "" || len(id.Roles) != 0 || id.Name != "" {
				t.Fatalf("network reader %+v from %q %q %q %q", id, user, email, roles, reader)
			}
		case ReaderCard:
			if rd != ReaderCard || id.Card == "" || id.Named() || len(id.Roles) != 1 || !strings.HasPrefix(u, cardPrefix) {
				t.Fatalf("card %+v from %q %q %q %q", id, user, email, roles, reader)
			}
		case ReaderPerson:
			if !id.Named() || id.Domain() == "" || len(id.Roles) == 0 || id.Card != "" || strings.Contains(id.Name, ":") {
				t.Fatalf("person %+v from %q %q %q %q", id, user, email, roles, reader)
			}
			if rd != ReaderPerson && !(rd == "" && authelia) {
				t.Fatalf("person read from Remote-Reader %q (Authelia profile %v)", reader, authelia)
			}
			if len(u) >= len(cardPrefix) && strings.EqualFold(u[:len(cardPrefix)], cardPrefix) {
				t.Fatalf("a card's Remote-User was read as a person: %+v", id)
			}
		default:
			t.Fatalf("accepted %+v with no kind of reader", id)
		}
	})
}

// The team headers of the releases before teams were removed mean nothing:
// FromRequest reads the same identity with or without them, even a
// malformed or repeated one, and StripHeaders deletes both.
func TestTeamHeadersIgnoredAndStripped(t *testing.T) {
	req := func(header string, teams ...string) *http.Request {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set(HeaderEmail, "a@example.org")
		r.Header.Set(HeaderUser, "a@example.org")
		r.Header.Set(HeaderRoles, "user")
		r.Header.Set(HeaderReader, ReaderPerson)
		for _, v := range teams {
			r.Header.Add(header, v)
		}
		return r
	}
	want, err := FromRequest(req(HeaderTenant))
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{HeaderTenant, HeaderTeam} {
		for _, v := range [][]string{{"ws-7f3a"}, {"100"}, {"a", "b"}, {""}} {
			id, err := FromRequest(req(h, v...))
			if err != nil || !reflect.DeepEqual(id, want) {
				t.Fatalf("FromRequest with %s %q: %+v, %v", h, v, id, err)
			}
		}
	}
	r := req(HeaderTenant, "ws-7f3a")
	StripHeaders(r)
	if r.Header.Get(HeaderTenant) != "" {
		t.Fatal("StripHeaders left Remote-Tenant")
	}
	r = httptest.NewRequest("GET", "/", nil)
	r.Header.Add(HeaderTeam, "ws-7f3a")
	r.Header.Add("remote-team", "ws-b")
	StripHeaders(r)
	if len(r.Header.Values(HeaderTeam)) != 0 || len(r.Header.Values("remote-team")) != 0 {
		t.Fatal("StripHeaders left Remote-Team")
	}
}

// The record key is Remote-User from Backbar's sign-in service, and the
// address in Authelia's profile, whose Remote-User is a user name (A3,
// revision 11). A card names no key.
func TestKeyIsRemoteUser(t *testing.T) {
	req := func(h map[string]string) *http.Request {
		r := httptest.NewRequest("GET", "/", nil)
		for k, v := range h {
			r.Header.Set(k, v)
		}
		return r
	}
	id, err := FromRequest(req(map[string]string{HeaderUser: "Ann@Example.org", HeaderEmail: "ann@example.org", HeaderRoles: "user", HeaderReader: "person"}))
	if err != nil || id.Key() != "ann@example.org" {
		t.Fatalf("Interlock's form: key %q, %v", id.Key(), err)
	}
	id, err = FromRequest(req(map[string]string{HeaderUser: "u-7f3a", HeaderEmail: "ann@example.org", HeaderRoles: "user", HeaderReader: "person"}))
	if err != nil || id.Key() != "u-7f3a" || id.Email != "ann@example.org" {
		t.Fatalf("an opaque Remote-User: key %q, address %q, %v", id.Key(), id.Email, err)
	}
	defer setReaderOptional(true)()
	id, err = FromRequest(req(map[string]string{HeaderUser: "ann", HeaderEmail: "ann@example.org", HeaderRoles: "user"}))
	if err != nil || id.Key() != "ann@example.org" {
		t.Fatalf("Authelia's profile: key %q, %v", id.Key(), err)
	}
	card, err := FromRequest(req(map[string]string{HeaderUser: "card:1001", HeaderRoles: "user", HeaderReader: "card"}))
	if err != nil || card.Key() != "" || card.Display() != "Card 1001" {
		t.Fatalf("a card: key %q, display %q, %v", card.Key(), card.Display(), err)
	}
	if k := (Identity{Email: "b@example.org"}).Key(); k != "b@example.org" {
		t.Fatalf("an identity built in code: key %q", k)
	}
}
