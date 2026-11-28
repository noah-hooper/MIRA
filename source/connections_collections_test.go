package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCollectionAdditionsUseIdentity(t *testing.T) {
	paper := func(id, title string) directoryRecord {
		return directoryRecord{Family: "Papers", ID: "paper:" + id, Title: title}
	}
	a := paper("2611.12345", "First")
	b := paper("2411.20000", "Older paper newly listed")
	s := compareCollection(collectionState{Following: true}, []directoryRecord{a})
	if len(s.Pending) != 0 {
		t.Fatal("initial snapshot produced updates")
	}
	s = compareCollection(s, []directoryRecord{paper("2611.12345v2", "Revised title"), b})
	s = compareCollection(s, []directoryRecord{a, paper("2411.20000v3", "Correct title")})
	v := collectionViews(map[string]collectionState{"Papers": s})["Papers"]
	if len(v.Added) != 1 || v.Added[0].Title != "Correct title" {
		t.Fatal(v)
	}
}
func TestProjectConnectionsFromLean(t *testing.T) {
	root := t.TempDir()
	d := &document{id: "one", path: filepath.Join(root, "Demo.lean"), workspace: root}
	code := "namespace Demo\ndef Token := True\naxiom fact : Token\ntheorem first : Token := fact\ntheorem next : Token := first\ntheorem todo : Token := by sorry\nend Demo\n"
	if e := os.WriteFile(d.path, []byte(code), 0600); e != nil {
		t.Fatal(e)
	}
	a := &app{doc: d, draftDir: filepath.Join(t.TempDir(), "Drafts"), trustedID: d.id}
	q := mapQuery{Doc: d.id, Source: code, Line: 5, Action: "analyze"}
	g, e := a.localMap(context.Background(), d, q)
	if e != nil {
		t.Fatal(e)
	}
	if g.Focus != "Demo::Demo.next" || g.Nodes["Demo::Demo.todo"].State != "unfinished" || g.Nodes["Demo::Demo.fact"].Kind != "axiom" {
		t.Fatal(g.Focus, g.Note)
	}
	for _, edge := range []mapEdge{{g.Focus, "Demo::Demo.first", "Used in proof"}, {g.Focus, "Demo::Demo.Token", "Used in statement"}} {
		if !g.seen[edge] {
			t.Fatal(edge, g.Edges)
		}
	}
	q.Action = ""
	g, e = a.localMap(context.Background(), d, q)
	if e != nil || !strings.Contains(g.Note, "1 analyzed") {
		t.Fatal(g.Note, e)
	}
	q.Source = strings.Replace(q.Source, "theorem next", "theorem revised", 1)
	g, e = a.localMap(context.Background(), d, q)
	if e != nil || strings.Contains(g.Note, "1 analyzed") {
		t.Fatal("stale analysis", e)
	}
	a.trustedID = ""
	q.Action = "analyze"
	if _, e = a.localMap(context.Background(), d, q); e == nil {
		t.Fatal("unexpected analysis without trust")
	}
}
func TestCollectionSavedPreferences(t *testing.T) {
	a := &app{draftDir: filepath.Join(t.TempDir(), "Drafts")}
	a.initRepos()
	state := compareCollection(collectionState{Following: true}, []directoryRecord{{Family: "Community", ID: "community:a/b", Title: "A"}})
	a.repoIndex.collections["Community"] = state
	run := func(act string) collectionView {
		raw, _ := json.Marshal(map[string]any{"action": act, "collection": "Community", "enabled": true})
		v, e := a.repoAction(httptest.NewRequest("POST", "/api/catalog/repositories", strings.NewReader(string(raw))))
		if e != nil {
			t.Fatal(e)
		}
		return v.(map[string]any)["collections"].(map[string]collectionView)["Community"]
	}
	if !run("automatic").Automatic {
		t.Fatal("preference lost")
	}
	b := &app{draftDir: a.draftDir}
	b.initRepos()
	if !b.repoIndex.collections["Community"].Automatic {
		t.Fatal("preference not saved")
	}
	if run("unfollow").Following || len(a.collectionRows("Community")) != 1 {
		t.Fatal("unfollow removed browse data")
	}
}

func TestAuthoredConjectureLabel(t *testing.T) {
	if mapKind("theorem", []string{"@[category research open, AMS 5]", "theorem p : True := by sorry"}, 2) != "conjecture" {
		t.Fatal("lost explicit category")
	}
	if mapKind("theorem", []string{"theorem p : True := by sorry -- @[category research open]"}, 1) != "theorem" {
		t.Fatal("inferred a conjecture from a comment")
	}
}
