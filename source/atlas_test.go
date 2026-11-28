package main

import (
	"context"
	"testing"
)

func TestAtlasCountsAndImportChain(t *testing.T) {
	p := &projectReader{entry: "Main", modules: map[string]*readerModule{}, byName: map[string][]readerHit{}}
	p.addSource("Main", "Main.lean", "import Paper.Step\ntheorem result : True := trivial\n")
	p.addSource("Paper.Step", "Paper/Step.lean", "import Basics.Fourier\ndef step := True")
	p.addSource("Basics.Fourier", "Basics/Fourier.lean", "def fourier := True\n")
	p.classify()
	a, err := p.atlas(context.Background())
	if err != nil || len(a.Names) != 3 || a.Cyclic || a.Known != 3 || len(a.Order) != 3 || a.Names[a.Order[0]] != "Fourier" || a.Names[a.Order[2]] != "Main" {
		t.Fatalf("bad module chain: %+v, %v", a, err)
	}
	if len(a.Links) != 2 || p.modules["Main"].Lines != 2 || p.modules["Main"].Declarations != 1 || p.modules["Basics.Fourier"].Topics == 0 || p.modules["Paper.Step"].Topics != 0 {
		t.Fatalf("incorrect import metrics: %+v", a)
	}
	v, err := p.edgeFiles(context.Background(), "Paper", "Basics", 0)
	if err != nil || v.(map[string]any)["total"] != 1 {
		t.Fatalf("missing edge files: %+v %v", v, err)
	}
	rows := v.(map[string]any)["rows"].([]readerHit)
	if rows[0].Module != "Paper.Step" || rows[0].Name != "Basics.Fourier" {
		t.Fatal(rows)
	}
}
