package router

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/backbar-dev/circuit/access"
	"github.com/backbar-dev/circuit/gateway"
	"github.com/backbar-dev/circuit/internal/verified"
)

const (
	readyPageTimeout = 2 * time.Second // one attempt
	readyPageRetry   = 5 * time.Second // the shortest wait after a failure
	// readyReader is the made-up reader's address. The .invalid domain is
	// reserved, so nobody can own it, and it gives a real request nothing.
	readyReader = "ready-check@circuit.invalid"
)

// ReadyPage returns a readiness check that opens one of the app's signed-in
// pages inside the process, as a made-up reader who holds the page's role:
//
//	lc.Check("signed-in page", rt.ReadyPage("/notes"))
//
// The page must answer 2xx within two seconds. Any other answer, a redirect
// or a refusal included, means that the page did not open. Once the page has
// passed, it is never opened again. ReadyPage panics when no GET route that
// needs a role answers path.
//
// The page is served by a chain built for this check alone, which no outside
// request can reach. It skips what comes before the reader is known: the
// app's wrappers around the router, load shedding, the proxy's address and
// the gateway's headers and signature. The other steps are the route's own.
// A database from package sqlitex refuses writes made with the page's context.
func (rt *Router) ReadyPage(path string) func(context.Context) error {
	u, err := url.ParseRequestURI(path)
	if err != nil || path[0] != '/' {
		panic(fmt.Sprintf("router: ReadyPage needs a path such as /notes, not %q", path))
	}
	origin, _ := url.Parse(rt.opts.PublicOrigin)
	p := &readyPage{path: u.Path, timeout: readyPageTimeout, retry: readyPageRetry}
	p.request = func(ctx context.Context) *http.Request {
		r := &http.Request{Method: http.MethodGet, URL: u, RequestURI: path, Host: origin.Host,
			Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, RemoteAddr: "127.0.0.1:0",
			Header: http.Header{"Accept": {"text/html"}}, Body: http.NoBody}
		return r.Clone(ctx)
	}
	_, pattern := rt.mux.Handler(p.request(context.Background()))
	h, ok := rt.handlers[pattern]
	if !ok {
		panic("router: ReadyPage names " + u.Path + ", but no GET route answers it; register the page first")
	}
	_, routePath := splitPattern(pattern)
	level := rt.levels[routePath]
	id := gateway.Identity{Email: readyReader, Roles: []string{level.RoleName()}, Reader: gateway.ReaderPerson}
	if level.Anonymous() || !level.Allows(id) {
		panic("router: ReadyPage names " + u.Path + ", which is " + level.String() + "; name a page that a person's role opens")
	}
	mux := http.NewServeMux() // gives the handler its pattern and path values
	mux.Handle(pattern, rt.wrap(level, h, func(level access.Level, h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { rt.admit(w, r, level, id, h) })
	}))
	p.page = mux
	return p.check
}

type readyPage struct {
	page           http.Handler
	path           string
	request        func(context.Context) *http.Request
	timeout, retry time.Duration
	running        atomic.Bool // an attempt has not returned, even if its time is up

	mu     sync.Mutex // held for one attempt; guards the fields below
	passed bool
	next   time.Time
	last   error
}

// check ignores its caller's context, so that whoever asks /readyz can
// neither pass a value to the page nor cut the attempt short.
func (p *readyPage) check(context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.passed {
		return nil
	}
	if !p.running.Load() && !time.Now().Before(p.next) {
		p.last = p.open()
		p.passed, p.next = p.last == nil, time.Now().Add(p.retry)
	}
	return p.last
}

// open's errors name the page and the outcome, never what the page or a
// panic said, which could hold somebody's data.
func (p *readyPage) open() error {
	ctx, cancel := context.WithTimeout(verified.MarkReadOnly(context.Background()), p.timeout)
	done := make(chan error, 1)
	p.running.Store(true)
	go func() {
		err := errors.New("the page " + p.path + " panicked when the readiness check opened it")
		defer func() {
			_ = recover()
			p.running.Store(false)
			done <- err
			cancel()
		}()
		w := &statusOnly{header: http.Header{}}
		p.page.ServeHTTP(w, p.request(ctx))
		w.WriteHeader(http.StatusOK) // as net/http does when a handler writes nothing
		err = nil
		if w.status < 200 || w.status > 299 {
			err = fmt.Errorf("the page %s answered %d when the readiness check opened it, and only a 2xx answer counts", p.path, w.status)
		}
	}()
	return p.wait(ctx, done)
}

// wait returns the attempt's result, or an error once its time is up. A
// finished attempt also ends ctx, so a result that is there always counts.
func (p *readyPage) wait(ctx context.Context, done <-chan error) error {
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	select {
	case err := <-done:
		return err
	default:
		return fmt.Errorf("the page %s did not answer the readiness check within %s", p.path, p.timeout)
	}
}

// statusOnly keeps the status of an answer and discards the rest.
type statusOnly struct {
	header http.Header
	status int
}

func (w *statusOnly) Header() http.Header { return w.header }

func (w *statusOnly) WriteHeader(code int) {
	if w.status == 0 && (code < 100 || code > 199) {
		w.status = code
	}
}

func (w *statusOnly) Write(b []byte) (int, error) { w.WriteHeader(http.StatusOK); return len(b), nil }

func (w *statusOnly) Flush() { w.WriteHeader(http.StatusOK) }
