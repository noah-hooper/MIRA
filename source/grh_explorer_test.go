package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExplorerReadingAndEditingShareAnchors(t *testing.T) {
	profile := t.TempDir()
	path := filepath.Join(profile, "Other.lean")
	if err := os.WriteFile(path, []byte("example : True := by trivial"), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := loadDocument(path, false)
	if err != nil {
		t.Fatal(err)
	}
	a := &app{doc: doc, draftDir: filepath.Join(profile, "Drafts")}
	request := func(route string, data map[string]any) map[string]any {
		t.Helper()
		data["doc"] = doc.id
		body, _ := json.Marshal(data)
		out, err := a.handle(httptest.NewRequest("POST", "/api/"+route, bytes.NewReader(body)))
		if err != nil {
			t.Fatal(err)
		}
		return out.(map[string]any)
	}
	const file = "src/New/Rows/GluedFormTheta.lean"
	const quote = "erw [V.theta_pointForm]"
	data := request("grh/file", map[string]any{"edition": "grh-compact", "file": file})
	if line := strings.TrimSpace(strings.Split(data["source"].(string), "\n")[348]); line != quote {
		t.Fatalf("line 349: %q", line)
	}
	var symbols struct{ Links []int }
	if err := json.Unmarshal(data["symbols"].(json.RawMessage), &symbols); err != nil {
		t.Fatal(err)
	}
	found := false
	for i := 0; i < len(symbols.Links); i += 4 {
		if symbols.Links[i] == 349 && symbols.Links[i+3] == 10170 {
			found = true
		}
	}
	if !found {
		t.Fatal("missing symbol occurrence at rewrite")
	}
	note := notebookEntry{ID: "rewrite", Kind: "Note", Title: "Theta rewrite", Text: "Uses the point form.", Lemmas: []lemmaLink{{Ref: "use", Name: "DividedSplitting.theta_productForm", Path: file, Line: 349, Uses: "DividedSplitting.theta_pointForm", Quote: quote, Capture: true}}}
	request("notebook", map[string]any{"action": "save", "edition": "grh-compact", "entries": []notebookEntry{note}})
	if _, err = os.Stat(a.explorerWork(compactEdition)); !os.IsNotExist(err) {
		t.Fatalf("Reading created a working copy: %v", err)
	}
	place := request("notebook", map[string]any{"action": "resolve", "edition": "grh-compact", "id": "rewrite", "ref": "use"})
	if place["edition"] != "grh-compact" || place["line"] != 349 {
		t.Fatal(place)
	}
	root, err := a.prepareExplorerWork(t.Context(), compactEdition)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"lakefile.toml", "lean-toolchain", file} {
		if _, err = os.Stat(filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	doc.workspace = root
	doc.path = filepath.Join(root, filepath.FromSlash(file))
	edited := "-- local change\n" + data["source"].(string)
	if err = os.WriteFile(doc.path, []byte(edited), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = a.prepareExplorerWork(t.Context(), compactEdition); err != nil {
		t.Fatal(err)
	}
	if actual, err := os.ReadFile(doc.path); err != nil || string(actual) != edited {
		t.Fatal("working edit lost")
	}
	place = request("notebook", map[string]any{"action": "resolve", "id": "rewrite", "ref": "use", "source": edited})
	if place["line"] != 350 {
		t.Fatal(place)
	}
	other := request("notebook", map[string]any{"action": "read", "edition": "grh"})
	if len(other["entries"].([]notebookEntry)) != 0 {
		t.Fatal("Different edition shared a note")
	}
}
