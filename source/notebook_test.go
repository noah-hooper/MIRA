package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func outlineFixture() notebookEntry {
	return notebookEntry{ID: "step-one", Kind: "Outline step", Title: "First step", Text: "If x > 0, try f(x). Why?\nTest x_1 * x_2: [0, 1] and #eval.\n\nIf $x^2$ is positive, then\n\n$$\n\\int_0^1 x\\,dx\n$$\n\n~~~lean\nexample (P : Prop) (h : P) : P := h\n~~~", Lemmas: []lemmaLink{{Ref: "link-one", Name: "Demo.identity", Path: "Proof.lean", Line: 2}}}
}
func TestNotebookProjectWorkflow(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "Proof.lean")
	src := "namespace Demo\n\ntheorem identity : True := by trivial\nend Demo\n"
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	d, err := loadDocument(path, false)
	if err != nil {
		t.Fatal(err)
	}
	d.workspace = root
	a := &app{doc: d, projectRoot: root, draftDir: t.TempDir()}
	req := func(route string, q map[string]any) (any, error) {
		q["doc"] = a.doc.id
		data, _ := json.Marshal(q)
		return a.handle(httptest.NewRequest("POST", "/api/"+route, bytes.NewReader(data)))
	}
	step := outlineFixture()
	save := map[string]any{"action": "save", "entries": []notebookEntry{step}}
	out, err := req("notebook", save)
	if err != nil || out.(map[string]any)["revision"] == "" {
		t.Fatal(out, err)
	}
	if _, err = req("notebook", save); err == nil {
		t.Fatal("Accepted stale save")
	}
	jump := map[string]any{"action": "resolve", "source": src, "id": step.ID, "ref": "link-one"}
	place, err := req("notebook", jump)
	if err != nil || place.(contentEntry).Line != 3 {
		t.Fatal(place, err)
	}
	for i := 0; i < 2; i++ {
		file, err := req("notebook", map[string]any{"action": "verso"})
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(root, file.(map[string]string)["path"]))
		if err != nil || !strings.Contains(string(data), "#mira-lemma-step-one.link-one") {
			t.Fatal(string(data), err)
		}
	}
	if _, err = req("folder/file-tools", map[string]any{"action": "rename", "path": "Proof.lean", "name": "MiraProofOutline.lean"}); err == nil {
		t.Fatal("Overwrote an existing file")
	}
	if _, err = req("folder/file-tools", map[string]any{"action": "path", "path": "../Proof.lean"}); err == nil {
		t.Fatal("Accepted parent path")
	}
	draftData := []byte(`{"source":"theorem a : True := by trivial"}`)
	if err = os.WriteFile(a.draftFile(d), draftData, 0600); err != nil {
		t.Fatal(err)
	}
	_, err = req("folder/file-tools", map[string]any{"action": "rename", "path": "Proof.lean", "name": "ProofTwo.lean"})
	if err != nil {
		t.Fatal(err)
	}
	if a.doc.name != "ProofTwo.lean" || string(readSmall(a.draftFile(a.doc), 1024)) != string(draftData) {
		t.Fatal("Rename lost the draft")
	}
	place, err = req("notebook", jump)
	if err != nil || place.(contentEntry).Path != "ProofTwo.lean" {
		t.Fatal("Rename lost the notebook link", place, err)
	}
}
func TestNotebookNativeVerso(t *testing.T) {
	root := os.Getenv("MIRA_TEST_VERSO_PROJECT")
	if root == "" {
		t.Skip("requires a prepared Verso project")
	}
	source, err := versoOutline(projectNotebook{Version: 1, Entries: []notebookEntry{outlineFixture()}})
	if err != nil {
		t.Fatal(err)
	}
	session := newManualSession(root)
	defer session.cancel()
	out := t.TempDir()
	if err = session.render(context.Background(), source, out); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(out, "html-single", "index.html"))
	if err != nil || !strings.Contains(string(b), "#mira-lemma-step-one.link-one") || !strings.Contains(string(b), "First step") || !strings.Contains(string(b), "example (P : Prop)") || !strings.Contains(string(b), `\int_0^1`) {
		t.Fatal("Missing step or lemma link", err)
	}
}
