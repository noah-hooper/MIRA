package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
)

// The fixture is the v4.35.0 lean4export output for the core theorem Nat.add_comm.
func TestImportRealLeanProofTerms(t *testing.T) {
	f, err := os.Open("testdata/nat-add-comm.ndjson.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	g, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	data, err := io.ReadAll(g)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	compressed := enc.EncodeAll(data, nil)
	enc.Close()
	source := &walkData{Revision: shortGRHRev}
	for i, name := range []string{"Nat.add_comm", "Nat", "Nat.zero", "Nat.succ", "Eq"} {
		source.Nodes = append(source.Nodes, walkNode{Name: name})
		source.Roots = append(source.Roots, i)
	}
	ed := &shortEdition{label: "fixture", digest: fmt.Sprintf("%x", sha256.Sum256(data)), compressed: fmt.Sprintf("%x", sha256.Sum256(compressed)), graph: func() (*walkData, error) { return source, nil }}
	path := filepath.Join(t.TempDir(), "solution")
	for _, b := range [][]byte{data, compressed} {
		if err = os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
		result, err := readEditionExport(context.Background(), path, ed)
		if err != nil {
			t.Fatal(err)
		}
		w := &proofWalk{data: result, target: -1}
		if err = w.selectRoot(context.Background(), 0); err != nil {
			t.Fatal(err)
		}
		if len(w.route) < 12 || len(result.Nodes[result.Roots[0]].Refs) == 0 {
			t.Fatalf("incomplete export route of %d declarations", len(w.route))
		}
	}
	if err = os.WriteFile(path, bytes.Replace(data, []byte("Nat"), []byte("Xat"), 1), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = readEditionExport(context.Background(), path, ed); err == nil {
		t.Fatal("accepted incorrect digest")
	}
}

func TestShortWalksOpenTheirOwnSource(t *testing.T) {
	ctx := context.Background()
	for _, ed := range []*shortEdition{readableEdition, compactEdition} {
		t.Run(ed.label, func(t *testing.T) {
			app := &app{}
			reader, err := app.newReader(ctx, &document{id: "walk"}, readerQuery{Repository: shortGRHRepo, Edition: ed.directory})
			if err != nil {
				t.Fatal(err)
			}
			walk := reader.walkthrough
			modules, line := 803, 5
			if ed == compactEdition {
				modules, line = 794, 4
			}
			if len(reader.modules) != modules || reader.identity(&document{}) != shortGRHRepo+"#"+ed.directory {
				t.Fatal("incorrect edition")
			}
			for i, root := range walk.data.Roots {
				if err := walk.selectRoot(ctx, i); err != nil {
					t.Fatal(err)
				}
				if len(walk.route) < 1000 || len(walk.pos) != len(walk.route) || walk.route[len(walk.route)-1] != root {
					t.Fatal("incomplete route", i)
				}
				names := map[string]bool{}
				for _, stage := range walk.stages {
					names[stage["name"].(string)] = true
				}
				if !names[walk.data.Nodes[root].Name] || !names["New.grh"] {
					t.Fatal("missing headline or GRH", i)
				}
				off := len(walk.route) - 1
				value, err := walk.step(readerQuery{Offset: off})
				if err != nil {
					t.Fatal(err)
				}
				step := value.(map[string]any)
				if !strings.Contains(step["excerpt"].(string), walk.data.Nodes[root].Name) {
					t.Fatal("wrong source", step)
				}
				if i == 0 && (step["line"] != line || step["refsCount"] != 2) {
					t.Fatal(step)
				}
				if _, err = walk.step(readerQuery{Offset: len(walk.route)}); err == nil {
					t.Fatal("out of bounds step")
				}
			}
			file := reader.modules["Main"]
			txt, err := app.readerSource(ctx, &document{}, reader, file)
			if err != nil || !strings.HasPrefix(file.File, ed.directory+"/src/") || !strings.Contains(strings.Split(txt, "\n")[line-1], "theorem riemannHypothesis") {
				t.Fatal(file, err)
			}
		})
	}
}
func TestWalkExportTracksValueAndTypeEdges(t *testing.T) {
	src := &walkData{Revision: "sample", Nodes: []walkNode{{Name: "Final", Module: "Main", Line: 4}}, Roots: []int{0}, Guide: []walkMilestone{{0, "Conclusion"}}}
	lines := []string{
		`{"meta":{"format":{"version":"3.1.0"}}}`,
		`{"in":1,"str":{"pre":0,"str":"PropType"}}`, `{"in":2,"str":{"pre":0,"str":"First"}}`, `{"in":3,"str":{"pre":0,"str":"Final"}}`,
		`{"ie":0,"sort":0}`, `{"axiom":{"name":1,"type":0}}`, `{"ie":1,"const":{"name":1,"us":[]}}`, `{"axiom":{"name":2,"type":1}}`,
		`{"ie":2,"const":{"name":2,"us":[]}}`, `{"ie":3,"app":{"fn":2,"arg":2}}`, `{"thm":{"name":3,"type":1,"value":3,"all":[3]}}`,
	}
	data, err := parseWalkExport(context.Background(), strings.NewReader(strings.Join(lines, "\n")), src, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	w := &proofWalk{data: data, mode: "export", target: -1}
	if err = w.selectRoot(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	n := data.Nodes[w.route[len(w.route)-1]]
	if len(w.route) != 3 || n.Name != "Final" || n.Module != "Main" || len(n.Refs) != 1 || data.Nodes[n.Refs[0]].Name != "First" || len(n.Types) != 1 || data.Nodes[n.Types[0]].Name != "PropType" {
		t.Fatal(w.route, n)
	}
	visual, err := w.layout(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	points := visual.(map[string]any)["points"].([]byte)
	if len(points) != 12 || binary.LittleEndian.Uint16(points[8:]) != 65535 {
		t.Fatal("missing conclusion on map")
	}
	edges := visual.(map[string]any)["links"].([]byte)
	for row, want := range [][]int{{}, {0}, {1, 0}} {
		size, n := binary.Uvarint(edges)
		if n <= 0 || int(size) != len(want) {
			t.Fatal("wrong degree", row)
		}
		edges = edges[n:]
		for _, id := range want {
			to, n := binary.Uvarint(edges)
			if n <= 0 || int(to) != id {
				t.Fatal("wrong destination", row)
			}
			edges = edges[n:]
		}
	}
	if len(edges) != 0 {
		t.Fatal("unexpected map data")
	}
	if _, err = parseWalkExport(context.Background(), strings.NewReader(strings.Join(lines[:len(lines)-1], "\n")), src, ""); err == nil {
		t.Fatal("accepted missing theorem")
	}
}
