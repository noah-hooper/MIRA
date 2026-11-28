package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewProjectAndSourcePreserveExistingFiles(t *testing.T) {
	parent := t.TempDir()
	first, err := makeProject(parent, "My Proofs")
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(first)
	if filepath.Base(first) != "Proofs.lean" || !strings.Contains(string(readSmall(configFile(root), 2048)), `name = "my_proofs"`) || toolchainFor(root) != "leanprover/lean4:v"+workedProof.Version {
		t.Fatal("incomplete starter project")
	}
	original := "theorem edited : True := trivial\n"
	if err := os.WriteFile(first, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = makeProject(parent, "My Proofs"); err == nil {
		t.Fatal("reused existing project")
	}
	if err = newSource(first, ""); err == nil {
		t.Fatal("overwrote existing source")
	}
	if got := string(readSmall(first, 1024)); got != original {
		t.Fatal("lost file contents")
	}
	for _, name := range []string{"..", "../Escape", "/root", "bad\\folder", "bad:file", "CON", "foo.", ""} {
		if _, err := makeProject(parent, name); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
}

func TestHoverSeparatesLeanDeclarationAndDocstring(t *testing.T) {
	sig := "VerifiedMergeSort.merge_ordered.{u} {α : Type u}\n  (xs ys : List α) : True"
	markdown := "```lean4\r\n" + sig + "\r\n```\r\n\r\n***\r\nIf both inputs are ordered, the merge is ordered.\r\n\r\n***\r\n\r\n*import VerifiedMergeSort*"
	got, docs := hoverParts(markdown)
	if got != sig || docs != "If both inputs are ordered, the merge is ordered." {
		t.Fatalf("signature %q, documentation %q", got, docs)
	}
	got, docs = hoverParts("```lean\nf : Nat\n```\n\n***\n*import Init*")
	if got != "f : Nat" || docs != "" {
		t.Fatalf("unexpected metadata %q, %q", got, docs)
	}
}
