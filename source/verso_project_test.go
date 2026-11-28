package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBuiltVersoPanel(t *testing.T) {
	root := t.TempDir()
	realRoot := os.Getenv("MIRA_TEST_BUILT_VERSO_ROOT")
	module := "Analysis.Section_2_1"
	source := modulePath(root, module, ".lean")
	chapter := filepath.Join(".lake", "build", "literate-html", "Analysis", "Section_2_1", "index.html")
	if realRoot != "" {
		root = realRoot
		source = modulePath(root, module, ".lean")
	} else {
		for path, text := range map[string]string{source: "/-! Chapter -/\n", filepath.Join(root, "lakefile.lean"): "import Lake\n", filepath.Join(root, chapter): "<html><head><title>Peano</title></head></html>", filepath.Join(root, ".lake/build/literate-html/literate.css"): "body {}"} {
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(text), 0600); err != nil {
				t.Fatal(err)
			}
		}
		stamp := time.Now().Add(-time.Hour)
		if err := os.Chtimes(source, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	body, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(root, chapter))
	if err != nil {
		t.Fatal(err)
	}
	d := newDocument(source, string(body), "", false)
	d.workspace = root
	a := &app{doc: d, projectRoot: root, trustedRoot: root}
	req := httptest.NewRequest("POST", "/api/verso/start", strings.NewReader(string(mustVersoJSON(t, d.id, strings.TrimPrefix(strings.ReplaceAll(string(body), "\r\n", "\n"), "\uFEFF")))))
	_, err = a.versoRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	defer a.closeVerso()
	deadline := time.Now().Add(5 * time.Second)
	for a.verso.running() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond * 10)
	}
	status := a.verso.status().(map[string]any)
	if status["phase"] != "Built page" || status["success"] != true {
		t.Fatalf("opening existing book: %v", status)
	}
	address := status["outcome"].(string)
	resp, err := http.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || resp.StatusCode != 200 || !strings.Contains(string(data), "Peano") {
		t.Fatalf("chapter HTTP %d: %v", resp.StatusCode, err)
	}
	css, _ := url.Parse("../../literate.css")
	asset := resp.Request.URL.ResolveReference(css)
	resp, err = http.Get(asset.String())
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("CSS: %s", resp.Status)
	}
	after, err := os.ReadFile(filepath.Join(root, chapter))
	if err != nil || string(before) != string(after) {
		t.Fatal("preview changed built page")
	}
}

func TestVersoPageSelection(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "Chapter.lean")
	write := func(p, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(src, "")
	write(filepath.Join(root, "literate.toml"), "[modules.Chapter]\nurl = \"chapter-one\"\n")
	site := filepath.Join(root, ".lake/build/literate-html")
	write(filepath.Join(site, "index.html"), "book")
	write(filepath.Join(site, "chapter-one/index.html"), "chapter")
	h, page := builtVersoPage(root, src, "Chapter")
	if h == nil || page != "chapter-one/index.html" {
		t.Fatal(page)
	}
	h.Close()
	if h, _ := builtVersoPage(root, src, "Absent"); h != nil {
		h.Close()
		t.Fatal("unrelated landing page")
	}
	later := time.Now().Add(10 * time.Minute)
	if err := os.Chtimes(src, later, later); err != nil {
		t.Fatal(err)
	}
	if h, _ := builtVersoPage(root, src, "Chapter"); h != nil {
		h.Close()
		t.Fatal("stale page selected")
	}
}

func mustVersoJSON(t *testing.T, doc, source string) []byte {
	t.Helper()
	body, err := json.Marshal(map[string]string{"doc": doc, "source": source})
	if err != nil {
		t.Fatal(err)
	}
	return body
}
