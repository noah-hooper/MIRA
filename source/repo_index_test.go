package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestRepositoryDiscoveryAcrossRevisions(t *testing.T) {
	const repository = "https://github.com/example/proofs"
	first, second := strings.Repeat("a", 40), strings.Repeat("b", 40)
	sha := first
	source := map[string]string{first: "namespace Demo\ntheorem original : True := by trivial\nend Demo\n", second: "namespace Demo\ntheorem added : True := by trivial\nend Demo\n"}
	var commits, archives, compares int
	saved := catalogHTTP
	defer func() { catalogHTTP = saved }()
	catalogHTTP = &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		var body []byte
		switch r.URL.Host {
		case "api.github.com":
			if strings.Contains(r.URL.Path, "/compare/") {
				compares++
				body = []byte(fmt.Sprintf("{\"status\":\"ahead\",\"merge_base_commit\":{\"sha\":%q},\"files\":[{\"status\":\"modified\",\"filename\":\"Demo.lean\"}]}", first))
				break
			}
			commits++
			if sha == "" {
				return nil, errors.New("offline")
			}
			body = []byte(fmt.Sprintf("{\"sha\":%q}", sha))
		case "codeload.github.com":
			archives++
			var buf bytes.Buffer
			z := zip.NewWriter(&buf)
			w, _ := z.Create("proofs-" + sha + "/Demo.lean")
			io.WriteString(w, source[sha])
			z.Close()
			body = buf.Bytes()
		case "raw.githubusercontent.com":
			parts := strings.Split(r.URL.Path, "/")
			body = []byte(source[parts[3]])
		default:
			t.Fatalf("unexpected address %v", r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(body)), Header: http.Header{}}, nil
	})}
	a := &app{draftDir: filepath.Join(t.TempDir(), "Drafts")}
	action := func(op string) map[string]any {
		b, _ := json.Marshal(map[string]string{"action": op, "repository": repository, "revision": sha})
		v, e := a.repoAction(httptest.NewRequest("POST", "/api/catalog/repositories", bytes.NewReader(b)))
		if e != nil {
			t.Fatal(e)
		}
		return v.(map[string]any)
	}
	action("follow")
	if commits != 0 || archives != 0 {
		t.Fatal("Following downloaded a repository")
	}
	action("check")
	if commits != 1 || archives != 0 {
		t.Fatal("Checking installed the update")
	}
	action("apply")
	if commits != 1 || archives != 1 {
		t.Fatal("first index", commits, archives)
	}
	search := func(query string) repoHit {
		t.Helper()
		rows, n := a.searchEditions(&proofCatalog{}, catalogQuery{Repository: repository, Query: query}, nil, 0, 25)
		if n != 1 || len(rows) != 1 {
			t.Fatal(query, n, rows)
		}
		return rows[0]
	}
	hit := search("original")
	check := func(hit repoHit) {
		t.Helper()
		v, e := a.readRepoProof(context.Background(), nil, catalogQuery{Repository: repository, Revision: hit.Revision, File: hit.File, Name: hit.Name, Line: hit.Line})
		if e != nil {
			t.Fatal(e)
		}
		res := v.(map[string]any)
		if res["available"] != false || !strings.Contains(res["url"].(string), hit.Revision) || !strings.Contains(res["code"].(string), "True := by trivial") {
			t.Fatal(res)
		}
	}
	check(hit)
	action("check")
	if archives != 1 {
		t.Fatal("downloaded unchanged revision")
	}
	sha = second
	action("check")
	if _, n := a.searchEditions(&proofCatalog{}, catalogQuery{Repository: repository, Query: "added"}, nil, 0, 25); n != 0 {
		t.Fatal("Unapproved revision appeared in catalog")
	}
	a = &app{draftDir: a.draftDir}
	action("apply")
	if compares != 1 || archives != 1 {
		t.Fatal("Expected one incremental comparison", compares, archives)
	}
	newHit := search("added")
	if hit.ID == newHit.ID || newHit.Revision != second {
		t.Fatal("stale theorem")
	}
	check(hit)
	sha = ""
	if len(action("check")["issues"].(map[string]string)) == 0 {
		t.Fatal("missing offline status")
	}
	a = &app{draftDir: a.draftDir}
	check(hit)
	check(search("added"))
}
func TestSharedCatalogRetainsLocalShards(t *testing.T) {
	a := &app{draftDir: filepath.Join(t.TempDir(), "Drafts")}
	a.initRepos()
	ed := repoEdition{Repository: "https://github.com/test/source", Revision: strings.Repeat("a", 40), Count: 1}
	data, err := packShard(&repoShard{repoEdition: ed, Rows: []indexedDeclRow{{Name: "Example", File: "Demo.lean", Module: "Demo", Line: 1, End: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	saved := catalogHTTP
	defer func() { catalogHTTP = saved }()
	const feed = "https://example.org/data/manifest.json"
	catalogHTTP = &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		var b []byte
		if r.URL.String() == feed {
			b, _ = json.Marshal(repoManifest{1, []repoEdition{ed}})
		} else if r.URL.Path == "/data/"+shardName(ed) {
			b = data
			calls++
		} else {
			t.Fatal(r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b)), Header: http.Header{}}, nil
	})}
	if e := a.syncFeed(context.Background(), feed); e != nil {
		t.Fatal(e)
	}
	a = &app{draftDir: a.draftDir}
	a.initRepos()
	if e := a.syncFeed(context.Background(), feed); e != nil || calls != 1 {
		t.Fatal(e, calls)
	}
	if s, e := a.shardAt(ed.Repository, ed.Revision); e != nil || len(s.Rows) != 1 {
		t.Fatal(e)
	}
}
func TestBundledRepositoryEditions(t *testing.T) {
	a := &app{draftDir: filepath.Join(t.TempDir(), "Drafts")}
	a.initRepos()
	if len(a.repoIndex.shards) != 0 {
		t.Fatal("decoded indexes before search")
	}
	for _, ed := range a.repoIndex.shelf.Editions {
		s, err := a.shardAt(ed.Repository, ed.Revision)
		if err != nil || len(s.Rows) != ed.Count || ed.Count == 0 {
			t.Fatal(ed.Repository, err)
		}
	}
	c, err := loadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	var older repoEdition
	for _, e := range a.repoIndex.shelf.Editions {
		if e.Release == "v4.35.0" {
			older = e
		}
	}
	pin := map[string]dependencyPin{mathlibRepo: {Rev: older.Revision}}
	q := catalogQuery{Repository: mathlibRepo}
	previous, n := a.searchEditions(c, q, pin, 0, 2)
	if len(previous) != 2 || previous[0].Revision != older.Revision || n != older.Count {
		t.Fatal("project revision", n)
	}
	latest, n := a.searchEditions(c, q, nil, 0, 2)
	if len(latest) != 2 || latest[0].Repository != "" || n != len(c.theorems) {
		t.Fatal("current edition", n)
	}
}

