package main

import (
	"context"
	"testing"
)

func TestReaderProofNamesAndCoverage(t *testing.T) {
	p := &projectReader{modules: map[string]*readerModule{}, byName: map[string][]readerHit{}}
	p.addSource("Paper", "Paper.lean", "namespace Paper\n/-- Main result of the paper. -/\ntheorem finish : True := A.helper\nend Paper")
	p.addSource("A", "A.lean", "namespace A\ntheorem helper : True := trivial\nend A")
	p.addSource("B", "B.lean", "namespace B\ntheorem helper : True := trivial\nend B")
	p.add(&readerModule{Name: "Unknown", File: "Unknown.lean", Lines: -1, Declarations: -1})
	ctx := context.Background()
	hits, err := p.proofReferences(ctx, readerQuery{Module: "Paper", Names: []string{"helper", "A.helper", "Other.helper"}})
	if err != nil || len(hits["helper"]) != 2 || len(hits["A.helper"]) != 1 || len(hits["Other.helper"]) != 0 {
		t.Fatal(hits, err)
	}
	if len(p.mainResults) != 1 || p.mainResults[0].Name != "Paper.finish" || p.mainResults[0].Line != 3 {
		t.Fatal(p.mainResults)
	}
	a, err := p.atlas(ctx)
	if err != nil || len(a.Unread) != 1 || a.Labels[a.Values[a.Unread[0]][4]][0] != "unread" {
		t.Fatal(a, err)
	}
}
