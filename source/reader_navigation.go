package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type readerPosition struct {
	Module string `json:"module"`
	Line   int    `json:"line"`
}

func readerRoot(d *document) string {
	if d.workspace != "" {
		return d.workspace
	}
	return d.path
}
func readerPrefPath(identity, kind string) (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir = filepath.Join(dir, "MIRA", "reading")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return filepath.Join(dir, digestSource(identity)+"-"+kind+".json"), nil
}
func readerPref(identity, kind string, value any, save bool) error {
	path, err := readerPrefPath(identity, kind)
	if err != nil {
		return err
	}
	if save {
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		return atomicPrivate(path, data)
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(data, value)
}
func (p *projectReader) identity(d *document) string {
	if p.edition != "" {
		return p.repo + "#" + p.edition
	}
	if p.repo != "" {
		return p.repo
	}
	return filepath.Clean(readerRoot(d))
}

// One file per star lets multiple windows modify different modules independently.
func (p *projectReader) starredModules(d *document) ([]string, error) {
	dir, err := readerPrefPath(p.identity(d), "stars")
	if err != nil {
		return nil, err
	}
	dir = strings.TrimSuffix(dir, ".json")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	stars := []string{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".star") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if name := string(data); p.modules[name] != nil {
			stars = append(stars, name)
		}
	}
	return stars, nil
}

func (p *projectReader) setStar(d *document, module string, starred bool) error {
	if p.modules[module] == nil {
		return errors.New("This file is outside the project.")
	}
	path, err := readerPrefPath(p.identity(d), "stars")
	if err != nil {
		return err
	}
	dir := strings.TrimSuffix(path, ".json")
	filename := filepath.Join(dir, digestSource(module)+".star")
	if !starred {
		err := os.Remove(filename)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	return atomicPrivate(filename, []byte(module))
}

type graphDetail struct {
	Groups       []string
	Links        []atlasLink
	Expanded     string // Kept for single-directory clients.
	ExpandedDirs []string
}

func (p *projectReader) refineGraph(ctx context.Context, dirs []string) (graphDetail, error) {
	names := append([]string{}, p.baseGroups...)
	byDir := map[string]map[string]int{}
	expanded := []string{}
	for _, dir := range dirs {
		if _, ok := byDir[dir]; !ok {
			byDir[dir] = map[string]int{}
			expanded = append(expanded, dir)
		}
	}
	// Parent names sort before their descendants so nested expansions can be validated.
	sort.Strings(expanded)
	if len(expanded) > 0 {
		for module := range p.modules {
			if err := ctx.Err(); err != nil {
				return graphDetail{}, err
			}
			// A directory expands into its immediate Lean files and subdirectories.
			for child := module; child != ""; {
				parent := parentDir(child)
				if counts, ok := byDir[parent]; ok {
					counts[child]++
				}
				child = parent
			}
		}
	}
	for _, dir := range expanded {
		if !containsGroup(names, dir) {
			return graphDetail{}, errors.New("Choose a displayed directory.")
		}
		counts := byDir[dir]
		children := make([]string, 0, len(counts))
		for n := range counts {
			children = append(children, n)
		}
		sort.Slice(children, func(i, j int) bool {
			a, b := children[i], children[j]
			if counts[a] == counts[b] {
				return a < b
			}
			return counts[a] > counts[b]
		})
		for _, n := range children[:min(32, len(children))] {
			if !containsGroup(names, n) {
				names = append(names, n)
			}
		}
	}
	ids := map[string]int{}
	for i, n := range names {
		ids[n] = i
	}
	assignment := make(map[string]int, len(p.modules))
	for n := range p.modules {
		assignment[n] = graphGroup(n, ids)
	}
	counts := map[[2]int]int{}
	for n, m := range p.modules {
		if err := ctx.Err(); err != nil {
			return graphDetail{}, err
		}
		from := assignment[n]
		if from < 0 {
			continue
		}
		for _, imp := range m.Imports {
			if to, ok := assignment[imp]; ok && to >= 0 && from != to {
				counts[[2]int{from, to}]++
			}
		}
	}
	links := make([]atlasLink, 0, len(counts))
	for pair, c := range counts {
		links = append(links, atlasLink{pair[0], pair[1], c})
	}
	sort.Slice(links, func(i, j int) bool {
		a, b := links[i], links[j]
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		if a.From != b.From {
			return a.From < b.From
		}
		return a.To < b.To
	})
	p.graphGroups = ids
	detail := graphDetail{Groups: names, Links: links, ExpandedDirs: expanded}
	if len(expanded) == 1 {
		detail.Expanded = expanded[0]
	}
	return detail, nil
}
func containsGroup(names []string, key string) bool {
	for _, n := range names {
		if n == key {
			return true
		}
	}
	return false
}

type treeFile struct {
	Path string
	Size int
}

func (a *app) readerTree(ctx context.Context, repo, rev string) ([]treeFile, error) {
	key := digestSource(repo, rev) + ".json"
	cache := a.readingCache()
	var files []treeFile
	if b := cache.get("trees", key, 40<<20); b != nil && json.Unmarshal(b, &files) == nil && len(files) > 0 {
		return files, nil
	}
	url := "https://api.github.com/repos/" + strings.TrimPrefix(repo, "https://github.com/") + "/git/trees/" + rev + "?recursive=1"
	b, err := fetchBounded(ctx, url, 40<<20)
	if err != nil {
		return nil, err
	}
	var tree struct {
		Truncated bool
		Tree      []struct {
			Path, Type, Mode string
			Size             int
		}
	}
	if err = json.Unmarshal(b, &tree); err != nil {
		return nil, err
	}
	if tree.Truncated {
		return nil, errors.New("GitHub returned an incomplete file tree. Open a local checkout to browse every file.")
	}
	files = nil
	for _, f := range tree.Tree {
		if f.Type == "blob" && f.Mode != "120000" && strings.HasSuffix(f.Path, ".lean") && filepath.Base(f.Path) != "lakefile.lean" {
			files = append(files, treeFile{f.Path, f.Size})
		}
	}
	if len(files) > 0 {
		if raw, err := json.Marshal(files); err == nil {
			_ = cache.put(ctx, "trees", key, raw)
		}
	}
	return files, nil
}
