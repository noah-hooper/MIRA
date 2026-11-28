package main

import (
	"archive/zip"
	"bufio"
	"compress/gzip"
	"context"
	"embed"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

//go:embed offline/riemann-reader/*.gz
var riemannIndex embed.FS

const rhRepository = "https://github.com/1337isnot1337/riemann-hypothesis-solved"
const rhRevision = "6193bb5ef61846c045c70c51ee05824f910d50cc"
const rhMathlib = "0df444a360eaa60ab8c11dca51a86af692955474"
const rhRoot = "extracted/lean/src/"

type readerModule struct {
	Lines, Declarations, Topics int
	Name, File                  string
	Size                        int
	Tags                        subjects
	Imports                     []string
	Hints                       string
	Known                       bool
}
type readerHit struct {
	Module, Name string
	Line         int
}
type projectReader struct {
	edition                                        string
	walkthrough                                    *proofWalk
	mainResults                                    []readerResult
	baseGroups                                     []string
	graphGroups                                    map[string]int
	readingKey                                     string
	mathlibRevision                                string
	id, title, repo, rev, root, active, entry, doc string
	modules                                        map[string]*readerModule
	byName                                         map[string][]readerHit
}
type readerQuery struct {
	Names                                                                                                           []string
	Edition                                                                                                         string
	WalkRoot, WalkPage                                                                                              int
	Dirs                                                                                                            []string
	PreferInstalled                                                                                                 bool
	Starred                                                                                                         bool
	Action, ID, Doc, Source, Preview, Repository, Revision, Module, File, Name, Dir, Area, Second, Search, From, To string
	Title                                                                                                           string
	Offset                                                                                                          int
}

func readerLeaf(s string) string { parts := strings.Split(s, "."); return parts[len(parts)-1] }
func (p *projectReader) add(m *readerModule) {
	if p.modules[m.Name] != nil {
		return
	}
	m.Tags |= moduleSubjectMask(m.Name)
	p.modules[m.Name] = m
}
func (p *projectReader) addHit(h readerHit) {
	k := readerLeaf(h.Name)
	p.byName[k] = append(p.byName[k], h)
}
func (p *projectReader) classify() {
	cache := map[string]subjects{}
	for _, m := range p.modules {
		m.Tags |= subjectMask(m.Hints)
		for _, dep := range m.Imports {
			tags, ok := cache[dep]
			if !ok {
				tags = moduleSubjectMask(dep)
				cache[dep] = tags
			}
			m.Tags |= tags
		}
	}
}
func scanRH(name string, visit func([]string) error) error {
	f, e := riemannIndex.Open("offline/riemann-reader/" + name + ".gz")
	if e != nil {
		return e
	}
	defer f.Close()
	gz, e := gzip.NewReader(f)
	if e != nil {
		return e
	}
	defer gz.Close()
	sc := bufio.NewScanner(gz)
	sc.Buffer(make([]byte, 8192), 4<<20)
	for sc.Scan() {
		if e = visit(strings.Split(sc.Text(), "\t")); e != nil {
			return e
		}
	}
	return sc.Err()
}
func (p *projectReader) addSource(name, file, body string) {
	m := &readerModule{Name: name, File: file, Size: len(body), Imports: importNames(body), Known: true}
	entries := indexContents(file, body)
	decls := 0
	for _, e := range entries {
		if e.Name != "" {
			decls++
		}
	}
	sourceFacts(m, body, decls)
	m.Tags = entries[0].subjects
	for _, r := range entries {
		if r.Name != "" {
			p.addHit(readerHit{name, r.Name, r.Line})
		}
	}
	p.noteMainResults(name, entries)
	p.add(m)
}
func (a *app) newReader(ctx context.Context, d *document, q readerQuery) (*projectReader, error) {
	p := &projectReader{id: randomID(), doc: d.id, repo: strings.TrimSuffix(q.Repository, "/"), rev: q.Revision, modules: map[string]*readerModule{}, byName: map[string][]readerHit{}, entry: q.Module}
	if p.repo != "" && p.rev != "" && !catalogRevision.MatchString(p.rev) {
		return nil, errors.New("Invalid repository revision.")
	}
	if q.PreferInstalled && p.repo != "" && p.repo != rhRepository && p.repo != shortGRHRepo {
		a.initRepos()
		if ed := a.installedEdition(repositoryKey(p.repo)); ed.Revision != "" {
			p.rev = ed.Revision
		}
	}
	var err error
	switch {
	case p.repo == shortGRHRepo && (p.rev == "" || p.rev == shortGRHRev):
		err = loadShortEdition(p, q)
	case p.repo == rhRepository && (p.rev == "" || p.rev == rhRevision):
		p.mathlibRevision = rhMathlib
		p.title = "Riemann Hypothesis · Original edition"
		p.addHit(readerHit{"Mathlib.NumberTheory.LSeries.RiemannZeta", "RiemannHypothesis", 185})
		p.rev = rhRevision
		if p.entry == "" {
			p.entry = "Main"
		}
		err = scanRH("modules", func(f []string) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if len(f) != 7 {
				return errors.New("Incomplete module index.")
			}
			n, e := strconv.Atoi(f[1])
			if e != nil {
				return e
			}
			lines, e1 := strconv.Atoi(f[4])
			decls, e2 := strconv.Atoi(f[5])
			topics, e3 := strconv.Atoi(f[6])
			if e1 != nil || e2 != nil || e3 != nil {
				return errors.New("Invalid module facts.")
			}
			p.add(&readerModule{Lines: lines, Declarations: decls, Topics: topics, Name: f[0], File: rhRoot + moduleFile(f[0]), Size: n, Imports: strings.Fields(f[2]), Hints: f[3], Known: true})
			return nil
		})
	case p.repo == mathlibRepo && (p.rev == "" || p.rev == workedProof.Commit):
		p.title = "Mathlib"
		p.rev = workedProof.Commit
		archive, e := bundledArchive()
		if e != nil {
			return nil, e
		}
		z, e := zip.OpenReader(archive)
		if e != nil {
			return nil, e
		}
		defer z.Close()
		c, e := loadCatalog()
		if e != nil {
			return nil, e
		}
		for _, f := range z.File {
			rel, ok := strings.CutPrefix(f.Name, "mathlib/")
			if !ok || !strings.HasSuffix(rel, ".lean") {
				continue
			}
			mod := sourceModule(rel)
			if !c.modules[mod] {
				continue
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			rc, e := f.Open()
			if e != nil {
				return nil, e
			}
			// Imports form the header. Longer headers are resolved when a reader opens that file.
			b, e := io.ReadAll(io.LimitReader(rc, 64<<10))
			rc.Close()
			if e != nil {
				return nil, e
			}
			p.add(&readerModule{Lines: -1, Name: mod, File: rel, Size: int(f.UncompressedSize64), Imports: importNames(string(b)), Known: len(b) < 64<<10 || strings.Contains(string(b), "\nnamespace ")})
		}
		for _, t := range c.theorems {
			p.addHit(readerHit{t.Module, t.Name, t.Line})
			if m := p.modules[t.Module]; m != nil {
				m.Declarations++
				m.Tags |= t.subjects
			}
		}
	case p.repo != "":
		link, ok := repositoryLink(p.repo)
		if !ok {
			return nil, errors.New("Choose a public Lean repository.")
		}
		p.repo = link.URL
		p.title = link.Label
		shard, shardErr := a.shardAt(p.repo, p.rev)
		if shardErr == nil {
			s := shard
			p.rev = s.Revision
			for _, r := range s.Rows {
				p.add(&readerModule{Name: r.Module, File: r.File, Size: -1, Lines: -1})
				p.modules[r.Module].Declarations++
				p.modules[r.Module].Tags |= r.fields
				p.addHit(readerHit{r.Module, r.Name, r.Line})
			}
		}
		if strings.HasPrefix(p.repo, "https://github.com/") {
			if p.rev == "" {
				_, rev, err := repoDownload(ctx, link, "")
				if err != nil {
					return nil, err
				}
				p.rev = rev
			}
			// Declaration indexes omit files containing only imports or definitions.
			// Merge the revision's file tree so the walkthrough can visit those too.
			files, treeErr := a.readerTree(ctx, p.repo, p.rev)
			if treeErr != nil && len(p.modules) == 0 {
				return nil, treeErr
			}
			for _, f := range files {
				name := sourceModule(f.Path)
				if m := p.modules[name]; m != nil {
					m.Size = f.Size
					continue
				}
				p.add(&readerModule{Name: name, File: f.Path, Size: f.Size, Lines: -1, Declarations: -1})
			}
		} else if shardErr != nil {
			return nil, errors.New("Open a local copy or index this repository to read its modules.")
		}
	default:
		p.root = d.workspace
		if p.root == "" {
			p.root = filepath.Dir(d.path)
		}
		p.title = filepath.Base(p.root)
		p.active = q.Source
		if d.originalSample {
			p.active = d.text
		}
		for _, pin := range readDependencyManifest(filepath.Join(p.root, "lake-manifest.json")).Packages {
			if repositoryKey(pin.URL) == mathlibRepo && catalogRevision.MatchString(pin.Rev) {
				p.mathlibRevision = pin.Rev
			}
		}
		roots := sourceRoots(p.root)
		add := func(file string) error {
			mod, _ := moduleFor(file, roots)
			rel, e := filepath.Rel(p.root, file)
			if e != nil {
				return e
			}
			body, e := a.projectText(d, file, p.active)
			if e != nil {
				return e
			}
			if file == d.path && p.entry == "" {
				p.entry = mod
			}
			p.addSource(mod, filepath.ToSlash(rel), body)
			return nil
		}
		if d.workspace == "" {
			err = add(d.path)
		} else {
			err = filepath.WalkDir(p.root, func(path string, f fs.DirEntry, e error) error {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if e != nil {
					return e
				}
				if f.IsDir() {
					if path != p.root && (strings.HasPrefix(f.Name(), ".") || f.Name() == "node_modules" || f.Name() == "build" || f.Name() == "lake-packages") {
						return filepath.SkipDir
					}
					return nil
				}
				if f.Type().IsRegular() && strings.HasSuffix(f.Name(), ".lean") && f.Name() != "lakefile.lean" {
					return add(path)
				}
				return nil
			})
		}
	}
	if err != nil {
		return nil, err
	}
	if len(p.modules) == 0 {
		return nil, errors.New("This project contains no indexed Lean source files.")
	}
	p.classify()
	if p.modules[p.entry] == nil {
		p.entry = "Main"
		if p.modules[p.entry] == nil {
			p.entry = ""
			for n := range p.modules {
				if p.entry == "" || len(n) < len(p.entry) || len(n) == len(p.entry) && n < p.entry {
					p.entry = n
				}
			}
		}
	}
	return p, nil
}
func (p *projectReader) target(name string) string {
	if p.modules[name] != nil {
		return name
	}
	// Repository trees may have a Lake source root such as src/ inside a project.
	suffix := "." + name
	match := ""
	for n := range p.modules {
		if strings.HasSuffix(n, suffix) {
			if match != "" {
				return ""
			}
			match = n
		}
	}
	return match
}
func (a *app) readerSource(ctx context.Context, d *document, p *projectReader, m *readerModule) (string, error) {
	if p.repo == shortGRHRepo && p.rev == shortGRHRev {
		return readableText(m.File)
	}
	if p.repo == "" {
		if d.workspace == "" {
			return p.active, nil
		}
		path, e := projectPath(p.root, m.File)
		if e != nil {
			return "", e
		}
		return a.projectText(d, path, p.active)
	}
	if p.repo == mathlibRepo && p.rev == workedProof.Commit {
		return libraryText("", m.File)
	}
	return a.readerPinnedSource(ctx, p.repo, p.rev, m.File)
}
func (a *app) readerPinnedSource(ctx context.Context, repo, revision, file string) (string, error) {
	key := digestSource(repo, revision, file)
	cache := a.readingCache()
	if b := cache.get("sources", key, 4<<20); b != nil {
		return sourceText(string(b)), nil
	}
	b, e := pinnedRaw(ctx, repo, revision, file)
	if e != nil {
		return "", e
	}
	_ = cache.put(ctx, "sources", key, b)
	return sourceText(string(b)), nil
}

type atlasTile struct {
	Name, Module string
	Count, Size  int
}
type atlasEdge struct {
	From, To string
	Count    int
}

func groupAt(name, dir string) (string, bool) {
	rest := name
	if dir != "" {
		var ok bool
		rest, ok = strings.CutPrefix(name, dir+".")
		if !ok {
			return "", false
		}
	}
	part, _, _ := strings.Cut(rest, ".")
	if dir != "" {
		part = dir + "." + part
	}
	return part, true
}
func (p *projectReader) view(ctx context.Context, q readerQuery) (any, error) {
	tags := map[subjects]int{}
	tiles := map[string]*atlasTile{}
	groups := map[string]string{}
	matched, known := 0, 0
	a, b := subjectIDs[q.Area], subjectIDs[q.Second]
	search := strings.ToLower(strings.TrimSpace(q.Search))
	results := []string{}
	allMatches := 0
	for name, m := range p.modules {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if m.Known {
			known++
		}
		g, ok := groupAt(name, q.Dir)
		if !ok {
			continue
		}
		tags[m.Tags]++
		if !m.Tags.matches(a) || !m.Tags.matches(b) {
			continue
		}
		if search != "" && !strings.Contains(strings.ToLower(name), search) {
			continue
		}
		if search != "" {
			allMatches++
			results = append(results, name)
		}
		groups[name] = g
		matched++
		tile := tiles[g]
		if tile == nil {
			tile = &atlasTile{Name: g}
			tiles[g] = tile
		}
		tile.Count++
		tile.Size += max(1, m.Size)
		if g == name {
			tile.Module = name
		}
	}
	sort.Strings(results)
	if len(results) > 80 {
		results = results[:80]
	}
	var entries []atlasTile
	for _, v := range tiles {
		entries = append(entries, *v)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Size != entries[j].Size {
			return entries[i].Size > entries[j].Size
		}
		return entries[i].Name < entries[j].Name
	})
	totals := map[string]int{}
	for mask, n := range tags {
		for _, id := range mask.ids() {
			totals[id] += n
		}
	}
	var edges []atlasEdge
	var samples []readerHit
	sampleCount := 0
	if q.Action == "directories" {
		counts := map[[2]string]int{}
		for from, g := range groups {
			for _, to := range p.modules[from].Imports {
				h, ok := groups[to]
				if !ok || h == g {
					continue
				}
				counts[[2]string{g, h}]++
				if g == q.From && h == q.To {
					samples = append(samples, readerHit{from, to, 1})
					sampleCount++
				}
			}
		}
		for pair, count := range counts {
			edges = append(edges, atlasEdge{pair[0], pair[1], count})
		}
		sort.Slice(edges, func(i, j int) bool {
			a, b := edges[i], edges[j]
			if a.Count != b.Count {
				return a.Count > b.Count
			}
			if a.From != b.From {
				return a.From < b.From
			}
			return a.To < b.To
		})
		sort.Slice(samples, func(i, j int) bool {
			if samples[i].Module != samples[j].Module {
				return samples[i].Module < samples[j].Module
			}
			return samples[i].Name < samples[j].Name
		})
		lo := min(max(q.Offset, 0), len(samples))
		samples = samples[lo:min(lo+40, len(samples))]
	}
	return map[string]any{"tiles": entries, "areas": totals, "edges": edges, "samples": samples, "sampleCount": sampleCount, "results": results, "resultsTotal": allMatches, "matched": matched, "known": known, "total": len(p.modules)}, nil
}
func (a *app) readerRequest(r *http.Request) (any, error) {
	var q readerQuery
	if e := decode(r, &q); e != nil {
		return nil, e
	}
	d, e := a.document(q.Doc)
	if e != nil {
		return nil, e
	}
	ctx := r.Context()
	if q.Action == "record" {
		return a.recordReader(ctx, d, q)
	}
	if q.Action == "walk-import" {
		return a.importWalk(ctx, q)
	}
	a.readerMu.Lock()
	defer a.readerMu.Unlock()
	if q.Action == "project-key" {
		return filepath.Clean(readerRoot(d)), nil
	}
	if q.Action == "paper-title" {
		title := strings.TrimSpace(q.Title)
		if title == "" || len(title) > 1000 {
			return nil, errors.New("Invalid paper title.")
		}
		return true, readerPref(filepath.Clean(readerRoot(d)), "paper", &title, true)
	}
	if q.Action == "open" {
		p, e := a.newReader(ctx, d, q)
		if e != nil {
			return nil, e
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		a.reader = p
		key := p.identity(d)
		paper := strings.TrimSpace(q.Title)
		if paper != "" && len(paper) <= 1000 {
			if err := readerPref(key, "paper", &paper, true); err != nil {
				return nil, err
			}
		} else {
			_ = readerPref(key, "paper", &paper, false)
		}
		p.readingKey = key
		if paper != "" {
			p.readingKey += "\x00" + paper
			p.title = paper
		}
		var alias string
		_ = readerPref(p.readingKey, "title", &alias, false)
		if alias != "" {
			p.title = alias
		}
		var pos readerPosition
		_ = readerPref(p.readingKey+"@"+p.rev, "position", &pos, false)
		if p.modules[pos.Module] == nil {
			pos = readerPosition{}
		}
		return map[string]any{"id": p.id, "title": p.title, "position": pos, "projectKey": key, "entry": p.entry, "count": len(p.modules), "revision": p.rev, "repository": p.repo, "walkthrough": p.repo != rhRepository, "edition": p.edition, "mainResults": p.mainResults}, nil
	}
	p := a.reader
	if p == nil || p.id != q.ID || p.doc != q.Doc {
		return nil, errors.New("Reopen the project reader to continue.")
	}
	switch q.Action {
	case "proof-refs":
		return p.proofReferences(ctx, q)
	case "proof-find":
		return p.findProofs(ctx, q)
	case "walk-info", "walk-step", "walk-search", "walk-map", "walk-item":
		return p.walkthrough.answer(ctx, q)
	case "close":
		a.reader = nil
		return true, nil
	case "rename":
		title := strings.TrimSpace(q.Title)
		if title == "" || len(title) > 1000 {
			return nil, errors.New("Enter a project title.")
		}
		return true, readerPref(p.readingKey, "title", &title, true)
	case "position":
		if p.modules[q.Module] == nil || q.Offset < 1 {
			return nil, errors.New("Invalid reading position.")
		}
		return true, readerPref(p.readingKey+"@"+p.rev, "position", readerPosition{q.Module, q.Offset}, true)
	case "stars":
		return p.starredModules(d)
	case "set-star":
		return true, p.setStar(d, q.Module, q.Starred)
	case "graph":
		if len(q.Dirs) == 0 && q.Dir != "" {
			q.Dirs = []string{q.Dir}
		}
		return p.refineGraph(ctx, q.Dirs)
	case "modules", "areas", "directories":
		return p.view(ctx, q)
	case "atlas":
		return p.atlas(ctx)
	case "edge-files":
		return p.edgeFiles(ctx, q.From, q.To, q.Offset)
	case "lookup":
		name := readerLeaf(q.Name)
		rows := p.byName[name]
		if p.repo == rhRepository && p.rev == rhRevision {
			bucket := crc32.ChecksumIEEE([]byte(name)) % 32
			err := scanRH(fmt.Sprintf("names-%02d", bucket), func(f []string) error {
				if len(f) == 3 && f[0] == name {
					n, _ := strconv.Atoi(f[2])
					rows = append(rows, readerHit{f[1], name, n})
				}
				return ctx.Err()
			})
			if err != nil {
				return nil, err
			}
		}
		rank := func(h readerHit) int {
			if h.Module == q.Module {
				return 0
			}
			if m := p.modules[q.Module]; m != nil {
				for _, i := range m.Imports {
					if i == h.Module {
						return 1
					}
				}
			}
			return 2
		}
		sort.SliceStable(rows, func(i, j int) bool {
			a, b := rank(rows[i]), rank(rows[j])
			if a != b {
				return a < b
			}
			return rows[i].Module < rows[j].Module
		})
		return rows[:min(len(rows), 80)], nil
	case "source":
		m := p.modules[q.Module]
		external := m == nil && p.mathlibRevision != "" && strings.HasPrefix(q.Module, "Mathlib.") && plainModule.MatchString(q.Module) && !strings.Contains(q.Module, "..")
		var body string
		if external {
			m = &readerModule{Name: q.Module, File: moduleFile(q.Module), Known: true}
			body, e = a.readerPinnedSource(ctx, mathlibRepo, p.mathlibRevision, m.File)
		} else if m != nil {
			body, e = a.readerSource(ctx, d, p, m)
		} else {
			return nil, errors.New("Module is outside the project index.")
		}
		if e != nil {
			return nil, e
		}
		rows := indexContents(m.File, body)
		if !external {
			p.noteMainResults(m.Name, rows)
		}
		imports := importNames(body)
		wasKnown := m.Known
		m.Imports = nil
		linked := map[string]string{}
		for _, n := range imports {
			target := n
			if p.modules[n] == nil {
				if p.repo == rhRepository || p.repo == "" || p.repo == mathlibRepo {
					target = ""
				} else {
					target = p.target(n)
				}
			}
			if target != "" {
				m.Imports = append(m.Imports, target)
				linked[n] = target
			}
		}
		for _, n := range imports {
			if p.mathlibRevision != "" && strings.HasPrefix(n, "Mathlib.") && linked[n] == "" {
				linked[n] = n
			}
		}
		m.Known = true
		m.Size = len(body)
		decls := 0
		for _, r := range rows {
			if r.Name != "" {
				decls++
			}
		}
		sourceFacts(m, body, decls)
		m.Tags |= rows[0].subjects
		if !wasKnown && p.repo != "" {
			for _, row := range rows {
				if row.Name != "" {
					seen := false
					for _, h := range p.byName[readerLeaf(row.Name)] {
						if h.Module == m.Name && h.Line == row.Line {
							seen = true
							break
						}
					}
					if !seen {
						p.addHit(readerHit{m.Name, row.Name, row.Line})
					}
				}
			}
		}
		evidence := map[string][]string{}
		add := func(label string, mask subjects) {
			if mask == 0 {
				return
			}
			for _, id := range mask.ids() {
				if len(evidence[id]) < 4 {
					evidence[id] = append(evidence[id], label)
				}
			}
		}
		add(m.Name, moduleSubjectMask(m.Name))
		for _, n := range imports {
			add("import "+n, moduleSubjectMask(n))
		}
		for _, row := range rows {
			if row.Name != "" {
				add(row.Name, subjectMask(row.Name+" "+row.Title))
			}
		}
		return map[string]any{"external": external, "dependencyRevision": p.mathlibRevision, "source": body, "file": m.File, "module": m.Name, "declarations": rows, "imports": imports, "links": linked, "evidence": evidence}, nil
	}
	return nil, errors.New("Unknown reader action.")
}
