package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReadingCacheAcrossSourcesAndTrees(t *testing.T) {
	ctx := context.Background()
	c := readingCache{t.TempDir(), 24}
	a, b, tree := digestSource("a"), digestSource("b"), digestSource("tree")+".json"
	put := func(bucket, key string) {
		t.Helper()
		if err := c.put(ctx, bucket, key, bytes.Repeat([]byte("x"), 10)); err != nil {
			t.Fatal(err)
		}
	}
	put("sources", a)
	put("trees", tree)
	old := time.Now().Add(-2 * time.Hour)
	for _, path := range []string{filepath.Join(c.root, "sources", a), filepath.Join(c.root, "trees", tree)} {
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if len(c.get("sources", a, 64)) != 10 {
		t.Fatal("source cache miss")
	}
	put("sources", b)
	if c.get("trees", tree, 64) != nil || c.get("sources", a, 64) == nil || c.get("sources", b, 64) == nil {
		t.Fatal("least recently used file was not evicted")
	}
	keep := filepath.Join(c.root, "sources", "user-note.lean")
	if err := os.WriteFile(keep, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if size, err := c.usage(ctx, true); err != nil || size != 0 {
		t.Fatal(size, err)
	}
	if content, err := os.ReadFile(keep); err != nil || string(content) != "keep" {
		t.Fatal("cleared unrelated file")
	}
}

func TestReadingCacheMigration(t *testing.T) {
	ctx := context.Background()
	c := readingCache{t.TempDir(), 20}
	dir := filepath.Join(c.root, "sources")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"old", "new"} {
		if err := os.WriteFile(filepath.Join(dir, digestSource(id)), []byte(strings.Repeat(id, 6)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if size, err := c.usage(ctx, false); err != nil || size > 20 || size == 0 {
		t.Fatal(size, err)
	}
}
