package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestBundledReleaseAndImports(t *testing.T) {
	root := t.TempDir()
	p, e := makeProject(root, "Prime numbers")
	if e != nil {
		t.Fatal(e)
	}
	dir := filepath.Dir(p)
	if !matchingMathlib(dir) || !hasMathlib(dir) {
		t.Fatal("the new project does not pin the bundled mathlib graph")
	}
	var m packageLock
	if json.Unmarshal(bundledManifest, &m) != nil || len(m.Packages) != 9 {
		t.Fatal("incomplete bundle")
	}
	input := "/- import Mathlib.Fake /- inner -/ -/\nmodule\npublic import Mathlib.Data.Nat.Prime.Infinite -- import Mathlib.Fake\nimport Mathlib Mathlib\nexample : True := trivial"
	if got := importedMathlib(input); !reflect.DeepEqual(got, []string{"Mathlib.Data.Nat.Prime.Infinite", "Mathlib"}) {
		t.Fatal(got)
	}
	if err := os.WriteFile(filepath.Join(dir, "lean-toolchain"), []byte("leanprover/lean4:v4.15.0"), 0600); err != nil {
		t.Fatal(err)
	}
	if matchingMathlib(dir) {
		t.Fatal("offered the bundled version to an incompatible toolchain")
	}
}

func TestChatScopeAndPrivateFiles(t *testing.T) {
	root := t.TempDir()
	mustWrite := func(name, value string) {
		path := filepath.Join(root, name)
		if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(path, []byte(value), 0600); e != nil {
			t.Fatal(e)
		}
	}
	mustWrite("First.lean", "theorem oldName : True := trivial")
	mustWrite("Group/Second.lean", "theorem siblingOnly : True := trivial")
	mustWrite(".lake/packages/Lib.lean", "hidden")
	mustWrite("credentials.txt", "hidden")
	d, e := loadDocument(filepath.Join(root, "First.lean"), false)
	if e != nil {
		t.Fatal(e)
	}
	a := &app{draftDir: t.TempDir()}
	d.workspace = root
	ctx, e := a.collectWorkspace(context.Background(), d, "theorem unsaved : True := trivial", "Where is siblingOnly?")
	if e != nil || len(ctx.Files) != 2 || ctx.Partial || !strings.Contains(ctx.Files[0].Text, "unsaved") {
		t.Fatal(ctx, e)
	}
	d.workspace = ""
	ctx, e = a.collectWorkspace(context.Background(), d, "live", "What is in my file?")
	if e != nil || len(ctx.Manifest) != 1 || ctx.Files[0].Text != "live" {
		t.Fatal(ctx, e)
	}
	q := askRequest{Question: "Explain", Context: excerpt{Scope: "selection", Selection: "x", Workspace: "other file"}}
	msg, _ := assistantInput(q)
	if !strings.Contains(msg, "other file") || !strings.Contains(msg, `"selection":"x"`) {
		t.Fatal("a highlight must retain both the selected text and project context")
	}
}
