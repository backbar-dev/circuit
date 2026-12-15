package frame

import (
	"strings"
	"testing"

	"github.com/backbar-dev/circuit/gateway"
)

var (
	member = gateway.Identity{Email: "sam@example.org", Roles: []string{"user"}}
	admin  = gateway.Identity{Email: "alex@example.org", Roles: []string{"user", "admin"}}
)

func fromEnv(t *testing.T, v string) (Config, error) {
	t.Helper()
	t.Setenv(EnvAncestor, "")
	t.Setenv(EnvBuiltURL, "")
	t.Setenv(EnvSwitchURL, v)
	t.Setenv(EnvSwitchAdminRole, "")
	return FromEnv("https://app.example.org", "app")
}

func TestSwitchLinkAppearsOnlyWithTheSetting(t *testing.T) {
	c, err := fromEnv(t, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []gateway.Identity{member, admin, {}} {
		if got := c.SwitchLink(id); got != "" {
			t.Errorf("unset setting gave a link: %q", got)
		}
	}
	if (Config{}).SwitchLink(member) != "" {
		t.Error("the zero Config gave a link")
	}
	c, err = fromEnv(t, "https://switch.example.org/demo")
	if err != nil {
		t.Fatal(err)
	}
	if c.SwitchLink(member) == "" {
		t.Error("a set setting gave no link")
	}
	if c.SwitchLink(gateway.Identity{}) != "" {
		t.Error("a link was shown with nobody signed in")
	}
}

func TestSwitchLinkForEachRole(t *testing.T) {
	c, err := fromEnv(t, "https://switch.example.org/demo")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(c.SwitchLink(member)), `<a class="demo-switch" href="https://switch.example.org/demo?as=admin">Switch to administrator</a>`; got != want {
		t.Errorf("member: got %q, want %q", got, want)
	}
	if got, want := string(c.SwitchLink(admin)), `<a class="demo-switch" href="https://switch.example.org/demo?as=member">Switch to member</a>`; got != want {
		t.Errorf("admin: got %q, want %q", got, want)
	}
}

func TestSwitchLinkIsEscapedAndReplacesAs(t *testing.T) {
	c, err := fromEnv(t, `https://switch.example.org/d?x="><script>&as=evil`)
	if err != nil {
		t.Fatal(err)
	}
	got := string(c.SwitchLink(member))
	if strings.Contains(got, "<script>") || strings.Contains(got, `"><`) || strings.Contains(got, "evil") {
		t.Errorf("link is not escaped or kept the old as: %q", got)
	}
	if !strings.Contains(got, "as=admin") {
		t.Errorf("link lacks as=admin: %q", got)
	}
}

func TestBadSwitchURLRefusesToStart(t *testing.T) {
	for _, v := range []string{
		"http://switch.example.org/", "ftp://switch.example.org/", "//switch.example.org/", "/demo/switch",
		"switch.example.org", "https://", "https://user@switch.example.org/", "https://u:p@switch.example.org/",
		"https://switch.example.org/#top", "https://switch.example.org/#", "https://switch.example.org/ x",
		"javascript:alert(1)", "http://localhost.evil.example/", "http://127.0.0.1/",
	} {
		_, err := fromEnv(t, v)
		if err == nil {
			t.Errorf("%q was accepted", v)
		} else if !strings.Contains(err.Error(), EnvSwitchURL) {
			t.Errorf("%q: the message does not name the setting: %v", v, err)
		}
	}
	for _, v := range []string{"https://switch.example.org/", "http://localhost:8080/switch", "https://switch.example.org/d?x=1"} {
		if _, err := fromEnv(t, v); err != nil {
			t.Errorf("%q was refused: %v", v, err)
		}
	}
}

func TestSwitchLinkWithAnotherAdminRole(t *testing.T) {
	c, err := fromEnv(t, "https://switch.example.org/demo")
	if err != nil {
		t.Fatal(err)
	}
	c.AdminRole = "committee"
	chair := gateway.Identity{Email: "c@example.org", Roles: []string{"user", "committee"}}
	if got := string(c.SwitchLink(chair)); !strings.Contains(got, "as=member") {
		t.Errorf("committee holder: %q", got)
	}
	if got := string(c.SwitchLink(admin)); !strings.Contains(got, "as=admin") {
		t.Errorf("holder of admin only should be offered administrator: %q", got)
	}
	t.Setenv(EnvSwitchURL, "https://switch.example.org/demo")
	t.Setenv(EnvSwitchAdminRole, "committee")
	c, err = FromEnv("https://app.example.org", "app")
	if err != nil || c.AdminRole != "committee" {
		t.Fatalf("env role: %v %q", err, c.AdminRole)
	}
	c.AdminRole = "Bad Role!"
	if c.SwitchLink(member) != "" {
		t.Error("an invalid role gave a link")
	}
	for _, v := range []string{"Bad Role", "x/y", "-a", strings.Repeat("a", 65)} {
		t.Setenv(EnvSwitchAdminRole, v)
		if _, err := FromEnv("https://app.example.org", "app"); err == nil {
			t.Errorf("role %q accepted", v)
		}
	}
}
