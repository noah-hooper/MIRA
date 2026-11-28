package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func fixtureFile(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}
func fixtureGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}
func TestLockedCheckoutRecoveryIsOptIn(t *testing.T) {
	if _, e := exec.LookPath("git"); e != nil {
		t.Skip("requires Git")
	}
	remote := testWorkDir(t)
	fixtureGit(t, remote, "init", "-q")
	fixtureFile(t, filepath.Join(remote, "Mathlib.lean"), "-- fixture\n")
	fixtureGit(t, remote, "add", "Mathlib.lean")
	fixtureGit(t, remote, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "fixture")
	rev := fixtureGit(t, remote, "rev-parse", "HEAD")
	url := "https://test.invalid/mathlib4"
	configureFixtureRemote(t, remote, url)
	root := testWorkDir(t)
	pin := dependencyPin{Name: "mathlib", Type: "git", Rev: rev, URL: url}
	m, _ := json.Marshal(dependencyManifest{Packages: []dependencyPin{pin}})
	fixtureFile(t, filepath.Join(root, "lakefile.toml"), "name = \"Research\"\n")
	fixtureFile(t, filepath.Join(root, "lake-manifest.json"), string(m))
	path := filepath.Join(root, "Paper.lean")
	fixtureFile(t, path, "import Mathlib\n")
	d, _ := loadDocument(path, false)
	a := &app{doc: d, projectRoot: root}
	_, r, e := a.syncDraft(context.Background(), d.id, d.text, true, 1)
	if e != nil || r.Action != "prepare" || a.preview != nil || isDirectory(filepath.Join(root, ".lake")) {
		t.Fatalf("cold check: %#v %v", r, e)
	}
	checkout := filepath.Join(root, ".lake", "packages", "mathlib")
	fixtureFile(t, filepath.Join(checkout, "keep.txt"), "save my local work")
	fixtureGit(t, checkout, "init", "-q")
	p := inspectImports(root, d.text, false)
	if p.notice().Action != "repair" {
		t.Fatal(p)
	}
	job := &projectBuild{root: root}
	if e = retrievePinned(context.Background(), root, p.packages[0], job, false); e == nil {
		t.Fatal("repair without opt-in")
	}
	if e = retrievePinned(context.Background(), root, p.packages[0], job, true); e != nil {
		t.Fatal(e, job.log)
	}
	if checkoutHEAD(checkout) != rev {
		t.Fatal("wrong pin")
	}
	preserved, _ := filepath.Glob(filepath.Join(root, ".lake", "mira-repair-*", "mathlib", "keep.txt"))
	if len(preserved) != 1 || string(readSmall(preserved[0], 512)) != "save my local work" {
		t.Fatal("missing backup", preserved)
	}
	if string(readSmall(filepath.Join(root, "lake-manifest.json"), 4<<20)) != string(m) {
		t.Fatal("lock changed")
	}
	if p = inspectImports(root, d.text, true); len(p.cache) != 1 || p.cache[0] != "Mathlib" || len(p.repair) > 0 {
		t.Fatal(p)
	}
	// A failed replacement preserves the original in place.
	pkg := p.packages[0]
	pkg.state = "repair"
	pkg.Rev = strings.Repeat("f", 40)
	if e = retrievePinned(context.Background(), root, pkg, job, true); e == nil || checkoutHEAD(checkout) != rev {
		t.Fatal("failed repair changed checkout", e)
	}
}
func TestTargetedCacheAndSeparateSourceBuild(t *testing.T) {
	if _, e := leanTool("lake"); e != nil {
		t.Skip("requires Lake")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	root := testWorkDir(t)
	dep := filepath.Join(root, "lib")
	const cfg = "name = \"Research\"\n[[require]]\nname = \"mathlib\"\npath = \"lib\"\n[[lean_lib]]\nname = \"Local\"\n"
	fixtureFile(t, filepath.Join(root, "lakefile.toml"), cfg)
	fixtureFile(t, filepath.Join(dep, "lakefile.toml"), "name = \"mathlib\"\n[[lean_lib]]\nname = \"Mathlib\"\n[[lean_exe]]\nname = \"cache\"\nroot = \"Cache\"\n")
	fixtureFile(t, filepath.Join(dep, "Mathlib", "Only.lean"), "def cachedValue : Nat := 8\n")
	fixtureFile(t, filepath.Join(dep, "Cache.lean"), "def main (args : List String) : IO Unit := IO.FS.writeFile \"cache-roots.txt\" (String.intercalate \" \" args)\n")
	fixtureFile(t, filepath.Join(root, "Local.lean"), "import Mathlib.Only\ndef value := cachedValue\n")
	fixtureFile(t, filepath.Join(root, "Unrelated.lean"), "unknown command\n")
	b := &projectBuild{root: root}
	if e := b.run(ctx, "Locking fixture", "update"); e != nil {
		t.Fatal(e, b.log)
	}
	a := &app{}
	const source = "import Local\nexample : value = 8 := rfl\n"
	p := inspectImports(root, source, true)
	if !slices.Equal(p.cache, []string{"Mathlib.Only"}) || !slices.Equal(p.build, []string{"Local"}) {
		t.Fatal(p)
	}
	mode, e := runFileImports(ctx, a, b, source, "prepare")
	if mode != "cacheFailed" || e == nil || objectExists(root, "Local") || string(readSmall(filepath.Join(root, "cache-roots.txt"), 1000)) != "get Mathlib.Only" {
		t.Fatal(mode, e, b.log)
	}
	path := filepath.Join(root, "Paper.lean")
	fixtureFile(t, path, source)
	b.file = path
	if _, e = runFileImports(ctx, a, b, source, "build"); e != nil {
		t.Fatal(e, b.log)
	}
	if !objectExists(root, "Local") || !objectExists(dep, "Mathlib.Only") || objectExists(root, "Unrelated") {
		t.Fatal("incorrect build scope")
	}
	if p = inspectImports(root, source, false); p.notice().Status != "" {
		t.Fatal(p)
	}
	d, _ := loadDocument(path, false)
	a.doc = d
	a.projectRoot = root
	draft, res, e := a.syncDraft(ctx, d.id, source, true, 1)
	if draft == nil || e != nil {
		t.Fatal(res, e)
	}
	defer draft.close()
	r, e := a.diagnostics(ctx, draft)
	if e != nil || r.Status != "accepted" {
		t.Fatal(r, e)
	}
}
func TestCancelledFetchPreservesCheckout(t *testing.T) {
	if _, e := exec.LookPath("git"); e != nil {
		t.Skip("requires git")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	root := testWorkDir(t)
	b := &projectBuild{root: root}
	p := importPackage{dependencyPin: dependencyPin{Name: "mathlib", URL: "https://example.invalid/mathlib", Rev: strings.Repeat("a", 40)}, checkout: filepath.Join(root, ".lake", "packages", "mathlib"), state: "missing"}
	if e := retrievePinned(ctx, root, p, b, false); !errors.Is(e, context.Canceled) {
		t.Fatalf("cancel failed: %v", e)
	}
	if isDirectory(p.checkout) {
		t.Fatal("published partial checkout")
	}
}
