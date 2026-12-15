package router

import (
	"html/template"
	"net/http"
	"net/url"
	"strings"
)

// SignInPrefix is the path on every app address that the proxy sends to the
// sign-in service before any route the app declares (backbar.yaml version
// 1, A3 and A10.3). The app never receives a request under it.
const SignInPrefix = "/_backbar"

// SignInPath is where a refusal page sends a reader to sign in and come back
// to this request: /_backbar/start?rd=<the path and query>. The sign-in
// service starts the hand-off there (A10.3).
//
// The default Options.Deny links to it on a 401, a request with no usable
// identity, and an app's own Deny should do the same. With
// the proxy in front, a reader of a kind the route admits but the sign-in
// service does not offer, such as a network reader or a card on a server
// whose service has neither, is sent to sign in by the proxy and never
// reaches the app. A 401 in the app means the headers were missing or did
// not verify, so the page offers a link rather than redirecting, which
// could loop.
//
// The return path is the request's own, so it always begins with a single
// slash; anything else becomes /.
func SignInPath(r *http.Request) string {
	rd := r.URL.RequestURI()
	if !strings.HasPrefix(rd, "/") || strings.HasPrefix(rd, "//") || strings.HasPrefix(rd, "/\\") {
		rd = "/"
	}
	return SignInPrefix + "/start?rd=" + url.QueryEscape(rd)
}

// SignOutPath is the platform's only sign-out: a same-origin POST to
// /_backbar/sign-out at the app's own address, which the proxy sends to
// the sign-in service. It ends the session at every address, whether or
// not the sign-in host's own cookie has lapsed. A GET, or a POST from
// another origin, ends nothing (A10.5). Backbar supplies the full address
// as the setting SIGN_OUT_URL.
const SignOutPath = SignInPrefix + "/sign-out"

// signOutForm is the control for a layout's header.
var signOutForm = template.Must(template.New("signout").Parse(
	`<form class="sign-out" method="post" action="{{.}}"><button type="submit">Sign out</button></form>`))

// SignOutForm is the sign-out control for a layout: a form that posts to
// SignOutPath at the app's own address. A link cannot sign out, because
// the sign-in service refuses a GET.
func SignOutForm() template.HTML {
	var b strings.Builder
	_ = signOutForm.Execute(&b, SignOutPath)
	return template.HTML(b.String())
}

// signInPage is the default refusal page for a 401. Its text is the
// owner's: a page is never said to open.
var signInPage = template.Must(template.New("signin").Parse(`<!doctype html>
<meta charset="utf-8">
<title>Sign in</title>
<p>This page will be available only after you have signed in.</p>
<p><a href="{{.}}">Sign in</a></p>
`))

// defaultDeny writes the refusal page when Options.Deny is not set: for a
// 401, a short page with a link to sign in and come back; for any other
// status, the status text alone.
func defaultDeny(w http.ResponseWriter, r *http.Request, status int) {
	if status != http.StatusUnauthorized {
		http.Error(w, http.StatusText(status), status)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = signInPage.Execute(w, SignInPath(r))
}
