// Package frame lets an app be shown inside one other origin's page, the
// demonstration's Front desk, which keeps the visit's column beside it. With
// nothing set, nothing changes: the app refuses to be framed at all, as
// every app does.
//
// FRAME_ANCESTOR names the one origin that may frame the app. With it set:
//
//   - the CSP's frame-ancestors names that origin instead of 'none';
//   - the router serves a script at ScriptPath, and Tag gives the layout's
//     <head> the element that loads it. The script tells the parent frame
//     the app's path, query and title, by postMessage to that exact origin
//     only, and listens for nothing. The script is a file, not inline,
//     because the proxy in front of an app on Backbar keeps no nonce from
//     the app's own policy (revision 11, addendum 1);
//   - the router sends a top-level visit into the desk, at
//     <origin>/<app>/<path>?<query>, so a shared link opens with the visit's
//     column beside it.
//
// BUILT_URL, set or not independently, is the "How this was built" page the
// layout may link to in its footer.
//
// DEMO_SWITCH_URL, set or not independently, is the page that switches the
// demonstration's signed-in person between an administrator and a member.
// With it set, SwitchLink gives the layout's header one link to it. The app
// learns nothing else about the gateway.
//
// The query string and the page's title reach the desk's address bar and
// history. No kit page puts a secret in a query string, and an app's pages
// must not either.
package frame

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/publicsuffix"

	"github.com/backbar-dev/circuit/gateway"
	"github.com/backbar-dev/circuit/secure"
)

// Settings read by FromEnv.
const (
	EnvAncestor = "FRAME_ANCESTOR"
	EnvBuiltURL = "BUILT_URL"
	// EnvSwitchURL names the demonstration's switch page.
	EnvSwitchURL = "DEMO_SWITCH_URL"
	// EnvSwitchAdminRole optionally names the app's administrator role.
	EnvSwitchAdminRole = "DEMO_SWITCH_ADMIN_ROLE"
)

// DefaultAdminRole is the role the kit calls administrator when an app does
// not say otherwise: the README's examples and the testkit's default
// Administrator column. A person who lacks the app's administrator role is a
// member.
const DefaultAdminRole = "admin"

// Link words, approved by the owner on 15 December 2026 (STRINGS.md).
const (
	toAdminText  = "Switch to administrator"
	toMemberText = "Switch to member"
)

// Config is the framing and footer settings, checked. The zero Config is
// off.
type Config struct {
	ancestor string
	app      string
	script   string
	built    string
	sw       *url.URL

	// AdminRole is the app's administrator role, which SwitchLink asks about.
	// An app may set it after FromEnv; FromEnv sets it from
	// DEMO_SWITCH_ADMIN_ROLE. Empty means DefaultAdminRole.
	AdminRole string
}

// adminRole is the role SwitchLink asks about.
func (c Config) adminRole() string {
	if c.AdminRole == "" {
		return DefaultAdminRole
	}
	return c.AdminRole
}

var labelRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// FromEnv reads FRAME_ANCESTOR, BUILT_URL and DEMO_SWITCH_URL. publicOrigin is the app's
// router.Options.PublicOrigin and app its name in app.yaml.
func FromEnv(publicOrigin, app string) (Config, error) {
	c, err := New(os.Getenv(EnvAncestor), publicOrigin, app, os.Getenv(EnvBuiltURL))
	if err != nil {
		return Config{}, err
	}
	if v := os.Getenv(EnvSwitchURL); v != "" {
		u, err := checkSwitchURL(v)
		if err != nil {
			return Config{}, err
		}
		c.sw = u
	}
	if v := os.Getenv(EnvSwitchAdminRole); v != "" {
		if !gateway.RoleNameRe.MatchString(v) {
			return Config{}, fmt.Errorf("frame: %s must be a role name: lower-case letters, digits, hyphen or underscore, at most 64", EnvSwitchAdminRole)
		}
		c.AdminRole = v
	}
	return c, nil
}

