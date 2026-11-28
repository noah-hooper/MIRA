package main

import (
	"context"

	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T, name, src string, sample bool) *document {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if e := os.WriteFile(p, []byte(src), 0600); e != nil {
		t.Fatal(e)
	}
	d, e := loadDocument(p, sample)
	if e != nil {
		t.Fatal(e)
	}
	d.start()
	if d.lean != nil {
		t.Cleanup(d.lean.close)
	}
	return d
}
func demo(t *testing.T) *document {
	t.Helper()
	b, e := assets.ReadFile("examples/Diffusion.lean")
	if e != nil {
		t.Fatal(e)
	}
	return fixture(t, "Diffusion.lean", string(b), true)
}
func tactic(d *document) selection {
	return selection{d.id, d.starts[8] + 2, d.starts[8] + 2 + len("apply congrArg predict")}
}
func TestUTF16AndLineEndings(t *testing.T) {
	d := fixture(t, "Unicode.lean", "-- 🪨\r\nexample (α : Type) : Type := α\r\n", false)
	p, e := d.passage(selection{d.id, 3, 6})
	if e != nil || p.Code != "🪨\n" || p.End != (position{0, 5}) || p.Last != 1 {
		t.Fatal(p, e)
	}
	if _, e = d.passage(selection{d.id, 4, 6}); e == nil {
		t.Fatal("split surrogate")
	}
	p, e = d.passage(selection{d.id, 6, 6})
	if e != nil || p.First != 2 || !p.Cursor || !strings.Contains(p.Code, "α") {
		t.Fatal(p, e)
	}
	if _, e = d.passage(selection{d.id, 10, 999}); e == nil {
		t.Fatal("invalid end")
	}
}
func TestRecordedGoals(t *testing.T) {
	d := demo(t)
	b, _ := assets.ReadFile("examples/goals.json")
	r := parseRecord(b)
	p, _ := d.passage(tactic(d))
	e := d.fallback(p, "unavailable", r)
	if e.Mode != "recorded" || !strings.Contains(e.Start.Text, "⊢ predict") || !strings.Contains(e.End.Text, "⊢ D₁ * t₁ = D₂ * t₂") {
		t.Fatal(e)
	}
	d.sample = false
	if e = d.fallback(p, "unavailable", r); e.Mode != "source" || e.Start.Kind != "unavailable" {
		t.Fatal(e)
	}
}
func TestLiveLean(t *testing.T) {
	if _, e := leanTool("lean"); e != nil {
		t.Skip("requires Lean 4")
	}
	d := demo(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	r, e := d.read(ctx, tactic(d), savedGoals{})
	if e != nil || r.Evidence.Mode != "live" || !strings.HasSuffix(r.Evidence.End.Text, "⊢ D₁ * t₁ = D₂ * t₂") {
		t.Fatal(r, e)
	}
	end := d.starts[9] + len("  exact h")
	r, e = d.read(ctx, selection{d.id, end, end}, savedGoals{})
	if e != nil || r.Evidence.Start.Kind != "closed" {
		t.Fatal(r, e)
	}
	bad := fixture(t, "Broken.lean", "example (p : Prop) : p := by\n  exact missingProof\n", false)
	if e = bad.lean.wait(ctx); e != nil {
		t.Fatal(e)
	}
	if _, e = bad.lean.request(ctx, "textDocument/waitForDiagnostics", map[string]any{"uri": bad.lean.uri, "version": 1}); e != nil {
		t.Fatal(e)
	}
	r, e = bad.read(ctx, selection{bad.id, bad.starts[1] + 2, bad.starts[1] + len("  exact missingProof")}, savedGoals{})
	if e != nil || len(r.Evidence.Diagnostics) == 0 || r.Evidence.Diagnostics[0].Severity != 1 {
		t.Fatal(r, e)
	}
}
func TestLakeProject(t *testing.T) {
	if _, e := leanTool("lake"); e != nil {
		t.Skip("requires Lake")
	}
	root := t.TempDir()
	for name, s := range map[string]string{"lakefile.toml": "name = \"demo\"\nversion = \"0.1.0\"\n[[lean_lib]]\nname = \"Sample\"\n", "Sample.lean": "example (p : Prop) (h : p) : p := by\n  exact h\n"} {
		if e := os.WriteFile(filepath.Join(root, name), []byte(s), 0600); e != nil {
			t.Fatal(e)
		}
	}
	d, e := loadDocument(filepath.Join(root, "Sample.lean"), false)
	if e == nil {
		d.start()
	}
	if e != nil || d.lean == nil {
		t.Fatal(d, e)
	}
	defer d.lean.close()
	tool := d.lean.cmd.Path
	if args := d.lean.cmd.Args; len(args) >= 4 && args[1] == "--mira-worker" {
		tool = args[3]
	}
	if !strings.HasPrefix(filepath.Base(tool), "lake") {
		t.Fatal(tool)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	r, e := d.read(ctx, selection{d.id, d.starts[1] + 2, d.starts[1] + 9}, savedGoals{})
	if e != nil || r.Evidence.Mode != "live" || r.Evidence.End.Kind != "closed" {
		t.Fatal(r, e)
	}
}
