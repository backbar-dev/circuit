// Package router registers an app's routes, each with an access level, and
// enforces that level on every request. It also generates the app's Caddy
// snippet from the same list (see caddy.go), so the app's gate and Caddy's
// gate are built from one declaration and cannot disagree.
//
// On a gated route the router reads the identity headers, refuses the
// request if they are missing, repeated or malformed, and refuses it again
// unless the level admits the identity, whatever Caddy has already decided.
// With GATEWAY_ASSERTION set, it also checks the gateway's signed identity
// assertion: in warn mode it logs a failure, and in enforce mode it refuses
// the request with 401 (see gateway.Verifier).
// On a public or webhook route it deletes the identity headers before the
// handler runs, so a handler there can never act on a forged identity.
package router

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/backbar-dev/circuit/access"
	"github.com/backbar-dev/circuit/frame"
	"github.com/backbar-dev/circuit/gateway"
	"github.com/backbar-dev/circuit/internal/proxyaddr"
	"github.com/backbar-dev/circuit/internal/removed"
	"github.com/backbar-dev/circuit/internal/verified"
	"github.com/backbar-dev/circuit/secure"
	"github.com/backbar-dev/circuit/wordfilter"
)

// Options configure a Router.
type Options struct {
	// Frame, from frame.FromEnv, lets one origin frame the app and sends
	// top-level visits into it. The zero value is off.
	Frame frame.Config
	// PublicOrigin is the app's address as browsers see it, such as
	// "https://bookings.example.org". Writes from any other origin are
	// refused. Required.
	PublicOrigin string
	// MaxBody caps every request body except a webhook's. Default 64 KiB.
	MaxBody int64
	// MaxWebhookBody caps a webhook body, in the app and in Caddy.
	// Default 256 KiB.
	MaxWebhookBody int64
	// Deny writes the refusal page. status is 401 (no usable identity),
	// 403 (identity not admitted, or a cross-site write). The default
	// writes plain text.
	Deny func(w http.ResponseWriter, r *http.Request, status int)

	// MaxInFlight caps the requests the app answers at once. A request
	// beyond it waits in a queue of MaxQueue for up to QueueWait, and is
	// otherwise answered 503 with Retry-After at once, so that a burst
	// slows nobody already being served and the app never runs out of
	// memory. 0 takes the default (DefaultMaxInFlight, 32); a negative
	// value switches shedding off. GET /healthz is never shed, so the
	// container's health check does not fail under load.
	MaxInFlight int
	// MaxQueue is how many requests may wait for a free slot. 0 takes the
	// default (DefaultMaxQueue, 64); a negative value means none wait.
	MaxQueue int
	// QueueWait is how long a queued request waits before it is answered
	// 503. 0 takes the default (DefaultQueueWait, 500 ms).
	QueueWait time.Duration
	// RetryAfter is the delay a 503 asks the client to wait, rounded up to
	// whole seconds. 0 takes the default (DefaultRetryAfter, 2 s).
	RetryAfter time.Duration
	// AppName is the app's display name, the title in app.yaml, which the
	// busy answer names: "<AppName> has more requests than it can answer
	// at the moment." Empty reads "This app".
	AppName string
	// App is the app's name as the gateway knows it: app.yaml's name, which
	// the generated snippet passes to every import role guard and the
	// gateway signs as the assertion's audience. It is required when
	// GATEWAY_ASSERTION is warn or enforce.
	App string
	// Assertion checks the gateway's signed identity assertion on every
	// gated request. Nil builds one from the environment with
	// gateway.VerifierFromEnv(App): GATEWAY_ASSERTION (off, warn or
	// enforce; default off) and GATEWAY_SIGNING_KEYS_FILE (default
	// /etc/vps-auth/signing-keys.pub).
	Assertion *gateway.Verifier
	// ProxyAddress is the address of the proxy, the only connection source
	// from which the identity headers are believed. A request from any other
	// address is a stranger's: its Remote-* headers are deleted and it is
	// refused on a gated route. Empty reads BACKBAR_PROXY_ADDRESS, which the
	// platform supplies to copies rendered from backbar.yaml. With neither
	// set, a production binary will not serve a gated route: serve refuses
	// to start it, and the router answers every gated request 503 and logs
	// why once. Only a binary built with -tags dev or -tags kittest then
	// believes the headers from any source, and logs that once at start-up.
	ProxyAddress string
	// Log receives the start-up line that names the assertion's mode, and
	// the verifier's reports when Assertion is nil. Default slog.Default().
	Log *slog.Logger

	// WordFilter refuses a form whose text holds a word from the
	// kit's small list, with 422, and one that cannot be read completely,
	// with 400 (package wordfilter). Nil builds one from
	// the environment with wordfilter.FromEnv: WORD_FILTER (on or off;
	// default off). It never applies to a webhook.
	WordFilter *wordfilter.Filter
	// WordFilterRefused writes the 422 answer when the word filter refuses a
	// form, so that an app can show wordfilter.Message beside the field named
	// in the Refusal. Nil writes a small page that shows the message.
	WordFilterRefused func(w http.ResponseWriter, r *http.Request, ref wordfilter.Refusal)

	// Busy writes the busy page, as Deny writes the refusal page, with the
	// sentence from BusyMessage. The router has already set Retry-After
	// and Cache-Control: no-store, and the status is always 503 whatever
	// Busy writes. Keep it cheap: it runs for every request turned away,
	// outside the limit, so it must not touch the database. The default
	// writes the sentence as plain text.
	Busy func(w http.ResponseWriter, r *http.Request, message string)
}

