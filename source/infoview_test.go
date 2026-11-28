package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIncrementalLeanChanges(t *testing.T) {
	for _, pair := range [][2]string{{"", "a"}, {"abc", ""}, {"a⊢c", "a⊣c"}, {"𝒙 aa", "𝒚 ab"}, {"a\n𝒙\nold\nz", "a\n𝒙\nβ\nz"}, {"abc", "abc"}, {"xx😉", "😄😉"}} {
		d := newDocument("X.lean", pair[0], "", false)
		change := incrementalChange(d, pair[1])
		r := change["range"].(span)
		a, ok := d.sourceOffset(r.Start)
		b, valid := d.sourceOffset(r.End)
		if !ok || !valid || pair[0][:d.offsets[a]]+change["text"].(string)+pair[0][d.offsets[b]:] != pair[1] {
			t.Fatal(pair, r)
		}
	}
}
func TestExactProjectReferencesAcrossUnsavedImports(t *testing.T) {
	if _, err := leanTool("lean"); err != nil {
		t.Skip("needs Lean")
	}
	dir := t.TempDir()
	write := func(n, s string) {
		if e := os.WriteFile(filepath.Join(dir, n), []byte(s), 0600); e != nil {
			t.Fatal(e)
		}
	}
	write("lakefile.toml", "name = \"refstest\"\n[[lean_lib]]\nname = \"A\"\n[[lean_lib]]\nname = \"B\"\n")
	const original = "namespace R\ntheorem fact (n : Nat) : n = n := rfl\nend R\n"
	const upstream = "namespace R\ntheorem revised (n : Nat) : n = n := rfl\nend R\n"
	const downstream = "import A\nnamespace Unrelated\ntheorem revised : True := trivial\nend Unrelated\nopen R\n-- revised is ignored here\ntheorem consumer : 3 = 3 := revised 3\ntheorem another : True := Unrelated.revised\n"
	write("A.lean", original)
	write("B.lean", downstream)
	d := newDocument(filepath.Join(dir, "A.lean"), upstream, original, false)
	d.workspace = dir
	d.start()
	if d.lean == nil {
		t.Fatal(d.problem)
	}
	defer d.close()
	a := app{doc: d, preview: d, trustedID: d.id}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	q := useRequest{Doc: d.id, Preview: d.id, Source: upstream, Offset: strings.Index(upstream, "revised") + 2, Deep: true}
	out, e := a.projectUses(ctx, d, q)
	if e != nil {
		t.Fatal(e)
	}
	if out.Name != "R.revised" || out.Unindexed != 0 || len(out.Rows) != 1 || out.Rows[0].File != "B.lean" || out.Rows[0].Owner != "consumer" || out.Rows[0].Range.Start.Line != 6 {
		b, _ := json.Marshal(out)
		t.Fatal(string(b))
	}
	if _, e = os.Stat(filepath.Join(dir, "A.olean")); !os.IsNotExist(e) {
		t.Fatal("wrote an artifact into the source tree")
	}
	got, _ := os.ReadFile(filepath.Join(dir, "A.lean"))
	if string(got) != original {
		t.Fatal("modified source")
	}
}
func TestBundledUseIndex(t *testing.T) {
	c, e := loadCatalog()
	if e != nil {
		t.Fatal(e)
	}
	x, e := loadExamples()
	if e != nil {
		t.Fatal(e)
	}
	i := c.named["Real.mul_self_sqrt"]
	found := false
	for _, use := range x.sites[i] {
		owner := c.theorems[use.Owner]
		if owner.Name == "Sensitivity.f_image_g" && use.Line == 335 && use.Col < use.End {
			found = true
		}
	}
	if !found {
		t.Fatal("missing verified example")
	}
}

func TestProjectReferencesTrackImportedDrafts(t *testing.T) {
	t0 := time.Now()
	files := []useFile{
		{module: "A", index: "A.ilean", builtAt: t0},
		{module: "B", text: "import A", index: "B.ilean", builtAt: t0.Add(-time.Minute)},
		{module: "C", text: "import B", index: "C.ilean", builtAt: t0},
		{module: "D", text: "example : True := trivial", index: "D.ilean", builtAt: t0},
	}
	validateProjectIndexes(files)
	if files[0].index == "" || files[1].index != "" || files[2].index != "" || files[2].dependenciesReady || files[3].index == "" {
		t.Fatal("counted a downstream index after an upstream dependency changed")
	}
}
