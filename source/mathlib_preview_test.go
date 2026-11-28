package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type docTestTransport func(*http.Request) (*http.Response, error)

func (f docTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestMathlibPreviewPageAndSidebar(t *testing.T) {
	const host = "127.0.0.1:12345"
	const prefix = "/test/mathlib4_docs/"
	count := 0
	transport := docTestTransport(func(r *http.Request) (*http.Response, error) {
		count++
		if !strings.HasPrefix(r.URL.String(), mathlibDocs) {
			t.Fatalf("unexpected upstream %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html"}}, Body: io.NopCloser(strings.NewReader("<html><head></head><body>docs</body></html>"))}, nil
	})
	handler := mathlibPages(host, "127.0.0.1:9999", prefix, transport)
	get := func(p string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "http://"+host+p, nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	for _, rel := range []string{"", "navbar.html", "Aesop/Builder/Apply.html"} {
		w := get(prefix + rel)
		if w.Code != 200 || !strings.Contains(w.Body.String(), prefix+"mira-navigation.js") {
			t.Fatal(rel, w.Body.String())
		}
	}
	if w := get(prefix + "/declarations/declaration-data.bmp"); w.Code != 307 || w.Header().Get("Location") != mathlibDocs+"declarations/declaration-data.bmp" {
		t.Fatal(w.Code, w.Header())
	}
	for _, p := range []string{"/api/open", prefix + "../oops.html", prefix + "a/../file.html"} {
		if w := get(p); w.Code != 404 {
			t.Fatal(p, w.Code)
		}
	}
	if count != 3 {
		t.Fatal(count)
	}
}
