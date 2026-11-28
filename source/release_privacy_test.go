package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWidgetCORSOnlyForSandboxedAssets(t *testing.T) {
	const host = "127.0.0.1:32971"
	handler := (&app{}).handler(host, "test-session")
	for _, tt := range []struct {
		path, origin string
		wantStatus   int
		wantCORS     string
	}{
		{"/vendor/lean-infoview/frame.css", "null", 200, "null"},
		{"/vendor/lean-infoview/frame.css", "http://" + host, 200, ""},
		{"/vendor/lean-infoview/frame.css", "https://example.invalid", 403, ""},
		{"/api/settings", "null", 403, ""},
		{"/", "null", 403, ""},
	} {
		r := httptest.NewRequest(http.MethodGet, "http://"+host+tt.path, nil)
		r.Header.Set("Origin", tt.origin)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		if rec.Code != tt.wantStatus || rec.Header().Get("Access-Control-Allow-Origin") != tt.wantCORS {
			t.Errorf("%s, origin %q: status %d, CORS %q", tt.path, tt.origin, rec.Code, rec.Header().Get("Access-Control-Allow-Origin"))
		}
	}
}

func TestBuildProcessCredentialFiltering(t *testing.T) {
	keys := []string{"GITHUB_TOKEN", "GH_TOKEN", "NPM_TOKEN", "OPENAI_API_KEY", "AWS_SECRET_ACCESS_KEY", "GOOGLE_APPLICATION_CREDENTIALS"}
	for _, key := range keys {
		t.Setenv(key, "test-value")
	}
	t.Setenv("MIRA_TEST_PUBLIC_SETTING", "visible")
	seen := map[string]bool{}
	for _, pair := range leanEnvironment() {
		key, _, _ := strings.Cut(pair, "=")
		seen[strings.ToUpper(key)] = true
	}
	for _, key := range keys {
		if seen[key] {
			t.Errorf("build child inherited %s", key)
		}
	}
	if !seen["MIRA_TEST_PUBLIC_SETTING"] {
		t.Fatal("unrelated settings should pass through")
	}
}