// Route is one registered route.
type Route struct {
	Pattern string // as given, such as "GET /admin/{id}"
	Method  string // "" when the pattern names none
	Path    string // the path part of the pattern
	Level   access.Level
}

// Router is an http.Handler.
type Router struct {
	mux    *http.ServeMux
	opts   Options
	routes []Route
	levels map[string]access.Level // path -> level
	// handlers holds each route's own handler by pattern, for ReadyPage.
	handlers map[string]http.Handler
	// sealed is set by the first request; registering a route after that
	// panics. Atomic, because requests are served concurrently.
	sealed atomic.Bool
	// removedOnce makes the refusal of a removed setting log once.
	removedOnce sync.Once
	// shed bounds the requests answered at once; nil when switched off.
	shed *shedder
	// assert checks the signed identity assertion; its mode may be off.
	assert *gateway.Verifier
	// proxy is the one source the identity headers are believed from.
	proxy gateway.Proxy
	// noProxy is set when the proxy has no address and this binary requires
	// one (package proxyaddr): every gated route is then refused.
	noProxy bool
	// noProxyOnce makes that refusal log once.
	noProxyOnce sync.Once
}

// proxyRequired reports whether this binary requires a proxy address before
// it believes identity headers (proxyaddr.Required). A test may replace it to
// exercise either kind of binary.
var proxyRequired = proxyaddr.Required

