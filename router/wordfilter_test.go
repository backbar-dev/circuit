package router

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/backbar-dev/circuit/access"
	"github.com/backbar-dev/circuit/wordfilter"
)

func TestWordFilterRefusesAFormWhenOn(t *testing.T) {
	for _, tc := range []struct {
		name, on, text string
		wantStatus     int
	}{
		{"on, offensive", "on", "what the fuck", http.StatusUnprocessableEntity},
		{"on, evasion", "on", "f.u.c.k", http.StatusUnprocessableEntity},
		{"on, digit substitution", "on", "5h1t", http.StatusUnprocessableEntity},
		{"on, number", "on", "455", http.StatusOK},
		{"on, dose", "on", "dose 455 mg", http.StatusOK},
		{"on, decimal", "on", "5.5", http.StatusOK},
		{"on, spaced initials", "on", "Dr A S S Smith", http.StatusOK},
		{"on, ordinary", "on", "Scunthorpe class", http.StatusOK},
		{"off, offensive", "off", "what the fuck", http.StatusOK},
		{"unset, offensive", "", "what the fuck", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(wordfilter.Env, tc.on)
			rt := New(Options{PublicOrigin: origin})
			saved := false
			rt.HandleFunc("POST /note", access.Public("test"), func(w http.ResponseWriter, r *http.Request) {
				saved = true
				w.Write([]byte("saved:" + r.PostFormValue("body")))
			})
			form := url.Values{"title": {"Hello"}, "body": {tc.text}}
			req := httptest.NewRequest("POST", "/note", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("Origin", origin)
			rec := httptest.NewRecorder()
			rt.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d", rec.Code, tc.wantStatus)
			}
			body := rec.Body.String()
			if tc.wantStatus == http.StatusUnprocessableEntity {
				if saved {
					t.Error("the handler ran for a refused form")
				}
				if !strings.Contains(body, `data-field="body"`) || !strings.Contains(body, wordfilter.Message) {
					t.Errorf("refusal does not name the field and show the message: %q", body)
				}
				if strings.Contains(body, tc.text) {
					t.Error("the refusal repeats the submitted text")
				}
			} else if !saved || body != "saved:"+tc.text {
				t.Errorf("the handler did not see the form: saved=%v body=%q", saved, body)
			}
		})
	}
}

