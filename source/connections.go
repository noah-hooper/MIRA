package main

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"

	"strings"
	"time"
)

//go:embed semantic/Connections.lean
var connectionsReader []byte

type mapNode struct {
	Name, Module, Kind, Path, Statement, State string
	Line                                       int
	Areas                                      []string
}
type mapEdge struct{ From, To, Reason string }
type mapData struct {
	Large                        bool
	Nodes                        map[string]mapNode
	Edges                        []mapEdge
	Sites                        map[string]int `json:",omitempty"`
	Title, Note, Focus, Revision string
	Analyzable                   bool
	seen                         map[mapEdge]bool
}
type mapQuery struct {
	Doc, Source, Name, Repository, Revision, Module, File, Action string
	Line                                                          int
}
type leanMapRef struct{ Name, Module, Kind string }
type leanMapRow struct {
	Name, Kind, Statement, State string
	Line                         int
	TypeRefs, BodyRefs           []leanMapRef
}

// Formal Conjectures explicitly tags its open research statements with this attribute.
var openConjectureAttribute = regexp.MustCompile(`(?:@\[|,)\s*category\s+research\s+open(?:\s*[,\]])`)

func mapKind(kind string, lines []string, line int) string {
	if kind != "theorem" && kind != "lemma" || line < 1 || line > len(lines) {
		return kind
	}
	start := line - 1
	for start > 0 && strings.HasPrefix(strings.TrimSpace(lines[start-1]), "@[") {
		start--
	}
	header := strings.Join(lines[start:line], " ")
	if i := strings.Index(header, "--"); i >= 0 {
		header = header[:i]
	}
	if i := strings.Index(header, ":="); i >= 0 {
		header = header[:i]
	}
	if openConjectureAttribute.MatchString(header) {
		return "conjecture"
	}
	return kind
}
func newMap(title string) *mapData {
	return &mapData{Title: title, Nodes: map[string]mapNode{}, seen: map[mapEdge]bool{}}
}
func mapKey(mod, name string) string { return mod + "::" + name }
func (g *mapData) node(n mapNode) string {
	key := mapKey(n.Module, n.Name)
	old, ok := g.Nodes[key]
	if ok && (n.Path == "" && old.Path != "" || n.Statement == "" && old.Statement != "") {
		return key
	}
	if n.Areas == nil {
		n.Areas = (moduleSubjectMask(n.Module) | subjectMask(n.Name+" "+n.Statement)).ids()
	}
	g.Nodes[key] = n
	return key
}
func (g *mapData) edge(from, to, reason string) {
	e := mapEdge{from, to, reason}
	if from != to && !g.seen[e] {
		g.Edges = append(g.Edges, e)
		g.seen[e] = true
	}
}
func (g *mapData) site(from, to string, line int) {
	if line < 1 {
		return
	}
	if g.Sites == nil {
		g.Sites = map[string]int{}
	}
	key := from + "\n" + to
	if prev := g.Sites[key]; prev == 0 || line < prev {
		g.Sites[key] = line
	}
}
func (g *mapData) module(mod, path string) string {
	return g.node(mapNode{Module: mod, Path: path, Kind: "module", Line: 1})
}