func TestFollowIsManualAndUnfollowKeepsIndexes(t *testing.T) {
	a := &app{draftDir: filepath.Join(t.TempDir(), "Drafts")}
	a.initRepos()
	if len(a.repoIndex.shelf.Follow) != 0 {
		t.Fatal("Bundled sources should be available to browse without a subscription")
	}
	saved := catalogHTTP
	defer func() { catalogHTTP = saved }()
	catalogHTTP = &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		t.Fatal("Unrequested network access", r.URL)
		return nil, errors.New("offline")
	})}
	action := func(op, repo string, enabled bool) {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"action": op, "repository": repo, "enabled": enabled})
		if _, e := a.repoAction(httptest.NewRequest("POST", "/", bytes.NewReader(b))); e != nil {
			t.Fatal(e)
		}
	}
	const repo = "https://github.com/example/new-paper"
	action("follow", repo, false)
	action("auto", "", false)
	if !a.repoIndex.shelf.Follow[repo] || a.repoIndex.shelf.Automatic[repo] {
		t.Fatal("Follow should be manual")
	}
	action("automatic", repo, true)
	action("unfollow", repo, false)
	action("auto", "", false)
	if a.repoIndex.shelf.Follow[repo] || a.repoIndex.shelf.Automatic[repo] || !a.repoIndex.shelf.Ignored[repo] {
		t.Fatal("Unfollow failed")
	}
	action("unfollow", mathlibRepo, false)
	a = &app{draftDir: a.draftDir}
	a.initRepos()
	if a.repoIndex.shelf.Follow[mathlibRepo] || len(a.repoIndex.shelf.Editions) == 0 {
		t.Fatal("Unfollow was not preserved")
	}
}