func TestWordFilterCustomRefusalAndOtherRequests(t *testing.T) {
	var got wordfilter.Refusal
	rt := New(Options{PublicOrigin: origin, WordFilter: wordfilter.New(true),
		WordFilterRefused: func(w http.ResponseWriter, _ *http.Request, ref wordfilter.Refusal) {
			got = ref
			w.WriteHeader(http.StatusUnprocessableEntity)
		}})
	rt.HandleFunc("POST /note", access.Public("test"), func(w http.ResponseWriter, r *http.Request) {})
	rt.HandleFunc("GET /note", access.Public("test"), func(w http.ResponseWriter, r *http.Request) {})
	req := httptest.NewRequest("POST", "/note", strings.NewReader("body=shit&kit_team=x"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", origin)
	rec := httptest.NewRecorder()
	rt.ServeHTTP(rec, req)
	if rec.Code != 422 || got.Field != "body" || got.Message != wordfilter.Message {
		t.Errorf("status %d, refusal %+v", rec.Code, got)
	}
	// A query string is not a submission, and a GET is never checked.
	rec = httptest.NewRecorder()
	rt.ServeHTTP(rec, httptest.NewRequest("GET", "/note?q=shit", nil))
	if rec.Code != 200 {
		t.Errorf("GET status %d, want 200", rec.Code)
	}
}

func TestWordFilterChecksTheQueryOfAPost(t *testing.T) {
	rt := New(Options{PublicOrigin: origin, WordFilter: wordfilter.New(true)})
	saved := false
	rt.HandleFunc("POST /x", access.Public("test"), func(w http.ResponseWriter, r *http.Request) {
		saved = true
	})
	req := httptest.NewRequest("POST", "/x?body=fuck", strings.NewReader("title=Hello"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", origin)
	rec := httptest.NewRecorder()
	rt.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnprocessableEntity || saved {
		t.Errorf("status %d, saved %v, want 422 and not saved", rec.Code, saved)
	}
	if strings.Contains(rec.Body.String(), "fuck") {
		t.Error("the refusal repeats the query text")
	}
}

// formParts writes a multipart form with one part for each header and text.
func formParts(parts ...[2]string) string {
	var b strings.Builder
	for _, p := range parts {
		b.WriteString("--b\r\nContent-Disposition: form-data; " + p[0] + "\r\n\r\n" + p[1] + "\r\n")
	}
	return b.String() + "--b--\r\n"
}

func TestWordFilterRefusesAFormThatCannotBeReadCompletely(t *testing.T) {
	const (
		urlencoded = "application/x-www-form-urlencoded"
		multipart  = "multipart/form-data; boundary=b"
	)
	whole := formParts([2]string{`name="body"`, "shit"})
	large := strings.Repeat("a", 2048)
	for _, tc := range []struct {
		name, target, contentType, body string
		undeclared                      bool // the request does not give its length
		on, off                         int  // the status with the filter on and off
	}{
		{name: "urlencoded, body", target: "/x", contentType: urlencoded, body: "body=shit&x=%zz", on: 400, off: 200},
		{name: "urlencoded, address", target: "/x?x=%zz", contentType: urlencoded, body: "body=shit", on: 400, off: 200},
		{name: "urlencoded, listed word in the address", target: "/x?body=shit&x=%zz", contentType: urlencoded, body: "title=Hello", on: 400, off: 200},
		{name: "urlencoded, semicolon in the address", target: "/x?a=1;b=2", contentType: urlencoded, body: "body=Hello", on: 400, off: 200},
		{name: "urlencoded, duplicate field in the body", target: "/x", contentType: urlencoded, body: "body=shit&body=%zz", on: 400, off: 200},
		{name: "urlencoded, duplicate field in the address", target: "/x?body=%zz", contentType: urlencoded, body: "body=shit", on: 400, off: 200},
		{name: "urlencoded, content type", target: "/x", contentType: urlencoded + "; x", body: "body=shit", on: 400, off: 200},
		{name: "multipart, body", target: "/x", contentType: multipart, body: strings.TrimSuffix(whole, "--b--\r\n"), on: 400, off: 200},
		{name: "multipart, address", target: "/x?x=%zz", contentType: multipart, body: whole, on: 400, off: 200},
		{name: "multipart, semicolon in the address", target: "/x?a=1;b=2", contentType: multipart, body: whole, on: 400, off: 200},
		{name: "multipart, duplicate field in the address", target: "/x?body=%zz", contentType: multipart, body: whole, on: 400, off: 200},
		{name: "no form, address", target: "/x?body=shit&x=%zz", contentType: "application/json", body: "{}", on: 400, off: 200},
		{name: "no form, listed word in the address", target: "/x?body=shit", contentType: "application/json", body: "{}", on: 422, off: 200},
		{name: "urlencoded, too large", target: "/x", contentType: urlencoded, body: "body=" + large, undeclared: true, on: 413, off: 200},
		{name: "multipart, too large", target: "/x", contentType: multipart, body: formParts([2]string{`name="body"`, large}), undeclared: true, on: 413, off: 200},
	} {
		for _, on := range []bool{true, false} {
			rt := New(Options{PublicOrigin: origin, MaxBody: 1024, WordFilter: wordfilter.New(on)})
			ran := false
			rt.HandleFunc("POST /x", access.Public("test"), func(w http.ResponseWriter, r *http.Request) {
				ran = true
				_ = r.FormValue("body")
			})
			req := httptest.NewRequest("POST", tc.target, strings.NewReader(tc.body))
			if tc.undeclared {
				req.ContentLength = -1
			}
			req.Header.Set("Content-Type", tc.contentType)
			req.Header.Set("Origin", origin)
			rec := httptest.NewRecorder()
			rt.ServeHTTP(rec, req)
			want := tc.off
			if on {
				want = tc.on
			}
			if rec.Code != want || ran != (want == 200) {
				t.Errorf("%s, filter on=%v: status %d, handler ran=%v, want %d", tc.name, on, rec.Code, ran, want)
			}
		}
	}
}

func TestWordFilterLeavesReadableRequestsToTheHandler(t *testing.T) {
	for _, tc := range []struct{ name, target, contentType, body, want string }{
		{"urlencoded", "/x?q=1", "application/x-www-form-urlencoded", "body=a%3Bb&body=c", "a;b"},
		{"multipart", "/x?q=1", "multipart/form-data; boundary=b", formParts([2]string{`name="body"`, "50% off; today"}), "50% off; today"},
		{"json", "/x", "application/json", `{"a":1}`, `{"a":1}`},
		{"no body", "/x", "", "", ""},
	} {
		rt := New(Options{PublicOrigin: origin, WordFilter: wordfilter.New(true)})
		got := "not run"
		rt.HandleFunc("POST /x", access.Public("test"), func(w http.ResponseWriter, r *http.Request) {
			if got = r.PostFormValue("body"); got == "" && r.Body != nil {
				b, _ := io.ReadAll(r.Body)
				got = string(b)
			}
		})
		req := httptest.NewRequest("POST", tc.target, strings.NewReader(tc.body))
		if tc.contentType == "" {
			req.Body = nil
		} else {
			req.Header.Set("Content-Type", tc.contentType)
		}
		req.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		rt.ServeHTTP(rec, req)
		if rec.Code != 200 || got != tc.want {
			t.Errorf("%s: status %d, handler read %q, want %q", tc.name, rec.Code, got, tc.want)
		}
	}
}

func TestWordFilterCoversOtherMethods(t *testing.T) {
	const (
		urlencoded = "application/x-www-form-urlencoded"
		multipart  = "multipart/form-data; boundary=b"
	)
	word := formParts([2]string{`name="body"`, "shit"})
	large := "body=" + strings.Repeat("a", 2048)
	for _, tc := range []struct {
		name, method, target, contentType, body string
		undeclared                              bool // the request does not give its length
		on                                      int  // the status with the filter on; it is 200 with it off
	}{
		{name: "multipart", method: "DELETE", target: "/x", contentType: multipart, body: word, on: 422},
		{name: "urlencoded", method: "DELETE", target: "/x", contentType: urlencoded, body: "body=shit", on: 422},
		{name: "address", method: "DELETE", target: "/x?body=shit", on: 422},
		{name: "another method", method: "REPORT", target: "/x", contentType: multipart, body: word, on: 422},
		{name: "multipart, incomplete", method: "DELETE", target: "/x", contentType: multipart, body: strings.TrimSuffix(word, "--b--\r\n"), on: 400},
		{name: "urlencoded, incomplete", method: "DELETE", target: "/x", contentType: urlencoded, body: "body=a&x=%zz", on: 400},
		{name: "address, incomplete", method: "DELETE", target: "/x?x=%zz", on: 400},
		{name: "urlencoded, too large", method: "DELETE", target: "/x", contentType: urlencoded, body: large, undeclared: true, on: 413},
		{name: "no text", method: "DELETE", target: "/x", on: 200},
		{name: "ordinary text", method: "DELETE", target: "/x?q=1", contentType: urlencoded, body: "body=Hello", on: 200},
		{name: "json", method: "DELETE", target: "/x", contentType: "application/json", body: `{"a":1}`, on: 200},
		{name: "get", method: "GET", target: "/x?body=shit", on: 200},
		{name: "head", method: "HEAD", target: "/x?body=shit", on: 200},
		{name: "options", method: "OPTIONS", target: "/x?body=shit", on: 200},
		{name: "trace", method: "TRACE", target: "/x?body=shit", on: 200},
	} {
		for _, on := range []bool{true, false} {
			rt := New(Options{PublicOrigin: origin, MaxBody: 1024, WordFilter: wordfilter.New(on)})
			ran, got := false, ""
			rt.HandleFunc("/x", access.Public("test"), func(w http.ResponseWriter, r *http.Request) {
				ran = true
				b, _ := io.ReadAll(r.Body)
				got = string(b)
			})
			req := httptest.NewRequest(tc.method, tc.target, strings.NewReader(tc.body))
			if tc.undeclared {
				req.ContentLength = -1
			}
			if tc.contentType != "" {
				req.Header.Set("Content-Type", tc.contentType)
			}
			req.Header.Set("Origin", origin)
			rec := httptest.NewRecorder()
			rt.ServeHTTP(rec, req)
			want := 200
			if on {
				want = tc.on
			}
			if rec.Code != want || ran != (want == 200) {
				t.Errorf("%s, filter on=%v: status %d, handler ran=%v, want %d", tc.name, on, rec.Code, ran, want)
			}
			if !ran && rec.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("%s: the refusal may be stored", tc.name)
			}
			if ran && tc.on == 200 && got != tc.body {
				t.Errorf("%s: the handler read the body %q, want %q", tc.name, got, tc.body)
			}
		}
	}
}

func TestWordFilterRefusesTooManyParts(t *testing.T) {
	rt := New(Options{PublicOrigin: origin, MaxBody: 1 << 20, WordFilter: wordfilter.New(true)})
	ran := false
	rt.HandleFunc("POST /x", access.Public("test"), func(http.ResponseWriter, *http.Request) { ran = true })
	parts := make([][2]string, 1001) // net/http reads at most 1000
	for i := range parts {
		parts[i] = [2]string{`name="a"`, "b"}
	}
	req := httptest.NewRequest("POST", "/x", strings.NewReader(formParts(parts...)))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=b")
	req.Header.Set("Origin", origin)
	rec := httptest.NewRecorder()
	rt.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge || ran || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("status %d, handler ran=%v, Cache-Control %q, want 413, not run and no-store", rec.Code, ran, rec.Header().Get("Cache-Control"))
	}
}