// checkSwitchURL accepts one absolute URL: https, or http for localhost
// only, with a host, no credentials and no fragment.
func checkSwitchURL(v string) (*url.URL, error) {
	bad := fmt.Errorf("frame: %s must be one absolute https URL (http only for localhost), with no credentials and no fragment", EnvSwitchURL)
	if strings.IndexFunc(v, func(r rune) bool { return r <= ' ' || r > 0x7e }) >= 0 || strings.Contains(v, "#") {
		return nil, bad
	}
	u, err := url.Parse(v)
	if err != nil || u.User != nil || u.Opaque != "" || u.Hostname() == "" || u.Fragment != "" {
		return nil, bad
	}
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && u.Hostname() == "localhost":
	default:
		return nil, bad
	}
	return u, nil
}

// New checks the settings. An empty ancestor turns framing off, and an
// empty builtURL the footer link; any other value that fails a rule is an
// error, so the app does not start.
func New(ancestor, publicOrigin, app, builtURL string) (Config, error) {
	var c Config
	if builtURL != "" {
		u, err := url.Parse(builtURL)
		if err != nil || u.Scheme != "https" || u.User != nil || u.Host == "" || u.Opaque != "" ||
			strings.IndexFunc(builtURL, func(r rune) bool { return r <= ' ' || r > 0x7e || strings.ContainsRune(`"'<>\,;`+"`", r) }) >= 0 {
			return Config{}, fmt.Errorf("frame: %s must be one https URL", EnvBuiltURL)
		}
		if _, err := checkHost(u.Host); err != nil {
			return Config{}, fmt.Errorf("frame: %s: %w", EnvBuiltURL, err)
		}
		c.built = builtURL
	}
	if ancestor == "" {
		return c, nil
	}
	host, err := checkOrigin(ancestor)
	if err != nil {
		return Config{}, err
	}
	if !regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`).MatchString(app) {
		return Config{}, fmt.Errorf("frame: %s needs the app's name (router.Options.App)", EnvAncestor)
	}
	own, err := url.Parse(publicOrigin)
	if err != nil || own.Scheme != "https" || own.Host == "" {
		return Config{}, fmt.Errorf("frame: %s needs the app's https public origin (router.Options.PublicOrigin)", EnvAncestor)
	}
	if strings.EqualFold(secure.CanonicalOrigin(publicOrigin), ancestor) || strings.EqualFold(own.Scheme+"://"+own.Host, ancestor) {
		return Config{}, fmt.Errorf("frame: %s is the app's own origin, which would send every visit back to itself", EnvAncestor)
	}
	a, err1 := publicsuffix.EffectiveTLDPlusOne(host)
	b, err2 := publicsuffix.EffectiveTLDPlusOne(strings.ToLower(own.Hostname()))
	if err1 != nil || err2 != nil || a != b {
		return Config{}, fmt.Errorf("frame: %s must be on the app's own registrable domain", EnvAncestor)
	}
	origin, _ := json.Marshal(ancestor) // escapes <, > and &, so it cannot close the script
	c.ancestor, c.app = ancestor, app
	c.script = scriptFor(string(origin))
	return c, nil
}

// checkOrigin accepts exactly https://host[:port], lower-case, LDH labels.
func checkOrigin(s string) (string, error) {
	bad := fmt.Errorf("frame: %s must be one origin, https://host[:port], in lower case", EnvAncestor)
	rest, ok := strings.CutPrefix(s, "https://")
	if !ok || rest == "" || strings.ContainsAny(rest, "/?#@\\ \t,*;'\"()<>+") {
		return "", bad
	}
	host, port := rest, ""
	if i := strings.LastIndexByte(rest, ':'); i >= 0 {
		host, port = rest[:i], rest[i+1:]
		if n, err := strconv.Atoi(port); port == "443" || err != nil || n < 1 || n > 65535 || !regexp.MustCompile(`^[1-9][0-9]{0,4}$`).MatchString(port) {
			return "", bad
		}
	}
	h, err := checkHost(host)
	if err != nil {
		return "", bad
	}
	return h, nil
}

// checkHost accepts a lower-case DNS name of LDH labels, not an IP address
// and not ending in a dot.
func checkHost(host string) (string, error) {
	if host == "" || strings.HasSuffix(host, ".") || net.ParseIP(host) != nil || len(host) > 253 {
		return "", errors.New("the host must be a lower-case DNS name")
	}
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return "", errors.New("the host must be a lower-case DNS name")
	}
	for _, l := range labels {
		if !labelRe.MatchString(l) {
			return "", errors.New("the host must be a lower-case DNS name")
		}
	}
	if regexp.MustCompile(`^[0-9]+$`).MatchString(labels[len(labels)-1]) {
		return "", errors.New("the host must be a lower-case DNS name")
	}
	return host, nil
}

// On reports whether framing is on.
func (c Config) On() bool { return c.ancestor != "" }

// Ancestor is the origin that may frame the app, or "".
func (c Config) Ancestor() string { return c.ancestor }

// App is the app's name, used in the desk's address.
func (c Config) App() string { return c.app }

// BuiltURL is the "How this was built" page, or "" when none is set. The
// layout owns the link's words.
func (c Config) BuiltURL() string { return c.built }

var switchLink = template.Must(template.New("switch").Parse(`<a class="demo-switch" href="{{.URL}}">{{.Text}}</a>`))

// SwitchLink is the one link for the layout's header, or "" when
// DEMO_SWITCH_URL is not set or nobody is signed in. A person who lacks
// the administrator role (AdminRole, default "admin") is offered "Switch to administrator", with ?as=admin added to
// the setting; one who holds it, "Switch to member", with ?as=member.
func (c Config) SwitchLink(id gateway.Identity) template.HTML {
	if c.sw == nil || !id.Named() || !gateway.RoleNameRe.MatchString(c.adminRole()) {
		return ""
	}
	as, text := "admin", toAdminText
	if id.HasRole(c.adminRole()) {
		as, text = "member", toMemberText
	}
	u := *c.sw
	q := u.Query()
	q.Set("as", as)
	u.RawQuery = q.Encode()
	var b strings.Builder
	data := struct{ URL, Text string }{u.String(), text}
	if err := switchLink.Execute(&b, data); err != nil {
		return ""
	}
	return template.HTML(b.String())
}

// ScriptPath is where the router serves the framing script when framing is
// on, as a public GET. It is an ordinary route of the app, not a reserved
// path, so an app that turns framing on declares it in backbar.yaml as
// { path: /kit-frame.js, methods: [GET], who: public }, and, like every
// public route, it needs the owner's grant (revision 13, A2.5 and A7).
const ScriptPath = "/kit-frame.js"

// Tag is the element for the layout's <head> that loads the framing script
// from the app's own address, or "" when framing is off. The query names the
// script's version, so that a browser may keep the file.
func (c Config) Tag() template.HTML {
	if c.script == "" {
		return ""
	}
	return template.HTML(`<script src="` + ScriptPath + `?v=` + c.ScriptVersion() + `"></script>`)
}

// ScriptVersion is a short digest of the script, "" when framing is off.
func (c Config) ScriptVersion() string {
	if c.script == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(c.script))
	return hex.EncodeToString(sum[:6])
}

// ServeScript serves the framing script. A request that names the current
// version may be kept for a year; any other is revalidated. The script
// holds the frame's origin and nothing about the person.
func (c Config) ServeScript(w http.ResponseWriter, r *http.Request) {
	if c.script == "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.URL.Query().Get("v") == c.ScriptVersion() {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	_, _ = io.WriteString(w, c.script)
}

// Script is the script's source, for tests.
func (c Config) Script() string { return c.script }

// scriptFor builds the script. It posts and never listens for messages.
func scriptFor(originJSON string) string {
	return `(function(){if(!(window.parent!==window))return;var o=` + originJSON + `;` +
		`function s(){try{window.parent.postMessage({type:"location",path:location.pathname,query:location.search,` +
		`title:String(document.title||"").slice(0,120)},o)}catch(e){}}` +
		`if(document.readyState==="loading"){document.addEventListener("DOMContentLoaded",s)}else{s()}` +
		`window.addEventListener("pageshow",function(e){if(e.persisted)s()});` +
		`window.addEventListener("popstate",s);` +
		`document.addEventListener("htmx:pushedIntoHistory",s);document.addEventListener("htmx:replacedInHistory",s);` +
		`document.addEventListener("htmx:historyRestore",s)})();`
}
