package main

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestCatalogArchiveWithFileAndDirectoryLinks(t *testing.T) {
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	add := func(name, content string, mode os.FileMode) {
		header := zip.FileHeader{Name: "repo/" + name}
		header.SetMode(mode)
		file, err := writer.CreateHeader(&header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = file.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	add("lean-toolchain", "lean/lean-toolchain", os.ModeSymlink|0777)
	add("docs/examples", "../lean", os.ModeSymlink|0777)
	add("docs/old", "removed.md", os.ModeSymlink|0777)
	add("lean/lean-toolchain", "leanprover/lean4:v4.36.0", 0644)
	add("lean/Example.lean", "example : True := trivial", 0644)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	archive, err := zip.NewReader(bytes.NewReader(buffer.Bytes()), int64(buffer.Len()))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err = unpackCatalogProject(archive, dir, true); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"lean/Example.lean", "lean-toolchain"} {
		stat, err := os.Lstat(filepath.Join(dir, name))
		if err != nil || !stat.Mode().IsRegular() {
			t.Fatalf("expected regular file %s: %v", name, err)
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "lean-toolchain")); err != nil || string(b) != "leanprover/lean4:v4.36.0" {
		t.Fatal(string(b), err)
	}
	for _, name := range []string{"docs/examples", "docs/old"} {
		if _, err = os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("unexpected %s: %v", name, err)
		}
	}
}
