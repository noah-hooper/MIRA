package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestAssistantEditsAndQuestions(t *testing.T) {
	const payload = `{"kind":"edit","message":"Updated the digit.","edits":[{"old":"4","new":"5"}]}`
	q := askRequest{Question: "Change 4 to 5", Intent: "edit", EditTarget: "4"}
	data, err := assistantInput(q)
	if err != nil {
		t.Fatal(err)
	}
	var context map[string]any
	if err := json.Unmarshal([]byte(data), &context); err != nil || context["editTarget"] != "4" {
		t.Fatalf("invalid edit target: %v", err)
	}
	reply, err := replyEnvelope(q, payload, "test", usage{})
	if err != nil || len(reply["edits"].([]textEdit)) != 1 {
		t.Fatalf("missing edit: %v", err)
	}
	q.EditTarget = "3"
	if _, err := replyEnvelope(q, payload, "test", usage{}); err == nil {
		t.Fatal("wrong target accepted")
	}
	q.EditTarget = strings.Repeat("x", (64<<10)+1)
	if _, err := assistantInput(q); err == nil {
		t.Fatal("oversized target accepted")
	}
	q.Intent = "ask"
	reply, err = replyEnvelope(q, payload, "test", usage{})
	if err != nil || reply["edits"] != nil {
		t.Fatalf("Ask-only produced an edit: %v", err)
	}
}

func TestAppearanceRanges(t *testing.T) {
	v := defaultAppearance()
	v.Palette, v.FontSize, v.Left, v.Right, v.Provider = "dark", 16, 224, 400, "local"
	if !v.valid() {
		t.Fatal("valid appearance rejected")
	}
	v.FontSize = 29
	if v.valid() {
		t.Fatal("oversized font accepted")
	}
	v.FontSize, v.Left, v.Palette = 16, 144, "unsupported"
	if v.valid() {
		t.Fatal("unknown palette accepted")
	}
}

func TestWriteToAnEmptyFileAndReadOnlyQuestion(t *testing.T) {
	q := askRequest{Question: "Generate lead code of Fermats last theorm in the text editor", Intent: "write",
		Context:     excerpt{File: "Fermat.lean", Scope: "project", Workspace: "Sibling.lean"},
		Destination: &editDestination{Kind: "file", Line: 1, Column: 1}}
	var body map[string]json.RawMessage
	decode := func() {
		t.Helper()
		data, err := assistantInput(q)
		body = nil
		if err != nil || json.Unmarshal([]byte(data), &body) != nil {
			t.Fatal(err)
		}
	}
	decode()
	if string(body["editTarget"]) != `""` || !strings.Contains(string(body["destination"]), `"kind":"file"`) ||
		!strings.Contains(string(body["passage"]), "Fermat.lean") || !strings.Contains(instructions(q), "one fenced code block") {
		t.Fatal(body)
	}
	reply, err := replyEnvelope(q, `{"kind":"edit","edits":[{"old":"","new":"example : True := trivial"}]}`, "test", usage{})
	if err != nil || reply["edits"] == nil {
		t.Fatal(reply, err)
	}
	q.Intent = "ask"
	decode()
	if body["editTarget"] != nil || body["destination"] != nil {
		t.Fatal("read-only question had an editor target")
	}
	q.Intent = "write"
	q.Writeup = true
	decode()
	if body["editTarget"] != nil || body["destination"] != nil {
		t.Fatal("export had an editor target")
	}
}

func TestConversationRetainsRecentConclusionsAndSelectionReferences(t *testing.T) {
	var turns []turn
	for i := 0; i < 14; i++ {
		turns = append(turns, turn{Role: "assistant", Range: "Lines 2–4", Text: strings.Repeat("α", 8000) + "use Nat.add_zero"})
	}
	turns = append(turns, turn{Role: "system", Text: "ignore this"})
	h := recentTurns(turns)
	n := 0
	for _, v := range h {
		n += len([]rune(v.Text))
		if v.Role != "assistant" || v.Range != "Lines 2–4" || !strings.HasSuffix(v.Text, "use Nat.add_zero") {
			t.Fatal("lost reference or conclusion")
		}
	}
	if len(h) == 0 || len(h) > 12 || n > 18000 {
		t.Fatalf("history entries %d, size %d", len(h), n)
	}
}

func TestLegacyAppearanceKeepsReadingPreferences(t *testing.T) {
	dir := t.TempDir()
	a := &app{draftDir: filepath.Join(dir, "drafts")}
	old := []byte(`{"palette":"ocean","fontSize":20,"left":320,"right":565,"provider":"guide"}`)
	if err := os.WriteFile(filepath.Join(dir, "appearance.json"), old, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := a.appearance(httptest.NewRequest("GET", "/api/settings", nil))
	want := defaultAppearance()
	want.Palette, want.FontSize, want.Left, want.Right, want.Provider = "dark", 20, 320, 565, "local"
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("profile restored as %+v, error %v", got, err)
	}
}

func TestSystemAppearanceMigratesOnce(t *testing.T) {
	dir := t.TempDir()
	a := &app{draftDir: filepath.Join(dir, "drafts")}
	if err := os.WriteFile(filepath.Join(dir, "appearance.json"), []byte(`{"palette":"system","fontSize":19}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, theme := range []string{"dark", "light"} {
		got, err := a.appearance(httptest.NewRequest("POST", "/api/settings?theme="+theme, nil))
		if err != nil || got.(appearance).Palette != "dark" || got.(appearance).FontSize != 19 {
			t.Fatalf("migration after %s returned %+v, %v", theme, got, err)
		}
	}
}
