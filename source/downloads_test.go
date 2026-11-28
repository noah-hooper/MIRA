package main

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestProofDownloadsKeepExistingCopies(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	results := make(chan string, 8)
	for i := 0; i < cap(results); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			name, err := writeDownload(dir, downloadStem("../../Primes"), "tex", []byte("first proof"))
			if err != nil {
				t.Error(err)
				return
			}
			results <- name
		}()
	}
	wg.Wait()
	close(results)
	seen := map[string]bool{}
	for name := range results {
		if seen[name] || !filepath.IsLocal(name) {
			t.Fatalf("unexpected download: %s", name)
		}
		seen[name] = true
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !bytes.Equal(b, []byte("first proof")) {
			t.Fatal(name, err)
		}
	}
	if len(seen) != 8 {
		t.Fatal(seen)
	}
}
func TestProofDownloadsRespectXDG(t *testing.T) {
	if filepath.Separator != '/' {
		t.Skip("Unix XDG syntax")
	}
	if got := xdgDownloadPath("XDG_DOWNLOAD_DIR=\"$HOME/My Downloads\"\n", "/test-home"); got != "/test-home/My Downloads" {
		t.Fatal(got)
	}
	if got := xdgDownloadPath("XDG_DOWNLOAD_DIR=\"relative\"", "/test-home"); got != "" {
		t.Fatal(got)
	}
}
