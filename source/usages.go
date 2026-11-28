package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

//go:embed offline/usage-examples.tsv.gz
var exampleIndex []byte

type exampleSite struct{ Owner, Line, Col, End int }
type examplesByName struct {
	sites  map[int][]exampleSite
	hashes map[string]string
}

var loadExamples = sync.OnceValues(func() (*examplesByName, error) {
	z, err := gzip.NewReader(bytes.NewReader(exampleIndex))
	if err != nil {
		return nil, err
	}
	defer z.Close()
	sc := bufio.NewScanner(z)
	if !sc.Scan() || sc.Text() != "index\t"+fmt.Sprintf("%x", sha256.Sum256(proofIndex)) {
		return nil, errors.New("The example index does not match the theorem catalog.")
	}
	x := &examplesByName{map[int][]exampleSite{}, map[string]string{}}
	for sc.Scan() {
		f := strings.Split(sc.Text(), "\t")
		if len(f) == 3 && f[0] == "M" {
			x.hashes[f[1]] = f[2]
			continue
		}
		if len(f) != 5 {
			return nil, errors.New("Invalid example location.")
		}
		var n [5]int
		for i, v := range f {
			n[i], err = strconv.Atoi(v)
			if err != nil {
				return nil, err
			}
		}
		x.sites[n[0]] = append(x.sites[n[0]], exampleSite{n[1], n[2], n[3], n[4]})
	}
	return x, sc.Err()
})

type useHit struct {
	ID          string `json:"id"`
	File        string `json:"file"`
	Owner       string `json:"owner"`
	Range       span   `json:"range"`
	Project     bool   `json:"project"`
	root, hash  string
	first, last int
}
type useResults struct {
	Name      string   `json:"name"`
	Origin    string   `json:"origin"`
	Rows      []useHit `json:"rows"`
	Unindexed int      `json:"unindexed"`
	Files     int      `json:"files"`
	Note      string   `json:"note,omitempty"`
}
type useRequest struct {
	Doc, Preview, Source, Name, ID string
	Offset                         int
	Deep                           bool
}

func useHash(text string) string    { return fmt.Sprintf("%x", sha256.Sum256([]byte(text))) }
func moduleFile(name string) string { return strings.ReplaceAll(name, ".", "/") + ".lean" }
func (a *app) projectText(d *document, path, active string) (string, error) {
	if filepath.Clean(path) == filepath.Clean(d.path) {
		return active, nil
	}
	b := readSmall(path, 4<<20)
	if b == nil {
		return "", errors.New("Source is unavailable or larger than 4 MiB.")
	}
	s := sourceText(string(b))
	other := &document{path: path, original: s, text: s}
	a.restoreBaseline(other)
	var saved draft
	if a.draftDir != "" && json.Unmarshal(readSmall(a.draftFile(other), 20<<20), &saved) == nil {
		return saved.Source, nil
	}
	return s, nil
}

func libraryText(root, rel string) (string, error) {
	if !filepath.IsLocal(filepath.FromSlash(rel)) || !strings.HasSuffix(rel, ".lean") {
		return "", errors.New("Invalid Lean source path.")
	}
	if root != "" {
		path, e := projectPath(root, rel)
		if e != nil {
			return "", e
		}
		b := readSmall(path, 4<<20)
		if b == nil {
			return "", errors.New("This file is missing from the installed mathlib source.")
		}
		return sourceText(string(b)), nil
	}
	path, e := bundledArchive()
	if e != nil {
		return "", e
	}
	z, e := zip.OpenReader(path)
	if e != nil {
		return "", e
	}
	defer z.Close()
	f, e := z.Open("mathlib/" + rel)
	if e != nil {
		return "", e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 4<<20))
	return sourceText(string(b)), e
}

