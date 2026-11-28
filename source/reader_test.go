package main

import (
	"context"
	"testing"
)

func TestProjectReaderAreasAndDirection(t *testing.T) {
	p := &projectReader{modules: map[string]*readerModule{}, byName: map[string][]readerHit{}}
	p.addSource("Paper.Main", "Paper/Main.lean", "import Analysis.DirichletCharacter\nimport Analysis.Fourier\nnamespace Paper\ntheorem result : True := trivial\nend Paper")
	p.addSource("Analysis.DirichletCharacter", "Analysis/DirichletCharacter.lean", "theorem dirichletCharacter : True := trivial")
	p.addSource("Analysis.Fourier", "Analysis/Fourier.lean", "theorem fourier : True := trivial")
	p.classify()
	ctx := context.Background()
	v, e := p.view(ctx, readerQuery{Action: "directories", From: "Paper", To: "Analysis"})
	if e != nil {
		t.Fatal(e)
	}
	m := v.(map[string]any)
	edges := m["edges"].([]atlasEdge)
	if len(edges) != 1 || edges[0] != (atlasEdge{"Paper", "Analysis", 2}) || m["sampleCount"] != 2 {
		t.Fatal(m)
	}
	v, e = p.view(ctx, readerQuery{Area: "number", Second: "harmonic"})
	if e != nil || v.(map[string]any)["matched"] != 1 {
		t.Fatal(v, e)
	}
	if len(p.byName["result"]) != 1 || p.byName["result"][0].Line != 4 {
		t.Fatal(p.byName)
	}
	c, e := loadCatalog()
	if e != nil {
		t.Fatal(e)
	}
	rows := c.search("", "Mathlib", false, 0, 12, subjectIDs["analyticnt"])
	if len(rows.Rows) == 0 {
		t.Fatal("missing analytic number theory results")
	}
	for _, r := range rows.Rows {
		th, ok := c.namedTheorem(r.Name)
		if !ok || !th.subjects.matches(subjectIDs["number"]) {
			t.Fatal(r.Name)
		}
	}
}
func TestRiemannProjectReader(t *testing.T) {
	app := app{}
	p, e := app.newReader(context.Background(), &document{id: "demo"}, readerQuery{Repository: rhRepository})
	if e != nil {
		t.Fatal(e)
	}
	if len(p.modules) != 175187 || p.entry != "Main" || p.modules["Main"].File != rhRoot+"Main.lean" || len(p.modules["Main"].Imports) != 2 {
		t.Fatal(p.entry, len(p.modules))
	}
	if p.walkthrough != nil {
		t.Fatal("original edition offered a project-level walkthrough")
	}
	v, e := p.view(context.Background(), readerQuery{Action: "directories", From: "Main", To: "Statements"})
	if e != nil || v.(map[string]any)["sampleCount"] != 1 {
		t.Fatal(e)
	}
}
