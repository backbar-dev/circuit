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
		{"network, nobody signed in", map[string][]string{HeaderEmail: {""}, HeaderUser: {""}, HeaderRoles: {"user"}},
			Identity{Roles: []string{"user"}}, nil},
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
		{"break-glass card", map[string][]string{HeaderUser: {"card:5"}, HeaderEmail: {""}, HeaderRoles: {"user"}},
			Identity{Card: "5", Roles: []string{"user"}}, nil},
		{"card with no Remote-Email at all", map[string][]string{HeaderUser: {"card:5"}, HeaderRoles: {"user"}},
			Identity{Card: "5", Roles: []string{"user"}}, nil},
		{"card prefix in capitals", map[string][]string{HeaderUser: {"Card:12"}, HeaderRoles: {"user"}},
			Identity{Card: "12", Roles: []string{"user"}}, nil},
		{"card with a card role", map[string][]string{HeaderUser: {"card:5"}, HeaderEmail: {""}, HeaderRoles: {"emergency"}},
			Identity{Card: "5", Roles: []string{"emergency"}}, nil},
		{"card with an extra role", map[string][]string{HeaderUser: {"card:5"}, HeaderRoles: {"user,admin"}}, Identity{}, ErrBadRole},
		{"card with an address", map[string][]string{HeaderUser: {"card:5"}, HeaderEmail: {"a@x.org"}, HeaderRoles: {"user"}}, Identity{}, ErrBadEmail},
		{"card with its own value as the address", map[string][]string{HeaderUser: {"card:5"}, HeaderEmail: {"card:5"}, HeaderRoles: {"user"}}, Identity{}, ErrBadEmail},
		{"card without a number", map[string][]string{HeaderUser: {"card:"}, HeaderRoles: {"user"}}, Identity{}, ErrBadEmail},
		{"card number with a leading zero", map[string][]string{HeaderUser: {"card:05"}, HeaderRoles: {"user"}}, Identity{}, ErrBadEmail},
		{"card number zero", map[string][]string{HeaderUser: {"card:0"}, HeaderRoles: {"user"}}, Identity{}, ErrBadEmail},
		{"card number with a sign", map[string][]string{HeaderUser: {"card:+5"}, HeaderRoles: {"user"}}, Identity{}, ErrBadEmail},
		{"card number with a space", map[string][]string{HeaderUser: {"card: 5"}, HeaderRoles: {"user"}}, Identity{}, ErrBadEmail},
		{"card label in place of a number", map[string][]string{HeaderUser: {"card:Front desk"}, HeaderRoles: {"user"}}, Identity{}, ErrBadEmail},
		{"card number of 19 digits", map[string][]string{HeaderUser: {"card:" + strings.Repeat("9", 19)}, HeaderRoles: {"user"}}, Identity{}, ErrBadEmail},
		{"card number of 18 digits", map[string][]string{HeaderUser: {"card:" + strings.Repeat("9", 18)}, HeaderRoles: {"user"}},
			Identity{Card: strings.Repeat("9", 18), Roles: []string{"user"}}, nil},
		{"card without roles", map[string][]string{HeaderUser: {"card:5"}, HeaderEmail: {""}}, Identity{}, ErrNoIdentity},
		{"the old break-glass form in Remote-Email", map[string][]string{HeaderEmail: {"breakglass:Front desk"}, HeaderUser: {"breakglass:Front desk"}, HeaderRoles: {"user"}}, Identity{}, ErrBadEmail},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			for k, vs := range c.headers {
				for _, v := range vs {
					r.Header.Add(k, v)
				}
			}
			got, err := FromRequest(r)
			if !errors.Is(err, c.err) {
				t.Fatalf("err = %v, want %v", err, c.err)
			}
			if err != nil {
				return
			}
			if got.Email != c.want.Email || got.Name != c.want.Name || got.Card != c.want.Card || !slices.Equal(got.Roles, c.want.Roles) {
				t.Fatalf("got %+v, want %+v", got, c.want)
			}
		})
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
	net := Identity{Roles: []string{"user"}}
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

func FuzzFromRequest(f *testing.F) {
	f.Add("a@x.org", "user,admin", "")
	f.Add("a@gmail.com@example.org", "admin", "")
	f.Add("", "user", "")
	f.Add("a@x.org", "user", "team-a")
	f.Add("a@x.org", "user", "Team A")
	f.Fuzz(func(t *testing.T, email, roles, team string) {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set(HeaderEmail, email)
		r.Header.Set(HeaderRoles, roles)
		r.Header.Set(HeaderTenant, team)
		id, err := FromRequest(r)
		if err != nil {
			return
		}
		if len(id.Roles) == 0 {
			t.Fatal("accepted an identity with no role")
		}
		for _, role := range id.Roles {
			if !RoleNameRe.MatchString(role) {
				t.Fatalf("accepted role %q", role)
			}
		}
		if id.Email != "" && id.Domain() == "" {
			t.Fatalf("accepted address %q without a domain", id.Email)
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
		r.Header.Set(HeaderRoles, "user")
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
