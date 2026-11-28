package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewMathlibReleaseIsSeparateFromProjectPin(t *testing.T) {
	a := &app{draftDir: filepath.Join(t.TempDir(), "Drafts")}
	a.initRepos()
	const tag = "v4.37.0"
	sha := strings.Repeat("c", 40)
	saved := catalogHTTP
	defer func() { catalogHTTP = saved }()
	archives := 0
	catalogHTTP = &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		var b []byte
		switch {
		case strings.HasSuffix(r.URL.Path, "/releases/latest"):
			b = []byte(fmt.Sprintf(`{"tag_name":%q}`, tag))
		case strings.HasSuffix(r.URL.Path, "/commits/"+tag):
			b = []byte(fmt.Sprintf(`{"sha":%q}`, sha))
		case strings.Contains(r.URL.Path, "/compare/"):
			b = []byte(`{"status":"diverged","files":[]}`)
		case r.URL.Host == "codeload.github.com":
			archives++
			var zipData bytes.Buffer
			z := zip.NewWriter(&zipData)
			for n, s := range map[string]string{"Mathlib/Next.lean": "theorem miraverificationfuturelemma : True := by trivial", "lean-toolchain": "leanprover/lean4:" + tag} {
				w, _ := z.Create("mathlib-" + sha + "/" + n)
				io.WriteString(w, s)
			}
			z.Close()
			b = zipData.Bytes()
		default:
			t.Fatal(r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b)), Header: http.Header{}}, nil
	})}
	if err := a.checkRepository(context.Background(), mathlibRepo); err != nil {
		t.Fatal(err)
	}
	if archives != 0 || a.repoIndex.shelf.Offers[mathlibRepo].Release != tag {
		t.Fatal("Expected an offer only")
	}
	if err := a.applyRepository(context.Background(), mathlibRepo, workedProof.Commit); err == nil {
		t.Fatal("Accepted wrong revision")
	}
	if err := a.applyRepository(context.Background(), mathlibRepo, sha); err != nil {
		t.Fatal(err)
	}
	c, err := loadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	q := catalogQuery{Repository: mathlibRepo, Query: "miraverificationfuturelemma"}
	if rows, n := a.searchEditions(c, q, nil, 0, 2); archives != 1 || n != 1 || rows[0].Release != tag {
		t.Fatal("Missing selected release", archives, n)
	}
	pins := map[string]dependencyPin{mathlibRepo: {Rev: workedProof.Commit}}
	if _, n := a.searchEditions(c, q, pins, 0, 2); n != 0 {
		t.Fatal("Changed project-pinned search")
	}
}
func TestAutomaticRepositoryUpdatesRequireOptInAndAreThrottled(t *testing.T) {
	a := &app{draftDir: filepath.Join(t.TempDir(), "Drafts")}
	a.initRepos()
	const repo = "https://github.com/example/paper"
	sha := strings.Repeat("d", 40)
	var calls int
	saved := catalogHTTP
	defer func() { catalogHTTP = saved }()
	catalogHTTP = &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		var b []byte
		if r.URL.Host == "api.github.com" {
			b = []byte(fmt.Sprintf(`{"sha":%q}`, sha))
		} else {
			var buf bytes.Buffer
			z := zip.NewWriter(&buf)
			w, _ := z.Create("repo/Example.lean")
			io.WriteString(w, "theorem demo : True := by trivial")
			z.Close()
			b = buf.Bytes()
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b)), Header: http.Header{}}, nil
	})}
	op := func(action string, enabled bool) {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"action": action, "repository": repo, "enabled": enabled})
		if _, err := a.repoAction(httptest.NewRequest("POST", "/", bytes.NewReader(b))); err != nil {
			t.Fatal(err)
		}
	}
	op("follow", false)
	op("auto", false)
	if calls != 0 {
		t.Fatal("Unrequested download")
	}
	op("automatic", true)
	op("auto", false)
	op("auto", false)
	if calls != 2 || a.installedEdition(repo).Revision != sha {
		t.Fatal("Unexpected automatic update", calls)
	}
}
