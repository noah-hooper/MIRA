package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReaderRecordingUsesExactCheckedSource(t *testing.T) {
	if _, e := leanTool("lean"); e != nil {
		t.Skip("needs installed Lean")
	}
	root := t.TempDir()
	file := filepath.Join(root, "Example.lean")
	body := "theorem identityExample (p : Prop) (h : p) : p := by\n  exact h\n"
	if e := os.WriteFile(file, []byte(body), 0600); e != nil {
		t.Fatal(e)
	}
	d := newDocument(file, body, body, false)
	d.start()
	if d.lean == nil {
		t.Fatal(d.problem)
	}
	defer d.close()
	a := app{doc: d, preview: d, draftDir: t.TempDir()}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if e := d.lean.wait(ctx); e != nil {
		t.Fatal(e)
	}
	q := readerQuery{Source: body, Preview: d.id}
	pack, e := a.captureReader(ctx, d, q)
	if e != nil {
		t.Fatal(e)
	}
	if pack.Source != body || pack.SourceSHA256 != readerHash(body) || pack.Format != "mira-infoview/1" {
		t.Fatal(pack)
	}
	for _, s := range pack.States {
		if s.Line == 2 && strings.Contains(s.Before.Text, "p") && s.After.Kind == "closed" {
			q.Source += "-- changed"
			if _, e = a.captureReader(ctx, d, q); e == nil {
				t.Fatal("accepted modified source")
			}
			return
		}
	}
	t.Fatal("missing tactic goal transition", pack.States)
}
