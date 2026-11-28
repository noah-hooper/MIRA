package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStarterRetainsEditedGuide(t *testing.T) {
	a := &app{draftDir: filepath.Join(t.TempDir(), "drafts")}
	root, err := a.ensureStarterLibrary()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"lean-toolchain", "lakefile.toml", "LibraryImports.lean", ".mira-deps/MD4Lean/wrapper/wrapper.c"} {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	guide := filepath.Join(root, "MiraGuide.lean")
	if err := os.WriteFile(guide, []byte("my edited guide"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ensureStarterLibrary(); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(guide); err != nil || string(got) != "my edited guide" {
		t.Fatal("opening the starter again must preserve edits", err)
	}
}

func TestRenderGuideWithPreparedVersoProject(t *testing.T) {
	project := os.Getenv("MIRA_TEST_VERSO_PROJECT")
	if project == "" {
		t.Skip("requires a prepared Lean 4.36 project with Verso and MD4Lean")
	}
	source, err := assets.ReadFile("examples/MiraGuide.lean")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "output")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	b := &projectBuild{root: project, token: randomID()}
	if err := renderManual(ctx, b, string(source), dir, out); err != nil {
		t.Fatal(err, b.log)
	}
	html, err := os.ReadFile(filepath.Join(out, "html-single", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	page := string(html)
	for _, want := range []string{"0.929263", "q0", "q1", "cantorDiagonal"} {
		if !strings.Contains(page, want) {
			t.Fatalf("rendered guide is missing %q", want)
		}
	}
	if strings.Count(page, "<svg") < 2 {
		t.Fatal("rendered guide is missing the two diagrams")
	}
}

func TestLiveManualEditsReuseLean(t *testing.T) {
	root := os.Getenv("MIRA_TEST_VERSO_PROJECT")
	if root == "" {
		t.Skip("requires a prepared Verso project")
	}
	source, err := assets.ReadFile("examples/MiraGuide.lean")
	if err != nil {
		t.Fatal(err)
	}
	session := newManualSession(root)
	defer session.cancel()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	render := func(text, marker string) {
		t.Helper()
		dest := filepath.Join(t.TempDir(), "html")
		start := time.Now()
		if err := session.render(ctx, text, dest); err != nil {
			t.Fatal(err)
		}
		html, err := os.ReadFile(filepath.Join(dest, "html-single", "index.html"))
		if err != nil || !strings.Contains(string(html), marker) || strings.Count(string(html), "<svg") < 2 {
			t.Fatal("missing updated guide or diagrams", err)
		}
		t.Logf("render %s in %s", marker, time.Since(start))
	}
	render(string(source), "0.929263")
	old := session.doc.lean
	next := strings.ReplaceAll(strings.ReplaceAll(string(source), "1 - Float.cos 1.5", "300 + 37"), "0.929263", "337")
	render(next, "337")
	if session.doc.lean != old {
		t.Fatal("edit restarted the renderer")
	}
	invalid := strings.Replace(next, "300 + 37", "missing_preview_constant", 1)
	if err := session.render(ctx, invalid, t.TempDir()); err == nil || !strings.Contains(err.Error(), "missing_preview_constant") {
		t.Fatal("expected a current Lean error", err)
	}
}

func TestReturnToCheckedTab(t *testing.T) {
	if _, err := leanTool("lean"); err != nil {
		t.Skip("requires Lean")
	}
	path := os.Getenv("MIRA_TEST_HEAVY_FILE")
	if path == "" {
		root := t.TempDir()
		fixtureFile(t, filepath.Join(root, "lakefile.toml"), "name = \"tabs\"\n[[lean_lib]]\nname = \"First\"\n")
		path = filepath.Join(root, "First.lean")
		fixtureFile(t, path, "example : True := trivial\n#eval (List.range 5).sum\n")
	}
	a := &app{draftDir: filepath.Join(t.TempDir(), "drafts")}
	defer a.shutdownLean()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	open := func() {
		t.Helper()
		if _, e := a.open(path, false); e != nil {
			t.Fatal(e)
		}
	}
	check := func(trust bool) *document {
		t.Helper()
		start := time.Now()
		d, r, e := a.syncDraft(ctx, a.doc.id, a.doc.text, trust, 1)
		if e != nil || d == nil {
			t.Fatal(r, e)
		}
		if e = d.lean.wait(ctx); e != nil {
			t.Fatal(e)
		}
		_, e = d.lean.request(ctx, "textDocument/hover", map[string]any{"textDocument": map[string]any{"uri": d.lean.uri}, "position": position{max(0, len(d.lines)-2), 2}})
		if e != nil {
			t.Fatal(e)
		}
		result, e := d.checkFile(ctx)
		if e != nil || result.Status != "accepted" {
			t.Fatal(result, e)
		}
		t.Logf("checked %s in %s", d.name, time.Since(start))
		return d
	}
	open()
	first := check(true)
	other := newDocument(filepath.Join(filepath.Dir(path), "Other.lean"), "example : True := trivial", "", false)
	if _, e := a.replaceDocument(a.doc, other); e != nil {
		t.Fatal(e)
	}
	open()
	second := check(false)
	if first != second || first.lean != second.lean {
		t.Fatal("tab switch discarded the checked environment")
	}
}

func TestUnsavedLiterateModule(t *testing.T) {
	root := os.Getenv("MIRA_TEST_VERSO_PROJECT")
	if root == "" {
		t.Skip("requires a prepared Verso project")
	}
	dir := t.TempDir()
	output := filepath.Join(dir, "out")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	job := &projectBuild{root: root}
	original, err := os.ReadFile(filepath.Join(root, "Proofs.lean"))
	if err != nil {
		t.Fatal(err)
	}
	const marker = "MiraUnsavedMarker"
	if err := renderLiterateDraft(ctx, job, "Proofs", "/-! "+marker+" -/\n#eval 8198\n", dir, output); err != nil {
		t.Fatal(err, job.log)
	}
	html, err := os.ReadFile(filepath.Join(output, "Proofs", "index.html"))
	if err != nil || !strings.Contains(string(html), marker) {
		t.Fatal("missing unsaved prose", err)
	}
	disk, err := os.ReadFile(filepath.Join(root, "Proofs.lean"))
	if err != nil || string(disk) != string(original) {
		t.Fatal("render changed the source", err)
	}
}
