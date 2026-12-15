package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseFeatures(t *testing.T) {
	f, err := ParseFeatures(strings.NewReader(`{"backbar-sign-in": 1, "features": ["cards", "directory", "fax"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if !f.Has(FeatureCards) || !f.Has(FeatureDirectory) || f.Has(FeatureNetworkReaders) || len(f.Unknown) != 1 || f.Unknown[0] != "fax" {
		t.Fatalf("got %+v", f)
	}
	if f, err := ParseFeatures(strings.NewReader(`{"backbar-sign-in": 1, "features": []}`)); err != nil || f.Has(FeatureCards) {
		t.Fatalf("no features: %+v, %v", f, err)
	}
	for _, bad := range []string{
		``, `[]`, `{"features": []}`, `{"backbar-sign-in": 2, "features": []}`,
		`{"backbar-sign-in": 1}`, `{"backbar-sign-in": 1, "features": "cards"}`,
		`{"backbar-sign-in": 1, "features": [1]}`, `{"backbar-sign-in": 1, "features": []} {}`,
		`{"backbar-sign-in": 1, "features": ["` + strings.Repeat("a", 70<<10) + `"]}`,
	} {
		if _, err := ParseFeatures(strings.NewReader(bad)); err == nil {
			t.Errorf("accepted %.60q", bad)
		}
	}
}

func TestFetchFeatures(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/features" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"backbar-sign-in": 1, "features": ["network-readers"]}`))
	}))
	defer srv.Close()
	f, err := FetchFeatures(context.Background(), srv.Client(), srv.URL+"/")
	if err != nil || !f.Has(FeatureNetworkReaders) {
		t.Fatalf("%+v, %v", f, err)
	}
	if _, err := FetchFeatures(context.Background(), srv.Client(), srv.URL+"/nothing"); err == nil {
		t.Fatal("a 404 was read as features")
	}
}