// New returns a Router with /healthz already registered as public.
func New(opts Options) *Router {
	if !secure.ExactOrigin(opts.PublicOrigin) {
		panic("router: Options.PublicOrigin must be an origin alone, such as https://app.example.org, with no path, query or credentials")
	}
	if opts.MaxBody == 0 {
		opts.MaxBody = 64 << 10
	}
	if opts.MaxWebhookBody == 0 {
		opts.MaxWebhookBody = 256 << 10
	}
	if opts.Deny == nil {
		opts.Deny = func(w http.ResponseWriter, r *http.Request, status int) {
			http.Error(w, http.StatusText(status), status)
		}
	}
	if opts.Assertion == nil {
		v, err := gateway.VerifierFromEnv(opts.App, opts.Log)
		if err != nil {
			panic("router: " + err.Error())
		}
		opts.Assertion = v
	} else if opts.Assertion.Mode() != gateway.AssertionOff && opts.App != "" && opts.Assertion.App() != opts.App {
		panic("router: Options.Assertion checks the audience " + opts.Assertion.App() + ", but Options.App is " + opts.App)
	}
	pa := opts.ProxyAddress
	if pa == "" {
		pa = os.Getenv(gateway.EnvProxyAddress)
	}
	proxy, err := gateway.ParseProxy(pa)
	if err != nil {
		panic("router: " + err.Error())
	}
	noProxy := !proxy.Set() && proxyRequired()
	if !proxy.Set() && !noProxy {
		log := opts.Log
		if log == nil {
			log = slog.Default()
		}
		log.Warn("router: " + gateway.EnvProxyAddress + " is not set, so identity headers are accepted from any source on the app's network")
	}
	if opts.WordFilter == nil {
		wf, err := wordfilter.FromEnv()
		if err != nil {
			panic("router: " + err.Error())
		}
		opts.WordFilter = wf
	}
	if m := opts.Assertion.Mode(); m != gateway.AssertionOff {
		log := opts.Log
		if log == nil {
			log = slog.Default()
		}
		log.Info("signed identity: "+m.String(), "app", opts.Assertion.App(), "keys", len(opts.Assertion.KeyIDs()), "file", opts.Assertion.KeysFile())
	}
	rt := &Router{mux: http.NewServeMux(), opts: opts, levels: map[string]access.Level{}, handlers: map[string]http.Handler{}, shed: newShedder(opts), assert: opts.Assertion, proxy: proxy, noProxy: noProxy}
	gateway.NoteRouterMode(opts.Assertion.Mode())
	if os.Getenv(frame.EnvAncestor) != "" && !opts.Frame.On() {
		lg := opts.Log
		if lg == nil {
			lg = slog.Default()
		}
		lg.Warn("framing: FRAME_ANCESTOR is set, but the app passes no frame.Config in router.Options.Frame, so it refuses to be framed; build one with frame.FromEnv")
	}
	rt.HandleFunc("GET /healthz", access.Public("container health check"), func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if err := removed.Check(); err != nil {
			// A server still configured for a removed feature fails the
			// health check, so that a deploy keeps the previous release.
			// serve.RunWith and ownership.New refuse at start-up; this is
			// the backstop for an app that starts its router some other way.
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok\n"))
	})
	if gateway.DevHandler != nil {
		// Dev builds only. Not a Route, so it never reaches the Caddy snippet.
		rt.mux.Handle("/dev/identity", secure.Headers(gateway.DevHandler))
	}
	return rt
}

// HandleFunc is Handle for a function.
func (rt *Router) HandleFunc(pattern string, level access.Level, h http.HandlerFunc) {
	rt.Handle(pattern, level, h)
}

// Handle registers h at pattern (Go's ServeMux syntax, without a host) with
// the given access level. A path has exactly one level whatever the method,
// because Caddy matches on the path alone. It panics on a misuse, so the
// mistake stops the app at start-up rather than at the first request.
func (rt *Router) Handle(pattern string, level access.Level, h http.Handler) {
	if rt.sealed.Load() {
		panic("router: Handle after ServeHTTP")
	}
	if !level.Valid() {
		panic("router: " + pattern + " has no access level")
	}
	if _, verified := h.(interface{ VerifiesSignatures() }); level.IsWebhook() && !verified {
		panic("router: " + pattern + " is a webhook route, so its handler must come from webhook.Handler, which verifies every delivery")
	}
	method, path := splitPattern(pattern)
	if KitPath(path) {
		panic("router: " + pattern + " is under /_kit, which the kit keeps for itself")
	}
	if prev, ok := rt.levels[path]; ok && !prev.Equal(level) {
		panic(fmt.Sprintf("router: %s is %s, but %s was already registered as %s; a path has one access level", pattern, level, path, prev))
	}
	if strings.HasPrefix(path, "/dev/") {
		panic("router: /dev/ is reserved for the dev stand-in")
	}
	if rt.noProxy && !level.Anonymous() {
		// serve refuses to start an app with a gated route it cannot trust.
		proxyaddr.Note(pattern)
	}
	rt.levels[path] = level
	rt.routes = append(rt.routes, Route{Pattern: pattern, Method: method, Path: path, Level: level})
	rt.mux.Handle(pattern, rt.wrap(level, h, rt.gate))
	rt.handlers[pattern] = h
}

func splitPattern(p string) (method, path string) {
	p = strings.TrimSpace(p)
	if i := strings.IndexAny(p, " \t"); i >= 0 {
		method, path = p[:i], strings.TrimSpace(p[i+1:])
	} else {
		path = p
	}
	if !strings.HasPrefix(path, "/") {
		panic("router: pattern " + p + " must not name a host and must start with /")
	}
	return method, path
}

