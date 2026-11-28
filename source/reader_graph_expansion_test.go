package main

import (
	"context"
	"reflect"
	"testing"
)

func TestSimultaneousDirectoryExpansion(t *testing.T) {
	p := projectReader{baseGroups: []string{"Alpha", "Beta"}, modules: map[string]*readerModule{
		"Alpha.Red.One":        {Imports: []string{"Beta.Blue.Two"}},
		"Alpha.Red.Deep.Three": {Imports: []string{"Alpha.Red.One", "Beta.Blue.Two"}},
		"Beta.Blue.Two":        {},
	}}
	ctx := context.Background()
	result, err := p.refineGraph(ctx, []string{"Beta", "Alpha.Red", "Alpha"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(result.ExpandedDirs, []string{"Alpha", "Alpha.Red", "Beta"}) {
		t.Fatal(result)
	}
	counts := map[[2]string]int{}
	for _, link := range result.Links {
		counts[[2]string{result.Groups[link.From], result.Groups[link.To]}] = link.Count
	}
	if counts[[2]string{"Alpha.Red.Deep", "Alpha.Red.One"}] != 1 || counts[[2]string{"Alpha.Red.One", "Beta.Blue"}] != 1 || counts[[2]string{"Alpha.Red.Deep", "Beta.Blue"}] != 1 {
		t.Fatal(counts)
	}
	if _, err = p.refineGraph(ctx, []string{"Beta"}); err != nil {
		t.Fatal(err)
	}
	if graphGroup("Alpha.Red.One", p.graphGroups) != p.graphGroups["Alpha"] || graphGroup("Beta.Blue.Two", p.graphGroups) != p.graphGroups["Beta.Blue"] {
		t.Fatal(p.graphGroups)
	}
	if _, err = p.refineGraph(ctx, []string{"Missing"}); err == nil {
		t.Fatal("expected unknown directory error")
	}
}

func TestDirectoryExpandsToFilesAndPreservesItsNamesakeModule(t *testing.T) {
	p := projectReader{baseGroups: []string{"Proof", "Statements"}, modules: map[string]*readerModule{
		"Proof":        {Imports: []string{"Proof.Steps"}},
		"Proof.Steps":  {Imports: []string{"Proof.Basics", "Statements"}},
		"Proof.Basics": {},
		"Statements":   {},
	}}
	graph, err := p.refineGraph(context.Background(), []string{"Proof"})
	if err != nil {
		t.Fatal(err)
	}
	if len(graph.Groups) != 4 || len(graph.Links) != 3 {
		t.Fatal(graph)
	}
	for name := range p.modules {
		id, ok := p.graphGroups[name]
		if !ok || graphGroup(name, p.graphGroups) != id {
			t.Fatal(name, graph)
		}
	}
}
