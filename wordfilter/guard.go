package wordfilter

import (
	"bytes"
	"errors"
	"html"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"sort"
)

// skipField is the form field that carried a team's identifier before teams
// were removed from Backbar. It is still skipped, so that the filter refuses
// exactly what it refused before, and a page from an older release posted
// during a deploy is judged as it was then.
const skipField = "kit_team"

// Refusal is what a refused form is answered with. Field is the name of the
// first form field that held a listed word, and Message is the text to show
// beside it. The submitted text is never part of it.
type Refusal struct {
	Field   string
	Message string
}

// Guard returns middleware that answers a form with 422 when any text
// field holds a listed word, before the handler runs. It checks every request
// but a GET, HEAD, OPTIONS or TRACE: its query, and a body sent as
// application/x-www-form-urlencoded or multipart/form-data. A form that cannot
// be read completely is refused with 400, or 413 when it is too large. Other
// requests, and every request when the filter is off, pass through untouched.
// maxBody bounds a multipart form held in memory.
//
// refuse writes the 422 answer. When it is nil the guard writes a small HTML page
// that shows Message, with status 422. An app that wants the message beside
// the field passes its own refuse, which receives the field's name, and
// renders its form again. Nothing the person typed is logged.
func (f *Filter) Guard(maxBody int64, refuse func(w http.ResponseWriter, r *http.Request, ref Refusal)) func(http.Handler) http.Handler {
	if refuse == nil {
		refuse = defaultRefuse
	}
	return func(next http.Handler) http.Handler {
		if !f.On() {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			field, bad, err := f.refuses(r, maxBody)
			if err != nil {
				refuseUnread(w, err)
				return
			}
			if bad {
				refuse(w, r, Refusal{Field: field, Message: Message})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// refuses reads the whole form, which leaves r.Form and r.PostForm filled for
// the handler, and returns the first field (in name order) holding a listed
// word. The error is that of a form that cannot be read completely, and it must
// stop the request here, because the handler does not see it.
func (f *Filter) refuses(r *http.Request, maxBody int64) (string, bool, error) {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
		return "", false, nil
	}
	if r.Body == nil {
		r.Body = http.NoBody // a request made in a test; ParseForm calls it an error
	}
	body, err := otherBody(r)
	if err != nil {
		return "", false, err
	}
	if err := r.ParseForm(); err != nil {
		return "", false, err
	}
	if err := r.ParseMultipartForm(maxBody); err != nil && !errors.Is(err, http.ErrNotMultipart) {
		return "", false, err
	}
	// A handler may read the URL query through FormValue, so the query is
	// checked too, whatever the body holds. It is parsed here as well, in case
	// something before the guard has already parsed the form.
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return "", false, err
	}
	for _, vals := range []url.Values{body, r.PostForm} {
		if n, bad := f.firstHit(vals); bad {
			return n, true, nil
		}
	}
	n, bad := f.firstHit(query)
	return n, bad, nil
}

// otherBody reads the urlencoded body of a request whose method is not POST,
// PUT or PATCH, for which ParseForm leaves the body alone. The handler still
// finds the whole body in r.Body. For any other request it returns nothing.
func otherBody(r *http.Request) (url.Values, error) {
	switch r.Method {
	case http.MethodPost, http.MethodPut, http.MethodPatch:
		return nil, nil
	}
	var read bytes.Buffer
	body := r.Body
	post := r.WithContext(r.Context())
	post.Method, post.Form, post.PostForm = http.MethodPost, nil, nil
	post.Body = io.NopCloser(io.TeeReader(body, &read))
	err := post.ParseForm()
	r.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(&read, body), body}
	return post.PostForm, err
}

// refuseUnread answers a form that could not be read completely: 413 when it
// is too large, as secure.LimitBody answers, and otherwise 400.
func refuseUnread(w http.ResponseWriter, err error) {
	w.Header().Set("Cache-Control", "no-store")
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) || errors.Is(err, multipart.ErrMessageTooLarge) {
		http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
		return
	}
	http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
}

func (f *Filter) firstHit(vals map[string][]string) (string, bool) {
	names := make([]string, 0, len(vals))
	for n := range vals {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if n == skipField {
			continue
		}
		for _, v := range vals[n] {
			if f.Check(v) {
				return n, true
			}
		}
	}
	return "", false
}

func defaultRefuse(w http.ResponseWriter, _ *http.Request, ref Refusal) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusUnprocessableEntity)
	_, _ = w.Write([]byte(`<!doctype html><html lang="en-AU"><head><meta charset="utf-8"><title>Not saved</title></head><body>` +
		`<p role="alert" data-field="` + html.EscapeString(ref.Field) + `">` + html.EscapeString(ref.Message) + `</p></body></html>`))
}