func (rt *Router) refuse(status int) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) { rt.opts.Deny(w, r, status) }
}

// wrap builds the chain for one route. Read it top to bottom: headers, body
// cap, then the level's own checks, then the handler. On a gated route,
// identify is the step that decides who is asking: gate for every request, and
// the made-up reader for ReadyPage's separate chain.
func (rt *Router) wrap(level access.Level, h http.Handler, identify func(access.Level, http.Handler) http.Handler) http.Handler {
	var inner http.Handler
	switch {
	case level.IsWebhook():
		// No same-origin check (an outside service is the sender) and no
		// identity; the handler must verify the signature (package webhook).
		inner = secure.LimitBody(rt.opts.MaxWebhookBody, stripIdentity(h))
	case level.Anonymous():
		inner = secure.LimitBody(rt.opts.MaxBody,
			secure.SameOrigin(rt.opts.PublicOrigin, rt.refuse(http.StatusForbidden))(rt.words(stripIdentity(h))))
	default:
		inner = secure.NoStore(secure.LimitBody(rt.opts.MaxBody,
			secure.SameOrigin(rt.opts.PublicOrigin, rt.refuse(http.StatusForbidden))(identify(level, rt.words(h)))))
	}
	return secure.HeadersFramedBy(rt.opts.Frame.Ancestor(), dropTeamHeader(inner))
}

// words applies the word filter, when it is on, after the request has passed
// the same-origin check and the level's own checks, so that only a person
// admitted to the route learns what the filter refuses.
func (rt *Router) words(h http.Handler) http.Handler {
	return rt.opts.WordFilter.Guard(rt.opts.MaxBody, rt.opts.WordFilterRefused)(h)
}

// dropTeamHeader deletes Remote-Tenant and Remote-Team on every route.
// Teams have been removed from Backbar and the gateway never sends either,
// so any copy came from somewhere else, and nothing may read it.
func dropTeamHeader(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gateway.DeleteHeader(r.Header, gateway.HeaderTenant)
		gateway.DeleteHeader(r.Header, gateway.HeaderTeam)
		h.ServeHTTP(w, r)
	})
}

func stripIdentity(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gateway.StripHeaders(r)
		h.ServeHTTP(w, r)
	})
}

func (rt *Router) gate(level access.Level, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := removed.Check(); err != nil {
			rt.removedOnce.Do(func() {
				lg := rt.opts.Log
				if lg == nil {
					lg = slog.Default()
				}
				lg.Error("router: " + err.Error())
			})
			rt.opts.Deny(w, r, http.StatusServiceUnavailable)
			return
		}
		if rt.noProxy {
			// A production binary with no proxy address cannot tell the
			// proxy's identity headers from a stranger's, so it believes
			// none and serves no gated route.
			rt.noProxyOnce.Do(func() {
				lg := rt.opts.Log
				if lg == nil {
					lg = slog.Default()
				}
				lg.Error("router: " + proxyaddr.Missing(r.Pattern).Error())
			})
			rt.opts.Deny(w, r, http.StatusServiceUnavailable)
			return
		}
		if !rt.proxy.Trusts(r) {
			// A stranger: the connection is not from the proxy, so every
			// identity header on it is the sender's own writing.
			gateway.StripHeaders(r)
		}
		id, err := gateway.FromRequest(r)
		if err != nil {
			rt.opts.Deny(w, r, http.StatusUnauthorized)
			return
		}
		mode := rt.assert.Mode()
		if mode != gateway.AssertionOff && !id.Dev {
			a, err := rt.assert.Verify(r)
			switch {
			case err == nil:
				id.Reader = a.Reader
			case mode == gateway.AssertionEnforce:
				rt.opts.Deny(w, r, http.StatusUnauthorized)
				return
			default:
				rt.assert.Report(r, err)
			}
		}
		rt.admit(w, r, level, id, h)
	})
}

// admit runs h for the reader id if the level allows it.
func (rt *Router) admit(w http.ResponseWriter, r *http.Request, level access.Level, id gateway.Identity, h http.Handler) {
	if !level.Allows(id) {
		rt.opts.Deny(w, r, http.StatusForbidden)
		return
	}
	ctx := verified.MarkPerson(verified.Mark(gateway.WithIdentity(r.Context(), id)), id.Email, id.Card, id.Roles)
	h.ServeHTTP(w, r.WithContext(ctx))
}

