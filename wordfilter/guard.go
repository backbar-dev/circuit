package wordfilter

import (
	"html"
	"mime"
	"net/http"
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

// Guard returns middleware that answers a form write with 422 when any text
// field holds a listed word, before the handler runs. It checks the body of a
// POST, PUT or PATCH sent as application/x-www-form-urlencoded or
// multipart/form-data; other requests, and every request when the filter is
// off, pass through untouched. maxBody bounds a multipart form held in memory.
//
// refuse writes the answer. When it is nil the guard writes a small HTML page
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
			if field, bad := f.refuses(r, maxBody); bad {
				refuse(w, r, Refusal{Field: field, Message: Message})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// refuses parses the form, which leaves r.Form and r.PostForm filled for the
// handler, and returns the first field (in name order) holding a listed word.
func (f *Filter) refuses(r *http.Request, maxBody int64) (string, bool) {
	switch r.Method {
	case http.MethodPost, http.MethodPut, http.MethodPatch:
	default:
		return "", false
	}
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var vals map[string][]string
	switch ct {
	case "application/x-www-form-urlencoded":
		if r.ParseForm() != nil {
			return "", false
		}
		vals = r.PostForm
	case "multipart/form-data":
		if r.ParseMultipartForm(maxBody) != nil || r.MultipartForm == nil {
			return "", false
		}
		vals = r.MultipartForm.Value
	default:
		return "", false
	}
	if n, bad := f.firstHit(vals); bad {
		return n, true
	}
	// A handler may read the URL query through FormValue, so the query of a
	// checked write is checked too. Its text is never echoed or logged.
	return f.firstHit(r.URL.Query())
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
