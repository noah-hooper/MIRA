package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestBlueprintProjectChaptersAndSave(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "blueprint-verso")
	global := filepath.Join(root, "Project.lean")
	write := func(path, text string) {
		t.Helper()
		if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(path, []byte(text), 0600); e != nil {
			t.Fatal(e)
		}
	}
	write(global, "theorem exampleTrue : True := by trivial\n")
	write(filepath.Join(root, "lakefile.toml"), "name = \"proof\"\n")
	write(filepath.Join(base, "lakefile.toml"), "name = \"blueprint\"\n")
	chapter := "blueprint-verso/FLTBlueprint/Chapters/Statement.lean"
	main := "blueprint-verso/FLTBlueprint/Blueprint.lean"
	write(filepath.Join(root, chapter), blueprintTemplate)
	write(filepath.Join(root, main), blueprintTemplate)
	write(filepath.Join(base, ".lake", "packages", "other", "Blueprint.lean"), blueprintTemplate)
	d, e := loadDocument(global, false)
	if e != nil {
		t.Fatal(e)
	}
	d.workspace = root
	a := &app{doc: d, projectRoot: root, draftDir: t.TempDir()}
	request := func(q map[string]any) (map[string]any, error) {
		q["doc"] = d.id
		b, _ := json.Marshal(q)
		v, e := a.blueprintRequest(httptest.NewRequest("POST", "/api/blueprint", bytes.NewReader(b)))
		if e != nil {
			return nil, e
		}
		res, _ := v.(map[string]any)
		return res, nil
	}
	files, e := blueprintFiles(context.Background(), root)
	if e != nil || len(files) != 2 || files[0] != main {
		t.Fatal(files, e)
	}
	if blueprintLakeRoot(root, filepath.Join(root, chapter)) != base {
		t.Fatal("lost nested Lake project")
	}
	first, e := request(map[string]any{"action": "read", "path": chapter})
	if e != nil {
		t.Fatal(e)
	}
	change := map[string]any{"action": "save", "path": chapter, "revision": first["revision"], "source": blueprintTemplate + "\nA new paragraph.\n"}
	if _, e = request(change); e != nil {
		t.Fatal(e)
	}
	if _, e = request(change); e == nil {
		t.Fatal("accepted stale revision")
	}
	if _, e = request(map[string]any{"action": "read", "path": "../outside.lean"}); e == nil {
		t.Fatal("read outside project")
	}
	if _, e = request(map[string]any{"action": "save", "path": "Project.lean", "source": blueprintTemplate}); e == nil {
		t.Fatal("overwrote formal source")
	}
	if _, e = request(map[string]any{"action": "create"}); e != nil {
		t.Fatal(e)
	}
	if _, e = request(map[string]any{"action": "create"}); e == nil {
		t.Fatal("overwrote template")
	}
}
