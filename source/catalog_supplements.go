package main

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// arXiv can publish the entire Lake project as individual ancillary files.
type supplementFile struct{ address, relative string }

func ancillarySource(base *url.URL, page []byte) (sourceLink, bool) {
	if base.Scheme != "https" || base.Host != "arxiv.org" || !strings.HasSuffix(base.Path, "/anc/") {
		return sourceLink{}, false
	}
	seen := map[string]bool{}
	var files []supplementFile
	leanFiles := 0
	for _, match := range webLinks.FindAllSubmatch(page, -1) {
		u, err := base.Parse(html.UnescapeString(string(match[1])))
		if err != nil || u.Scheme != "https" || u.Host != base.Host || u.User != nil || !strings.HasPrefix(u.Path, base.Path) {
			continue
		}
		relative := strings.TrimPrefix(u.Path, base.Path)
		if path.Clean(relative) != relative || strings.ContainsAny(relative, "\\:") || !filepath.IsLocal(filepath.FromSlash(relative)) || seen[relative] {
			continue
		}
		name := path.Base(relative)
		if !strings.HasSuffix(name, ".lean") && name != "lean-toolchain" && name != "lake-manifest.json" && name != "lakefile.toml" && !strings.HasPrefix(strings.ToLower(name), "readme") && !strings.HasPrefix(strings.ToLower(name), "license") {
			continue
		}
		if strings.HasSuffix(name, ".lean") {
			leanFiles++
		}
		seen[relative] = true
		files = append(files, supplementFile{u.String(), relative})
	}
	if leanFiles == 0 {
		return sourceLink{}, false
	}
	return sourceLink{URL: strings.TrimSuffix(base.String(), "/"), Label: fmt.Sprintf("Lean sources and project files (%d)", len(files)), Type: "supplement", parts: files}, true
}

func fetchSupplement(ctx context.Context, files []supplementFile, directory string) error {
	if isDirectory(directory) {
		return nil
	}
	if len(files) == 0 || len(files) > 250 {
		return errors.New("This supplement exceeds the automatic file limit. Open the source page to get the full package.")
	}
	parent := filepath.Dir(directory)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(parent, ".ancillary-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	var total int
	for _, file := range files {
		resp, err := catalogGet(ctx, file.address)
		if err != nil {
			return err
		}
		const perFile = 4 << 20
		data, e := io.ReadAll(io.LimitReader(resp.Body, perFile+1))
		resp.Body.Close()
		if e != nil {
			return e
		}
		total += len(data)
		if len(data) > perFile || total > 64<<20 {
			return errors.New("This supplement exceeds the automatic source size. Open the source page for the complete download.")
		}
		target := filepath.Join(stage, filepath.FromSlash(file.relative))
		if err = os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return err
		}
		if err = os.WriteFile(target, data, 0600); err != nil {
			return err
		}
	}
	if err = os.Rename(stage, directory); err != nil && !isDirectory(directory) {
		return err
	}
	return nil
}
