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

func TestLocalSuggestionsAndMessages(t *testing.T) {
	if _, e := leanTool("lean"); e != nil {
		t.Skip("requires Lean")
	}
	dir := t.TempDir()
	const src = "#eval [1, 2, 3].reverse\nexample (xs : List Nat) : xs.reverse.reverse = xs := by\n  simp?\nexample (n : Nat) : n + 0 = n := by sorry\n"
	file := filepath.Join(dir, "Steps.lean")
	if e := os.WriteFile(file, []byte(src), 0600); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	d := newDocument(file, src, src, false)
	d.start()
	if d.lean == nil {
		t.Fatal(d.problem)
	}
	defer d.close()
	r, e := d.checkFile(ctx)
	if e != nil {
		t.Fatal(e)
	}
	var eval bool
	for _, m := range r.Messages {
		eval = eval || strings.Contains(m.Message, "[3, 2, 1]")
	}
	if !eval || r.Status != "incomplete" || r.Total < 1 {
		t.Fatal("expected eval output alongside an incomplete proof", r)
	}
	rows, e := d.codeActions(ctx, position{2, 4}, "")
	if e != nil {
		t.Fatal(e)
	}
	var found bool
	for _, s := range rows {
		if len(s.Changes) == 1 && s.Changes[0].Insert == "simp only [List.reverse_reverse]" {
			c := s.Changes[0]
			found = d.text[d.offsets[c.From]:d.offsets[c.To]] == "simp?"
		}
	}
	if !found {
		t.Fatalf("Lean's native edit unavailable: %+v", rows)
	}
	pos := strings.LastIndex(src, "sorry")
	proposals, e := d.suggestStep(ctx, pos, pos+5, "")
	if e != nil {
		t.Fatal(e)
	}
	found = false
	for _, s := range proposals {
		c := s.Changes[0]
		found = found || (c.From == pos && c.To == pos+5 && c.Insert == "rfl")
	}
	if !found {
		t.Fatalf("missing local rfl proposal: %+v", proposals)
	}
	b, _ := os.ReadFile(file)
	if string(b) != src || d.text != src || d.lean.version != 1 {
		t.Fatal("search changed the active proof")
	}
}

func TestResolveNativeQuickFix(t *testing.T) {
	if _, err := leanTool("lean"); err != nil {
		t.Skip("requires Lean")
	}
	const source = "#guard_msgs in\n#eval 1 + 2\n"
	d := newDocument(filepath.Join(t.TempDir(), "Message.lean"), source, source, false)
	d.start()
	if d.lean == nil {
		t.Fatal(d.problem)
	}
	defer d.close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := d.checkFile(ctx); err != nil {
		t.Fatal(err)
	}
	at := position{0, 4}
	actions, err := d.codeActions(ctx, at, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range actions {
		if a.Resolve == "" || !strings.Contains(a.Title, "#guard_msgs") {
			continue
		}
		fixes, err := d.codeActions(ctx, at, a.Resolve)
		if err != nil || len(fixes) != 1 || len(fixes[0].Changes) != 1 || !strings.Contains(fixes[0].Changes[0].Insert, "info: 3") {
			t.Fatal("unresolved native quick fix", fixes, err)
		}
		return
	}
	t.Fatal("missing native quick fix", actions)
}

func TestMathSubjectFilters(t *testing.T) {
	c, e := loadCatalog()
	if e != nil {
		t.Fatal(e)
	}
	comb := subjectIDs["combinatorics"]
	alg := subjectIDs["algebra"]
	r := c.search("Huang sensitivity", "Archive", false, 0, 6, comb)
	if len(r.Rows) == 0 || r.Rows[0].Name != "Sensitivity.huang_degree_theorem" {
		t.Fatal(r)
	}
	for _, v := range c.search("Huang sensitivity", "Archive", false, 0, 25, alg).Rows {
		if v.Name == "Sensitivity.huang_degree_theorem" {
			t.Fatal("filter ignored")
		}
	}
	rows := indexContents("Section.lean", "import Mathlib.NumberTheory.Fermat\n/-- A test. -/\ntheorem example1 : True := trivial\n")
	if len(rows) < 2 || !rows[1].subjects.matches(subjectIDs["number"]) || !rows[0].subjects.matches(subjectIDs["number"]) {
		t.Fatal(rows)
	}
	if subjectMask("String").matches(alg) || !subjectMask("Some.Directory").matches(otherSubject) {
		t.Fatal("unrelated subject matches")
	}
	rows = indexContents("Section.lean", "public import Topology\n-- import Mathlib.NumberTheory.Fermat\n")
	if !rows[0].subjects.matches(subjectIDs["topology"]) || rows[0].subjects.matches(subjectIDs["number"]) {
		t.Fatal("expected only the declared subject", rows)
	}
	physics := subjectIDs["physics"]
	papers, total := directorySearch("quantum", "Papers", 0, 25, physics)
	if len(papers) == 0 || total < len(papers) {
		t.Fatal("missing mathematical physics papers")
	}
}

func TestSuggestionRanges(t *testing.T) {
	d := newDocument("/test", "a𝒙z\nnext", "", false)
	d.lean = &leanServer{uri: "file:///test"}
	for _, p := range []position{{0, 2}, {0, 5}, {1, -1}, {2, 0}} {
		if _, ok := d.sourceOffset(p); ok {
			t.Fatal("bad UTF-16 position", p)
		}
	}
	for _, p := range []position{{0, 1}, {0, 3}, {0, 4}, {1, 4}} {
		if _, ok := d.sourceOffset(p); !ok {
			t.Fatal("valid UTF-16 position", p)
		}
	}
}

func TestQuickFixRequiresWholeVersionedLocalEdit(t *testing.T) {
	d := newDocument("/test", "abc\n", "", false)
	d.lean = &leanServer{uri: "file:///test"}
	raw := `{"title":"Fix","edit":{"documentChanges":[{"textDocument":{"uri":"file:///test","version":1},"edits":[{"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":1}},"newText":"A"}]}]}}`
	for _, test := range []struct {
		input string
		valid bool
	}{
		{raw, true},
		{strings.Replace(raw, `"version":1`, `"version":2`, 1), false},
		{strings.Replace(raw, `"documentChanges":[`, `"documentChanges":[{"kind":"delete","uri":"file:///test"},`, 1), false},
		{strings.Replace(raw, `"documentChanges":[`, `"documentChanges":[{"textDocument":{"uri":"file:///other"},"edits":[]},`, 1), false},
	} {
		var a lspAction
		if err := json.Unmarshal([]byte(test.input), &a); err != nil {
			t.Fatal(err)
		}
		if _, valid := d.localAction(a); valid != test.valid {
			t.Fatal("unexpected edit validity", test.input)
		}
	}
}