// ServeHTTP dispatches to the registered routes, through the shedder.
// Webhooks are shed like any other request: a sender retries a delivery
// that is answered 503.
func (rt *Router) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !rt.sealed.Load() {
		rt.sealed.Store(true)
	}
	// The router that serves the request is the one whose mode the health
	// probes report (package serve).
	gateway.NoteRouterMode(rt.assert.Mode())
	gateway.DeleteHeader(r.Header, gateway.HeaderTenant)
	gateway.DeleteHeader(r.Header, gateway.HeaderTeam)
	if rt.opts.Frame.On() {
		w.Header().Add("Vary", "Sec-Fetch-Dest, Sec-Fetch-Mode")
		if loc, ok := rt.intoDesk(r); ok {
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, loc, http.StatusSeeOther)
			return
		}
	}
	if KitPath(r.URL.Path) {
		// The kit keeps its paths for itself, and no app route answers
		// under them, whatever catch-all route the app registers.
		rt.opts.Deny(w, r, http.StatusNotFound)
		return
	}
	if rt.shed == nil || r.URL.Path == "/healthz" {
		rt.mux.ServeHTTP(w, r)
		return
	}
	rt.shed.serve(w, r, rt.mux)
}

// Routes returns the registered routes sorted by path then method.
func (rt *Router) Routes() []Route {
	out := append([]Route(nil), rt.routes...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Method < out[j].Method
	})
	return out
}

// Table prints the routes as "method path level" lines, for `-routes`.
func (rt *Router) Table() string {
	var b strings.Builder
	for _, r := range rt.Routes() {
		m := r.Method
		if m == "" {
			m = "*"
		}
		fmt.Fprintf(&b, "%-6s %-40s %s\n", m, r.Path, r.Level)
	}
	return b.String()
}

// KitPath reports whether path is under /_kit, which the kit keeps for
// itself. The router answers 404 for every such request and
// refuses to register a route there.
func KitPath(path string) bool {
	p := strings.ToLower(path)
	return p == "/_kit" || strings.HasPrefix(p, "/_kit/")
}

// intoDesk reports where to send a top-level visit when framing is on: a
// GET or HEAD the browser marks as a document navigation, for a path that is
// not a health probe or a webhook, short enough for the desk and with no
// dot segments. Anything else, including a request without Sec-Fetch
// headers, is served as it is.
func (rt *Router) intoDesk(r *http.Request) (string, bool) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return "", false
	}
	if d, m := r.Header.Values("Sec-Fetch-Dest"), r.Header.Values("Sec-Fetch-Mode"); len(d) != 1 || len(m) != 1 || d[0] != "document" || m[0] != "navigate" {
		return "", false
	}
	p := r.URL.EscapedPath()
	// An escaped path over 400 characters or a query over 1024, and any
	// path that path.Clean would change (a dot segment, a doubled slash, a
	// trailing slash), is served as it is rather than sent to the desk.
	// The exclusions compare the decoded path, so a percent-encoded
	// spelling such as /%5fkit or /%68ealthz is excluded too.
	if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" || KitPath(r.URL.Path) || KitPath(p) || len(p) > 400 || len(r.URL.RawQuery) > 1024 ||
		path.Clean(r.URL.Path) != r.URL.Path || strings.Contains(strings.ToLower(p), "%2e") || !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") {
		return "", false
	}
	if l, ok := rt.levels[r.URL.Path]; ok && l.IsWebhook() {
		return "", false
	}
	if _, pattern := rt.mux.Handler(r); pattern != "" {
		_, pp := splitPattern(pattern)
		if l, ok := rt.levels[pp]; ok && l.IsWebhook() {
			return "", false
		}
	}
	u := url.URL{Scheme: "https", Host: strings.TrimPrefix(rt.opts.Frame.Ancestor(), "https://"),
		RawPath: "/" + rt.opts.Frame.App() + p, RawQuery: r.URL.RawQuery}
	u.Path, _ = url.PathUnescape(u.RawPath)
	return u.String(), true
}
