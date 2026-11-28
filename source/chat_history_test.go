package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestLocalChatHistory(t *testing.T) {
	root := t.TempDir()
	call := func(a *app, q any) (any, error) {
		b, e := json.Marshal(q)
		if e != nil {
			t.Fatal(e)
		}
		return a.chatHistory(httptest.NewRequest("POST", "/api/chat/history", bytes.NewReader(b)))
	}
	first := &app{draftDir: filepath.Join(root, "drafts")}
	data := map[string]any{"action": "save", "provider": "local", "scope": "local", "id": "demo", "chat": archivedChat{chatHeader: chatHeader{ID: "demo", Project: "Theta forms", Key: "project:theta", Title: "Rewrite"}, Messages: []chatLine{{Role: "user", Text: "Why this rewrite?"}}, Draft: "Next question"}}
	saved, e := call(first, data)
	if e != nil {
		t.Fatal(e)
	}
	if saved.(chatHeader).Version != 1 {
		t.Fatal(saved)
	}
	second := &app{draftDir: first.draftDir}
	v, e := call(second, data)
	if e != nil || !v.(map[string]bool)["conflict"] {
		t.Fatal(v, e)
	}
	data["action"] = "list"
	v, e = call(second, data)
	if e != nil || len(v.([]chatHeader)) != 1 {
		t.Fatal(v, e)
	}
	data["action"] = "read"
	v, e = call(second, data)
	if e != nil || v.(archivedChat).Messages[0].Text != "Why this rewrite?" || v.(archivedChat).Draft != "Next question" {
		t.Fatal(v, e)
	}
	data["scope"] = "elsewhere"
	if _, e = call(second, data); e == nil {
		t.Fatal("history scope changed")
	}
	data["scope"] = "local"
	data["id"] = "../demo"
	if _, e = call(second, data); e == nil {
		t.Fatal("invalid chat ID")
	}
}
