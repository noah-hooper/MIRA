package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestProjectOpenImportAndSave(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "Simple")
	if e := os.MkdirAll(filepath.Join(root, "Demo"), 0700); e != nil {
		t.Fatal(e)
	}
	const original = "theorem sample (n : Nat) : n = n := rfl\n"
	for n, s := range map[string]string{"Demo.lean": "import Demo.Basic\n", "Demo/Basic.lean": original, "lakefile.toml": "name = \"simple\"\n"} {
		if e := os.WriteFile(filepath.Join(root, n), []byte(s), 0600); e != nil {
			t.Fatal(e)
		}
	}
	a := &app{draftDir: dir}
	if _, e := a.openFolder(root, nil); e != nil {
		t.Fatal(e)
	}
	if a.doc.name != "Demo.lean" || a.preview != nil {
		t.Fatal("opening the project should select its root source without starting Lean")
	}
	call := func(endpoint, body string) (any, error) {
		return a.handle(httptest.NewRequest("POST", "/api/folder/"+endpoint, strings.NewReader(body)))
	}
	body := func(k, v string) string {
		b, _ := json.Marshal(map[string]string{"doc": a.doc.id, k: v})
		return string(b)
	}
	res, e := call("import", body("name", "Demo.Basic"))
	if e != nil || res.(map[string]string)["path"] != "Demo/Basic.lean" {
		t.Fatal(res, e)
	}
	if _, e = call("open", body("path", "Demo/Basic.lean")); e != nil {
		t.Fatal(e)
	}
	if _, e = projectPath(root, "../other.lean"); e == nil {
		t.Fatal("unrelated file accepted")
	}
	changed := original + "-- saved locally\n"
	if _, e = a.saveWorkingFile(a.doc.id, changed); e != nil {
		t.Fatal(e)
	}
	if _, e = call("open", body("path", "Demo.lean")); e != nil {
		t.Fatal(e)
	}
	if _, e = call("open", body("path", "Demo/Basic.lean")); e != nil || a.doc.original != original || a.doc.text != changed {
		t.Fatal("lost the original or saved content", e)
	}
	if e = os.WriteFile(a.doc.path, []byte("-- external edit"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = a.saveWorkingFile(a.doc.id, changed); e == nil {
		t.Fatal("concurrent disk edit was overwritten")
	}
}
func TestEditorReusesLeanAndTracksDraftVersions(t *testing.T) {
	if _, err := leanTool("lean"); err != nil {
		t.Skip("requires Lean")
	}
	d := fixture(t, "Example.lean", "example : 0 = 0 := by\n  rfl\n", false)
	a := &app{doc: d}
	defer func() { a.preview.close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	first, _, e := a.syncDraft(ctx, d.id, d.text, true, 1)
	if e != nil || first == nil {
		t.Fatal(e)
	}
	res, e := a.diagnostics(ctx, first)
	if e != nil || res.Status != "accepted" {
		t.Fatal(res, e)
	}
	newer, _, e := a.syncDraft(ctx, d.id, strings.Replace(d.text, "rfl", "exact True.intro", 1), false, 2)
	if e != nil || newer == nil || newer.lean != first.lean || newer.version != 2 {
		t.Fatal("server restart or missing version", e)
	}
	res, e = a.diagnostics(ctx, newer)
	if e != nil || res.Status != "errors" || len(res.Diagnostics) == 0 {
		t.Fatal(res, e)
	}
	if _, _, e = a.syncDraft(ctx, d.id, d.text, false, 1); e == nil {
		t.Fatal("stale edit accepted")
	}
}
func TestLibraryConfigurationFormats(t *testing.T) {
	for file, src := range map[string]string{"lakefile.toml": "name = \"demo\"\n", "lakefile.lean": "import Lake\nopen Lake DSL\npackage demo\n"} {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, file), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		if err := addDependency(root, "number-tools", "https://example.org/number-tools.git", "v1"); err != nil {
			t.Fatal(err)
		}
		libs := projectLibraries(root)
		if len(libs) != 1 || libs[0].Name != "number-tools" || libs[0].locked {
			t.Fatal(libs)
		}
		if err := addDependency(root, "number-tools", "https://example.org/number-tools.git", "v1"); err == nil {
			t.Fatal("duplicate requirement")
		}
	}
}
