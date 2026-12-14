package router

import (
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
