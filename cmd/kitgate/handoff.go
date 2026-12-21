package main

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Guard contract 6 gives each app address its own session. The browser
// keeps one cookie jar per visitor and lets it scope cookies to each host.
const (
	authOrigin  = "https://auth." + domain
	startPath   = "/_backbar/start"
	handoffURL  = authOrigin + "/_backbar/hand-off"
	sessionPath = "/_backbar/session"
	signOutPath = "/_backbar/sign-out"
)

// Compare the whole origin and path. The gateway supplies the query.
func (r reply) to(target string) bool {
	at, _, _ := strings.Cut(r.location, "?")
	return at == target
}

// Follow only the expected GET redirects. Keep the query out of failures.
func (b *browser) follow(r reply, targets ...string) (reply, error) {
	for _, target := range targets {
		if r.status != http.StatusFound || !r.to(target) {
			return reply{}, fmt.Errorf("expected a 302 to %s, got %d from %s", target, r.status, r.host)
		}
		next, err := b.do(http.MethodGet, r.location, "", nil, nil)
		if err != nil {
			return reply{}, fmt.Errorf("could not open %s", target)
		}
		r = next
	}
	return r, nil
}

func (b *browser) hasSession(app string) bool {
	u, _ := url.Parse(app + "/")
	for _, c := range b.jar.Cookies(u) {
		// The stack's development mailer requires COOKIE_INSECURE.
		if c.Name == "backbar-session" && c.Value != "" {
			return true
		}
	}
	return false
}

// A signed-out visitor must reach the sign-in form from the protected page.
func (b *browser) loginPage(app, page string) (reply, error) {
	r, err := b.do(http.MethodGet, app+page, "", nil, nil)
	if err != nil {
		return reply{}, err
	}
	login, err := b.follow(r, app+startPath, handoffURL, authOrigin+"/login")
	if err != nil {
		return reply{}, err
	}
	if login.status != http.StatusOK || b.hasSession(app) {
		return reply{}, fmt.Errorf("expected a signed-out visit to the sign-in page (status %d)", login.status)
	}
	return login, nil
}

// A card starts at the address it names. A person returns to the hand-off
// begun before sign-in. Stop before loading the page: the route checks
// below decide which roles can see it, including people with no app role.
func (b *browser) enterApp(app, page string, r reply) error {
	if r.to(app + startPath) {
		next, err := b.follow(r, app+startPath)
		if err != nil {
			return err
		}
		r = next
	}
	issued, err := b.follow(r, handoffURL, app+sessionPath)
	if err != nil {
		return err
	}
	if issued.status != http.StatusFound || issued.location != app+page || !b.hasSession(app) {
		return fmt.Errorf("the hand-off did not return a signed-in browser to %s%s (status %d)", app, page, issued.status)
	}
	return nil
}

func (b *browser) signOut(app, page string) error {
	if !b.hasSession(app) {
		return fmt.Errorf("no app session at %s before sign-out", app)
	}
	r, err := b.do(http.MethodPost, app+signOutPath, "", url.Values{}, map[string]string{
		"Origin": app, "Sec-Fetch-Site": "same-origin",
	})
	if err != nil {
		return err
	}
	if r.status != http.StatusOK || b.hasSession(app) {
		return fmt.Errorf("the app session did not end at %s (status %d)", app, r.status)
	}
	// Revisit the same protected page with this browser. If the sign-in host
	// still considers the visitor signed in, it will issue another hand-off
	// to the app instead of asking the visitor to sign in again.
	_, err = b.loginPage(app, page)
	return err
}
