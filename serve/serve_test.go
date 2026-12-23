package serve

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRequestLogRecordsNoPersonalData(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	mux := http.NewServeMux()
	mux.HandleFunc("GET /people/{id}", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	h := RequestLog(log, mux)
	r := httptest.NewRequest("GET", "/people/ann-smith?email=ann@example.org", nil)
	r.Header.Set("Remote-Email", "ann@example.org")
	r.Header.Set("Cookie", "vps_auth_session=secret")
	h.ServeHTTP(httptest.NewRecorder(), r)
	out := buf.String()
	for _, leaked := range []string{"ann", "example.org", "secret", "email="} {
		if strings.Contains(out, leaked) {
			t.Errorf("log contains %q: %s", leaked, out)
		}
	}
	if !strings.Contains(out, `"route":"GET /people/{id}"`) || !strings.Contains(out, `"status":204`) {
		t.Errorf("log lacks route or status: %s", out)
	}
}

func TestPrivateCheckOnlyAnswersReadiness(t *testing.T) {
	t.Setenv("BACKBAR_PRIVATE_CHECK", "1")
	log := slog.New(slog.DiscardHandler)
	ready := false
	p := &probe{log: log, ready: func(context.Context) error {
		if !ready {
			return errors.New("data not ready")
		}
		return nil
	}}
	h := handler(log, p, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("app ran during a private check") }))
	check := func(method, path string, want int) {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
		if rec.Code != want {
			t.Fatalf("%s %s returned %d, want %d", method, path, rec.Code, want)
		}
	}
	check("GET", ReadyPath, 503)
	ready = true
	check("GET", ReadyPath, 200)
	check("GET", "/", 404)
	check("POST", "/notes", 404)
	check("GET", "/healthz", 404)
	check("POST", ReadyPath, 404)
	check("GET", ReadyPath, 200)
}