// Resolve the project's dependency before consulting the release bundled with MIЯA.
func (a *app) mathlibSource(d *document) (rootPath, origin string, release, missing bool) {
	root := d.workspace
	if root == "" {
		root, _ = projectDir(d.path)
	}
	if isDirectory(filepath.Join(root, "Mathlib")) && fileExists(filepath.Join(root, "Mathlib.lean")) {
		return root, "Project mathlib checkout", false, false
	}
	a.mu.RLock()
	trusted := a.trustedID == d.id || root != "" && a.trustedRoot == root
	usingShared := a.preview != nil && filepath.Dir(a.preview.path) == a.libraryRoot()
	a.mu.RUnlock()
	var manifest struct {
		PackagesDir string
		Packages    []struct{ Name, Type, Dir, Rev, InputRev, SubDir string }
	}
	_ = json.Unmarshal(readSmall(filepath.Join(root, "lake-manifest.json"), 1<<20), &manifest)
	pkgs := manifest.PackagesDir
	if pkgs == "" {
		pkgs = ".lake/packages"
	}
	if !filepath.IsAbs(pkgs) {
		pkgs = filepath.Join(root, pkgs)
	}
	path := filepath.Join(pkgs, "mathlib")
	declared := false
	pinned := false
	var packaged packageLock
	_ = json.Unmarshal(bundledManifest, &packaged)
	label := "Project mathlib"
	for _, p := range manifest.Packages {
		if p.Name != "mathlib" {
			continue
		}
		declared = true
		for _, bundled := range packaged.Packages {
			if bundled.Name == "mathlib" {
				pinned = p.Type == "git" && p.Rev == bundled.Rev
				break
			}
		}
		if p.InputRev != "" {
			label += " " + p.InputRev
		}
		if len(p.Rev) >= 8 {
			label += " · " + p.Rev[:8]
		}
		if p.Type == "path" {
			path = p.Dir
			if !filepath.IsAbs(path) {
				path = filepath.Join(root, path)
			}
		} else if p.SubDir != "" {
			path = filepath.Join(path, p.SubDir)
		}
		break
	}
	var overrides struct{ Packages []struct{ Name, Dir string } }
	_ = json.Unmarshal(readSmall(filepath.Join(root, ".lake", "package-overrides.json"), 1<<20), &overrides)
	for _, p := range overrides.Packages {
		if p.Name == "mathlib" && p.Dir != "" {
			path = p.Dir
			if !filepath.IsAbs(path) {
				path = filepath.Join(root, path)
			}
			break
		}
	}
	if actual, e := filepath.EvalSymlinks(path); e == nil && fileExists(filepath.Join(actual, "Mathlib.lean")) {
		_, inside := relativeTo(root, actual)
		shared := filepath.Join(a.libraryRoot(), ".lake", "packages", "mathlib")
		if inside || trusted || filepath.Clean(shared) == filepath.Clean(actual) {
			return actual, label, pinned, false
		}
	}
	if usingShared || matchingMathlib(root) {
		shared := filepath.Join(a.libraryRoot(), ".lake", "packages", "mathlib")
		if fileExists(filepath.Join(shared, "Mathlib.lean")) {
			return shared, "Project mathlib v" + workedProof.Version, true, false
		}
	}
	return "", "Bundled mathlib v" + workedProof.Version, true, declared || hasMathlib(root)
}
func fileExists(path string) bool { s, e := os.Stat(path); return e == nil && s.Mode().IsRegular() }

// .ilean reference keys distinguish constants with the same short name and exclude local variables.
type refKey struct {
	M string `json:"m"`
	N string `json:"n"`
}
type indexRef struct {
	C refKey `json:"c"`
}
type indexEntry struct {
	Usages [][]json.RawMessage `json:"usages"`
}
type fileRefs struct {
	Module     string
	Decls      map[string][]int
	References map[string]json.RawMessage
}

func indexUses(data []byte, key refKey, hit useHit) ([]useHit, bool) {
	k, _ := json.Marshal(indexRef{key})
	// The map key itself is a serialized JSON string.
	var f fileRefs
	if json.Unmarshal(data, &f) != nil || f.References == nil {
		return nil, false
	}
	raw := f.References[string(k)]
	if raw == nil {
		return nil, true
	}
	var entry indexEntry
	if json.Unmarshal(raw, &entry) != nil {
		return nil, false
	}
	var rows []useHit
	for _, r := range entry.Usages {
		if len(r) < 4 {
			continue
		}
		var p [4]int
		ok := true
		for i := 0; i < 4; i++ {
			if json.Unmarshal(r[i], &p[i]) != nil || p[i] < 0 {
				ok = false
			}
		}
		if !ok {
			continue
		}
		h := hit
		h.Range = span{position{p[0], p[1]}, position{p[2], p[3]}}
		if len(r) > 4 {
			_ = json.Unmarshal(r[4], &h.Owner)
		}
		h.first, h.last = max(0, p[0]-5), p[2]+5
		if pos := f.Decls[h.Owner]; len(pos) >= 4 && pos[0] <= p[0] && p[2] <= pos[2] {
			h.first, h.last = pos[0], pos[2]
		}
		rows = append(rows, h)
	}
	return rows, true
}