func scanMapFile(ctx context.Context, f useFile) ([]leanMapRow, error) {
	tmp, err := os.MkdirTemp("", "mira-connections-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	helper := filepath.Join(tmp, "Connections.lean")
	if err = os.WriteFile(helper, connectionsReader, 0600); err != nil {
		return nil, err
	}
	root, lake := projectDir(f.path)
	marker := "MIRA_" + randomID()
	args := []string{"-j2", "--run", helper, f.path, f.module, marker}
	name := "lean"
	if lake {
		name = "lake"
		args = append([]string{"env", "lean"}, args...)
	}
	cmd, err := toolCommand(ctx, root, name, args...)
	if err != nil {
		return nil, err
	}
	configureBuildCancel(cmd)
	cmd.WaitDelay = 2 * time.Second
	cmd.Stdin = strings.NewReader(f.text)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	var rows []leanMapRow
	scan := bufio.NewScanner(out)
	scan.Buffer(make([]byte, 8192), 32<<20)
	for scan.Scan() {
		if b, ok := strings.CutPrefix(scan.Text(), marker); ok {
			_ = json.Unmarshal([]byte(b), &rows)
		}
	}
	if scan.Err() != nil {
		_ = cmd.Process.Kill()
	}
	err = cmd.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil || rows == nil {
		return nil, errors.New("Lean could not analyze this file with its current imports. Check the file or prepare its project.")
	}
	return rows, nil
}

type mapCacheFile struct {
	Signature string
	Rows      []leanMapRow
}

func (a *app) localMap(ctx context.Context, d *document, q mapQuery) (*mapData, error) {
	a.mu.RLock()
	workspace := d.workspace
	if workspace == "" && a.doc == d {
		workspace = a.projectRoot
	}
	a.mu.RUnlock()
	input := &document{path: d.path, workspace: workspace}
	root, files, skipped, err := a.projectSources(ctx, input, q.Source, q.Module)
	if err != nil {
		return nil, err
	}
	g := newMap(filepath.Base(root))
	a.mu.RLock()
	g.Analyzable = a.trustedID == d.id || workspace != "" && a.trustedRoot == workspace
	a.mu.RUnlock()
	if (q.Action == "analyze" || q.Action == "analyze-file") && !g.Analyzable {
		return nil, errors.New("Check a file with Lean in this project to allow local analysis.")
	}
	hashes := []string{"map-v2", root, toolchainFor(root), string(readSmall(filepath.Join(root, "lake-manifest.json"), 4<<20)), string(readSmall(filepath.Join(root, "lakefile.toml"), 2<<20)), string(readSmall(filepath.Join(root, "lakefile.lean"), 2<<20))}
	for _, f := range files {
		h := f.mapHash
		if !f.summaryOnly {
			h = useHash(f.text)
		}
		hashes = append(hashes, f.rel, h, f.builtAt.String())
	}
	signature := digestSource(hashes...)
	g.Revision = signature
	cached := 0
	partial := skipped
	failed := 0
	firstIssue := ""
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		mod := g.module(f.module, f.rel)
		imports := f.mapImports
		if !f.summaryOnly {
			imports = importNames(f.text)
		} else {
			g.Large = true
		}
		for _, name := range imports {
			g.edge(mod, g.module(name, ""), "Module import")
		}
		table := indexContents(f.rel, f.text)
		lines := strings.Split(f.text, "\n")
		for _, r := range table {
			if r.Name != "" {
				key := g.node(mapNode{Name: r.Name, Module: f.module, Kind: mapKind(r.Kind, lines, r.Line), Path: f.rel, Line: r.Line, Statement: r.Title, Areas: r.subjects.ids()})
				if f.path == d.path && r.Line <= q.Line {
					g.Focus = key
				}
			}
		}
		dest := filepath.Join(a.repoDir(), "maps", digestSource(root, f.rel)+".json")
		var entry mapCacheFile
		if raw := readSmall(dest, 32<<20); raw != nil {
			_ = json.Unmarshal(raw, &entry)
		}
		usable := entry.Signature == signature && entry.Rows != nil
		if !usable && (q.Action == "analyze" || q.Action == "analyze-file" && f.path == d.path) {
			if !f.dependenciesReady {
				failed++
				if firstIssue == "" {
					firstIssue = f.rel + " has unbuilt or changed project imports."
				}
			} else {
				if f.summaryOnly {
					var e error
					f.text, e = a.projectText(input, f.path, q.Source)
					if e != nil || useHash(f.text) != f.mapHash {
						failed++
						continue
					}
				}
				rows, e := scanMapFile(ctx, f)
				if e != nil {
					failed++
					if firstIssue == "" {
						firstIssue = f.rel + ": " + e.Error()
					}
				} else {
					usable = true
					entry = mapCacheFile{signature, rows}
					if b, e := json.Marshal(entry); e == nil && len(b) <= 32<<20 && os.MkdirAll(filepath.Dir(dest), 0700) == nil {
						_ = atomicPrivate(dest, b)
					}
				}
			}
		}
		if usable {
			cached++
			for _, r := range entry.Rows {
				if f.summaryOnly {
					for _, ref := range r.TypeRefs {
						g.edge(mod, g.module(ref.Module, ""), "Used in statement")
					}
					for _, ref := range r.BodyRefs {
						g.edge(mod, g.module(ref.Module, ""), "Used in proof or definition")
					}
					continue
				}
				from := mapKey(f.module, r.Name)
				n, ok := g.Nodes[from]
				if !ok {
					n = mapNode{Module: f.module, Name: r.Name, Kind: r.Kind, Path: f.rel, Line: r.Line}
				}
				n.Statement = r.Statement
				n.State = r.State
				g.node(n)
				add := func(refs []leanMapRef, why string) {
					for _, ref := range refs {
						target := mapKey(ref.Module, ref.Name)
						if _, ok := g.Nodes[target]; !ok {
							g.node(mapNode{Name: ref.Name, Module: ref.Module, Kind: ref.Kind})
						}
						g.edge(from, target, why)
					}
				}
				add(r.TypeRefs, "Used in statement")
				reason := "Used in definition"
				if r.Kind == "theorem" {
					reason = "Used in proof"
				}
				add(r.BodyRefs, reason)
			}
		} else if !f.summaryOnly && f.index != "" {
			var refs fileRefs
			if json.Unmarshal(readSmall(f.index, 32<<20), &refs) != nil {
				partial++
				continue
			}
			for raw, v := range refs.References {
				var to indexRef
				var uses indexEntry
				if json.Unmarshal([]byte(raw), &to) != nil || to.C.N == "" || json.Unmarshal(v, &uses) != nil {
					continue
				}
				for _, u := range uses.Usages {
					if len(u) < 5 {
						continue
					}
					var owner string
					if json.Unmarshal(u[4], &owner) != nil {
						continue
					}
					from := mapKey(f.module, owner)
					if _, ok := g.Nodes[from]; !ok {
						continue
					}
					target := mapKey(to.C.M, to.C.N)
					if _, ok := g.Nodes[target]; !ok {
						g.node(mapNode{Name: to.C.N, Module: to.C.M, Kind: "declaration"})
					}
					g.edge(from, target, "Lean source reference")
					var line int
					if json.Unmarshal(u[0], &line) == nil && line >= 0 {
						g.site(from, target, line+1)
					}
				}
			}
		} else {
			partial++
		}
	}
	if k := mapKey(q.Module, q.Name); q.Name != "" && g.Nodes[k].Name != "" {
		g.Focus = k
	}
	if g.Focus == "" {
		for _, f := range files {
			if f.path == d.path {
				g.Focus = mapKey(f.module, "")
				break
			}
		}
	}
	g.Note = fmt.Sprintf("%d project files · %d analyzed in Lean", len(files), cached)
	if partial > 0 {
		g.Note += fmt.Sprintf(" · %d without a current reference index", partial)
	}
	if failed > 0 {
		g.Note += fmt.Sprintf(" · %d could not be analyzed. %s", failed, firstIssue)
	}
	return g, ctx.Err()
}
func (a *app) indexedMap(q mapQuery) (*mapData, error) {
	g := newMap(strings.TrimPrefix(q.Repository, "https://github.com/"))
	g.Large = true
	g.Revision = q.Revision
	if repositoryKey(q.Repository) == mathlibRepo && (q.Revision == "" || q.Revision == workedProof.Commit) {
		c, err := loadCatalog()
		if err != nil {
			return nil, err
		}
		idx, err := loadExamples()
		if err != nil {
			return nil, err
		}
		g.Revision = workedProof.Commit
		selected, has := c.named[q.Name]
		module := q.Module
		if module == "" && has {
			module = c.theorems[selected].Module
		}
		add := func(t catalogTheorem) string {
			return g.node(mapNode{Name: t.Name, Module: t.Module, Kind: "theorem / lemma", Path: moduleFile(t.Module), Line: t.Line, Statement: t.Summary})
		}
		for m := range c.modules {
			g.module(m, moduleFile(m))
		}
		for _, t := range c.theorems {
			if t.Module == module {
				add(t)
			}
		}
		for target, sites := range idx.sites {
			t := c.theorems[target]
			for _, site := range sites {
				o := c.theorems[site.Owner]
				g.edge(mapKey(o.Module, ""), mapKey(t.Module, ""), "Indexed Lean references")
				if has && (target == selected || site.Owner == selected) {
					from, to := add(o), add(t)
					g.edge(from, to, "Lean source reference")
					g.site(from, to, site.Line)
				}
			}
		}
		if has {
			g.Focus = mapKey(c.theorems[selected].Module, q.Name)
		}
		g.Note = "Bundled mathlib edition · sampled Lean references (up to three use sites per theorem)."
		return g, nil
	}
	s, e := a.shardAt(q.Repository, q.Revision)
	if e != nil {
		return nil, e
	}
	module := q.Module
	if module == "" {
		for _, r := range s.Rows {
			if r.Name == q.Name && (q.File == "" || r.File == q.File) {
				module = r.Module
				break
			}
		}
	}
	for _, r := range s.Rows {
		g.module(r.Module, r.File)
		if r.Module == module {
			key := g.node(mapNode{Name: r.Name, Module: r.Module, Path: r.File, Line: r.Line, Kind: "indexed declaration", Statement: r.Summary})
			if r.Name == q.Name {
				g.Focus = key
			}
		}
	}
	g.Note = "Catalog view · modules and declarations at the saved revision. Open the project for Lean dependency analysis."
	return g, nil
}
func (a *app) connections(r *http.Request) (any, error) {
	var q mapQuery
	if e := decode(r, &q); e != nil {
		return nil, e
	}
	d, e := a.document(q.Doc)
	if e != nil {
		return nil, e
	}
	if q.Repository != "" {
		if q.Action == "open-project" {
			return a.openMapProject(r.Context(), d, q)
		}
		return a.indexedMap(q)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Minute)
	defer cancel()
	a.mapOnce.Do(func() { a.mapSlot = make(chan struct{}, 1) })
	select {
	case a.mapSlot <- struct{}{}:
		defer func() { <-a.mapSlot }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return a.localMap(ctx, d, q)
}
func (a *app) openMapProject(ctx context.Context, d *document, q mapQuery) (any, error) {
	link, ok := repositoryLink(q.Repository)
	if !ok {
		return nil, errors.New("Choose an indexed repository.")
	}
	if q.Repository == mathlibRepo && q.Revision == workedProof.Commit {
		c, e := loadCatalog()
		if e != nil {
			return nil, e
		}
		t, ok := c.namedTheorem(q.Name)
		if ok {
			return a.openCatalogTheorem(d, t)
		}
		module := strings.TrimSuffix(strings.ReplaceAll(q.File, "/", "."), ".lean")
		if !c.modules[module] || q.File != moduleFile(module) {
			return nil, errors.New("Choose a module from this mathlib edition.")
		}
		body, err := libraryText("", q.File)
		if err != nil {
			return nil, err
		}
		return a.openLibraryText(d, q.File, body)
	}
	s, e := a.shardAt(q.Repository, q.Revision)
	if e != nil {
		return nil, e
	}
	address, _, e := repoDownload(ctx, link, s.Revision)
	if e != nil {
		return nil, e
	}
	pristine := filepath.Join(filepath.Dir(a.draftDir), "CatalogSources", digestSource(link.URL, s.Revision)[:24], filepath.Base(link.Label))
	if e = fetchSourceArchive(ctx, address, pristine, "repo", link.Label); e != nil {
		return nil, e
	}
	work := filepath.Join(filepath.Dir(a.draftDir), "ProofSources", digestSource(link.URL, s.Revision)[:24], filepath.Base(link.Label))
	if e = workingCopy(pristine, work); e != nil {
		return nil, e
	}
	if e = a.rememberCitation(citationOrigin{Root: work, Original: pristine, Repository: link.URL, Landing: link.URL, Revision: s.Revision}); e != nil {
		return nil, e
	}
	places, e := discoverPlaces(work, "")
	if e != nil {
		return nil, e
	}
	if q.File != "" {
		for _, row := range s.Rows {
			if row.File == q.File {
				p, err := projectPath(work, q.File)
				if err != nil {
					return nil, err
				}
				n, err := loadDocument(p, false)
				if err != nil {
					return nil, err
				}
				n.workspace = work
				for _, v := range places {
					if v.Type == "project" && strings.HasPrefix(p, v.local+string(os.PathSeparator)) && len(v.local) >= len(n.workspace) {
						n.workspace = v.local
					}
				}
				return a.replaceDocument(d, n)
			}
		}
	}
	if places[0].Type == "project" {
		return a.openFolder(places[0].local, d)
	}
	n, e := loadDocument(places[0].local, false)
	if e != nil {
		return nil, e
	}
	n.workspace = work
	return a.replaceDocument(d, n)
}
