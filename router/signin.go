package router

import (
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
// Options.Deny calls it for a 401: a request with no usable identity. With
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