func (a *app) examples(ctx context.Context, d *document, name string) (useResults, error) {
	c, e := loadCatalog()
	if e != nil {
		return useResults{}, e
	}
	i, ok := c.named[name]
	if !ok {
		return useResults{}, errors.New("Choose a theorem in the catalog.")
	}
	idx, e := loadExamples()
	if e != nil {
		return useResults{}, e
	}
	root, origin, release, missing := a.mathlibSource(d)
	out := useResults{Name: name, Origin: origin, Rows: []useHit{}}
	target := c.theorems[i]
	sameTarget := release
	if root != "" {
		text, err := libraryText(root, moduleFile(target.Module))
		sameTarget = release && err == nil && useHash(text) == idx.hashes[target.Module]
	}
	seen := map[string]bool{}
	if sameTarget {
		for _, site := range idx.sites[i] {
			if site.Owner < 0 || site.Owner >= len(c.theorems) {
				continue
			}
			owner := c.theorems[site.Owner]
			rel := moduleFile(owner.Module)
			text, err := libraryText(root, rel)
			if err != nil || useHash(text) != idx.hashes[owner.Module] {
				continue
			}
			out.Rows = append(out.Rows, useHit{File: rel, Owner: owner.Name, Range: span{position{site.Line, site.Col}, position{site.Line, site.End}}, root: root, hash: idx.hashes[owner.Module], first: owner.Start - 1, last: owner.End - 1})
			seen[owner.Name] = true
		}
	}
	if root != "" && (!sameTarget || len(out.Rows) < len(idx.sites[i])) {
		lib := filepath.Join(root, ".lake", "build", "lib", "lean")
		_ = filepath.WalkDir(lib, func(p string, entry fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil || entry.IsDir() || !strings.HasSuffix(p, ".ilean") {
				return nil
			}
			b := readSmall(p, 32<<20)
			if !bytes.Contains(b, []byte(name)) {
				return nil
			}
			rel, _ := filepath.Rel(lib, p)
			rel = filepath.ToSlash(strings.TrimSuffix(rel, ".ilean") + ".lean")
			src, err := libraryText(root, rel)
			if err != nil {
				return nil
			}
			if !freshIndex(filepath.Join(root, filepath.FromSlash(rel)), p) {
				return nil
			}
			hits, _ := indexUses(b, refKey{target.Module, name}, useHit{File: rel, root: root, hash: useHash(src)})
			for _, v := range hits {
				if v.Owner != "" && v.Owner != name && !seen[v.Owner] {
					out.Rows = append(out.Rows, v)
					seen[v.Owner] = true
					if len(out.Rows) >= 3 {
						return fs.SkipAll
					}
				}
			}
			return nil
		})
	}
	if len(out.Rows) == 0 {
		out.Note = "No indexed proof using this declaration was found in this version."
	}
	if missing {
		out.Note = strings.TrimSpace("Project mathlib sources are unavailable. Showing the bundled release. " + out.Note)
	}
	return out, ctx.Err()
}
func freshIndex(source, index string) bool {
	a, e := os.Stat(source)
	b, err := os.Stat(index)
	return e == nil && err == nil && !b.ModTime().Before(a.ModTime())
}
func (a *app) usesRequest(r *http.Request) (any, error) {
	var q useRequest
	if e := decode(r, &q); e != nil {
		return nil, e
	}
	if len(q.Source) > 4<<20 {
		return nil, errors.New("Draft too large.")
	}
	d, e := a.document(q.Doc)
	if e != nil {
		return nil, e
	}
	if r.URL.Path == "/api/uses/source" || r.URL.Path == "/api/uses/open" {
		a.mu.RLock()
		h, ok := a.useHits[q.ID]
		same := a.useDoc == d.id
		a.mu.RUnlock()
		if !ok || !same {
			return nil, errors.New("Reopen the usage search for this file.")
		}
		var text string
		if h.Project {
			text, e = a.projectText(d, filepath.Join(h.root, filepath.FromSlash(h.File)), q.Source)
		} else {
			text, e = libraryText(h.root, h.File)
		}
		if e != nil {
			return nil, e
		}
		if useHash(text) != h.hash {
			return nil, errors.New("This source changed. Refresh the usage search.")
		}
		if r.URL.Path == "/api/uses/open" && !h.Project {
			return a.openLibraryText(d, h.File, text)
		}
		lines := strings.Split(text, "\n")
		if h.Range.Start.Line < 0 || h.Range.End.Line >= len(lines) {
			return nil, errors.New("This location is no longer in the source.")
		}
		start := max(0, min(h.first, h.Range.Start.Line))
		end := min(len(lines)-1, max(h.last, h.Range.End.Line))
		return map[string]any{"first": start, "lines": lines[start : end+1]}, nil
	}
	var result useResults
	if r.URL.Path == "/api/uses/examples" {
		result, e = a.examples(r.Context(), d, q.Name)
	} else {
		result, e = a.projectUses(r.Context(), d, q)
	}
	if e != nil {
		return nil, e
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if r.Context().Err() != nil {
		return nil, r.Context().Err()
	}
	if a.doc != d {
		return nil, errors.New("The open file changed.")
	}
	a.useDoc = d.id
	a.useHits = map[string]useHit{}
	for i := range result.Rows {
		h := &result.Rows[i]
		h.ID = randomID()
		a.useHits[h.ID] = *h
	}
	return result, nil
}
