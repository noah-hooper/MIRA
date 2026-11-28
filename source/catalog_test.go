package main

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPinnedProofAndDirectories(t *testing.T) {
	c, err := loadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	hits := c.search("Huang sensitivity", "Archive", false, 0, 5)
	if len(hits.Rows) == 0 || hits.Rows[0].Name != "Sensitivity.huang_degree_theorem" {
		t.Fatal(hits)
	}
	suggest := c.search("huang_deg", "", true, 0, 10)
	if len(suggest.Rows) == 0 || suggest.Rows[0].Module != "Archive.Sensitivity" {
		t.Fatal(suggest)
	}
	got := importedMathlib("-- import Archive.Missing\nimport Archive.Sensitivity Archive.Nonexistent\nimport Archive.Sensitivity\n")
	if len(got) != 1 || got[0] != "Archive.Sensitivity" {
		t.Fatal(got)
	}
	for _, family := range []string{"Papers", "Community"} {
		list, total := directorySearch("", family, 0, 25)
		if total < 25 || len(list) != 25 {
			t.Fatal(family, total)
		}
	}
	list, total := c.packageSearch("Physlib", "leanprover/lean4:v4.36.0", 0, 5, true)
	if total < 1 || !strings.EqualFold(list[0].Name, "Physlib") {
		t.Fatal(list)
	}
}
func TestNestedProjectAndReadOnlySource(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "paper", "proof")
	if err := os.MkdirAll(project, 0700); err != nil {
		t.Fatal(err)
	}
	for n, s := range map[string]string{"lakefile.toml": "name=\"demo\"", "A.lean": "-- one\ntheorem a : True := True.intro", "lean-toolchain": "leanprover/lean4:v4.36.0"} {
		if err := os.WriteFile(filepath.Join(project, n), []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	places, e := discoverPlaces(root, "paper/proof")
	if e != nil || len(places) != 1 || places[0].Path != "paper/proof" {
		t.Fatal(places, e)
	}
	read, e := readCatalogPlace(places[0], "A.lean", 2)
	if e != nil || read.(map[string]any)["text"] != "theorem a : True := True.intro" {
		t.Fatal(read, e)
	}
	if _, err := readCatalogPlace(places[0], "../outside.lean", 1); err == nil {
		t.Fatal("read outside project")
	}
	if _, err := readCatalogPlace(places[0], ".lake/foo.lean", 1); err == nil {
		t.Fatal("read dependency cache")
	}
	if _, ok := repositoryLink("https://github.com.example.org/owner/project"); ok {
		t.Fatal("invalid repository host")
	}
}

func TestArxivSupplementKeepsLakeProject(t *testing.T) {
	page := []byte(`<a href="lean/Proof.lean">file</a><a href="lean/Proof/Bounds.lean">file</a><a href="lean/lakefile.toml">Lake</a><a href="lean/lean-toolchain">Lean</a><a href="https://other.example/foo.lean">other</a><a href="../Private.lean">outside</a>`)
	u, _ := url.Parse("https://arxiv.org/src/2611.24320v1/anc/")
	link, ok := ancillarySource(u, page)
	if !ok || link.Type != "supplement" || len(link.parts) != 4 || link.parts[1].relative != "lean/Proof/Bounds.lean" {
		t.Fatal(link)
	}
}
