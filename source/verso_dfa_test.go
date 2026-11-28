package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPlaygroundDFA(t *testing.T) {
	root, file := os.Getenv("MIRA_TEST_VERSO_PROJECT"), os.Getenv("MIRA_TEST_DFA")
	if root == "" || file == "" {
		t.Skip("requires the Playground DFA example and prepared Verso project")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	session := newManualSession(root)
	defer session.cancel()
	source := string(data)
	output := t.TempDir()
	if target := os.Getenv("MIRA_TEST_PREVIEW_OUTPUT"); target != "" {
		output = target
	}
	for i, phrase := range []string{"DFA Language Equivalence", "Edited DFA Language Equivalence"} {
		if i > 0 {
			source = strings.Replace(source, "DFA Language Equivalence", phrase, 1)
		}
		dst := filepath.Join(output, []string{"first", "edited"}[i])
		start := time.Now()
		if err := session.render(context.Background(), source, dst); err != nil {
			t.Fatal(err)
		}
		page, err := os.ReadFile(filepath.Join(dst, "html-single", "index.html"))
		if err != nil || !strings.Contains(string(page), phrase) || strings.Count(string(page), "<svg") < 2 {
			t.Fatal("missing DFA diagrams or title", err)
		}
		t.Logf("DFA render %d: %v", i, time.Since(start))
	}
}
