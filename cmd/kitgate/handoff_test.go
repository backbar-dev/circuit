package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestGuardRedirect(t *testing.T) {
	const host = "notes." + domain
	for _, tt := range []struct {
		location string
		refused  bool
	}{
		{"https://" + host + "/_backbar/start?rd=%2Fnotes", true},
		{"https://auth." + domain + "/denied", true},
		{"https://" + host + "/notes", false},
		{"/notes", false},
		{"https://other." + domain + "/_backbar/start?rd=%2F", false},
	} {
		r := reply{status: http.StatusFound, host: host, location: tt.location}
		if gatewayRefused(r) != tt.refused || admittedBy(r) == tt.refused {
			t.Errorf("unexpected gateway or app result for %s", tt.location)
		}
	}
	// An application denial is still distinct from the gateway's redirect.
	r := reply{status: http.StatusForbidden}
	if gatewayRefused(r) || admittedBy(r) {
		t.Fatal("a plain 403 credited the gateway or counted as admission")
	}
}

type signOutFixture struct{ signedIn bool }

func (f signOutFixture) RoundTrip(req *http.Request) (*http.Response, error) {
	const app = "https://notes." + domain
	w := httptest.NewRecorder()
	switch req.Method + " " + req.URL.String() {
	case "POST " + app + signOutPath:
		http.SetCookie(w, &http.Cookie{Name: "backbar-session", Path: "/", MaxAge: -1})
		w.WriteHeader(http.StatusOK)
	case "GET " + app + "/notes":
		http.Redirect(w, req, app+startPath, http.StatusFound)
	case "GET " + app + startPath:
		http.Redirect(w, req, handoffURL, http.StatusFound)
	case "GET " + handoffURL:
		if f.signedIn {
			http.Redirect(w, req, app+sessionPath, http.StatusFound)
		} else {
			http.Redirect(w, req, authOrigin+"/login", http.StatusFound)
		}
	case "GET " + authOrigin + "/login":
		w.WriteHeader(http.StatusOK)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
	return w.Result(), nil
}

func TestSignOutRequiresANewSignIn(t *testing.T) {
	app, _ := url.Parse("https://notes." + domain)
	for _, signedIn := range []bool{false, true} {
		b := newBrowserAt(0)
		b.c.Transport = signOutFixture{signedIn}
		b.jar.SetCookies(app, []*http.Cookie{{Name: "backbar-session", Value: "fixture", Path: "/"}})
		err := b.signOut(app.String(), "/notes")
		if (err != nil) != signedIn {
			t.Fatalf("still signed in: %v, sign-out error: %v", signedIn, err)
		}
	}
}
