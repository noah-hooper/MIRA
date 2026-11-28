package main

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
)

type useFile struct {
	mapImports                              []string
	mapHash                                 string
	summaryOnly                             bool
	path, rel, module, srcRoot, text, index string
	dirty, dependenciesReady                bool
	builtAt                                 time.Time
}

func sourceRoots(root string) []string {
	roots := []string{root}
	var cfg struct {
		SrcDir  string
		LeanLib []struct{ SrcDir string } `toml:"lean_lib"`
		LeanExe []struct{ SrcDir string } `toml:"lean_exe"`
	}
	if toml.Unmarshal(readSmall(filepath.Join(root, "lakefile.toml"), 1<<20), &cfg) == nil {
		add := func(rel string) {
			if rel != "" && filepath.IsLocal(rel) {
				r := filepath.Clean(filepath.Join(root, rel))
				if !slices.Contains(roots, r) {
					roots = append(roots, r)
				}
			}
		}
		add(cfg.SrcDir)
		for _, l := range cfg.LeanLib {
			add(l.SrcDir)
		}
		for _, l := range cfg.LeanExe {
			add(l.SrcDir)
		}
	}
	sort.Slice(roots, func(i, j int) bool { return len(roots[i]) > len(roots[j]) })
	return roots
}
func moduleFor(path string, roots []string) (string, string) {
	for _, r := range roots {
		rel, e := filepath.Rel(r, path)
		if e == nil && filepath.IsLocal(rel) {
			return strings.ReplaceAll(strings.TrimSuffix(filepath.ToSlash(rel), ".lean"), "/", "."), r
		}
	}
	return "", ""
}

// A downstream index can be older than a changed import even when its own
// source is untouched. Only count it when its local dependency chain is current.
func validateProjectIndexes(files []useFile) {
	byModule := make(map[string]*useFile, len(files))
	for i := range files {
		byModule[files[i].module] = &files[i]
	}
	state := map[*useFile]int{}
	var visit func(*useFile) bool
	visit = func(f *useFile) bool {
		if phase := state[f]; phase != 0 {
			return phase == 2 && f.index != ""
		}
		state[f] = 1
		f.dependenciesReady = true
		imports := f.mapImports
		if !f.summaryOnly {
			imports = importNames(f.text)
		}
		for _, module := range imports {
			dep := byModule[module]
			if dep == nil {
				continue
			}
			if !visit(dep) {
				f.dependenciesReady = false
				f.index = ""
				continue
			}
			if dep.builtAt.After(f.builtAt) {
				f.index = ""
			}
		}
		state[f] = 2
		return f.index != ""
	}
	for i := range files {
		visit(&files[i])
	}
}
func (a *app) projectSources(ctx context.Context, d *document, source string, focusModule ...string) (string, []useFile, int, error) {
	root := d.workspace
	if root == "" {
		root = filepath.Dir(d.path)
	}
	var files []useFile
	skipped := 0
	roots := sourceRoots(root)
	compact := func(f *useFile) {
		if len(focusModule) == 0 || f.path == d.path || f.module == focusModule[0] {
			return
		}
		f.mapHash = useHash(f.text)
		f.mapImports = importNames(f.text)
		f.text = ""
		f.summaryOnly = true
	}
	add := func(path string) {
		rel, _ := filepath.Rel(root, path)
		text, e := a.projectText(d, path, source)
		if e != nil {
			skipped++
			return
		}
		mod, sr := moduleFor(path, roots)
		u := useFile{path: path, rel: filepath.ToSlash(rel), module: mod, srcRoot: sr, text: text}
		u.dirty = text != sourceText(string(readSmall(path, 4<<20)))
		idx := filepath.Join(root, ".lake", "build", "lib", "lean", filepath.FromSlash(strings.ReplaceAll(mod, ".", "/"))+".ilean")
		if !u.dirty && freshIndex(path, idx) {
			if st, err := os.Stat(idx); err == nil {
				u.index = idx
				u.builtAt = st.ModTime()
			}
		}
		if len(focusModule) > 0 && len(files) >= 96 {
			if len(files) == 96 {
				for i := range files {
					compact(&files[i])
				}
			}
			compact(&u)
		}
		files = append(files, u)
	}
	if d.workspace == "" {
		add(d.path)
		validateProjectIndexes(files)
		return root, files, skipped, nil
	}
	e := filepath.WalkDir(root, func(p string, f fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			skipped++
			return nil
		}
		if f.IsDir() {
			if p != root && (strings.HasPrefix(f.Name(), ".") || f.Name() == "node_modules" || f.Name() == "build" || f.Name() == "lake-packages") {
				return filepath.SkipDir
			}
			return nil
		}
		if f.Type().IsRegular() && strings.HasSuffix(f.Name(), ".lean") && f.Name() != "lakefile.lean" {
			add(p)
		}
		return nil
	})
	validateProjectIndexes(files)
	return root, files, skipped, e
}

type cursorTarget struct {
	Name           string
	URI            string
	SelectionRange span
	Data           struct{ Module, Name string }
}

func selectedTheorem(ctx context.Context, d *document, p position) (refKey, []defLocation, error) {
	s := d.lean
	if e := s.wait(ctx); e != nil {
		return refKey{}, nil, e
	}
	_, e := s.request(ctx, "$/lean/waitForILeans", map[string]any{"uri": s.uri, "version": d.version})
	if e != nil {
		return refKey{}, nil, e
	}
	args := map[string]any{"textDocument": map[string]string{"uri": s.uri}, "position": p}
	result, e := s.request(ctx, "textDocument/prepareCallHierarchy", args)
	if e != nil {
		return refKey{}, nil, e
	}
	var items []cursorTarget
	if json.Unmarshal(result, &items) != nil || len(items) == 0 {
		return refKey{}, nil, errors.New("Place the cursor on a theorem name in its declaration or a use of it.")
	}
	raw, _ := s.request(ctx, "textDocument/definition", args)
	def := definition(raw)
	selected := -1
	for i, t := range items {
		at := sameFileURI(s.uri, t.URI) && t.SelectionRange.Start.Line == p.Line && t.SelectionRange.Start.Character <= p.Character && p.Character <= t.SelectionRange.End.Character
		if at || (sameFileURI(t.URI, def.URI) && t.SelectionRange.Start == def.Range.Start) {
			selected = i
			break
		}
	}
	if selected < 0 {
		return refKey{}, nil, errors.New("Select the declaration name or a resolved use in the proof.")
	}
	target := items[selected].Data
	if target.Module == "" || target.Name == "" {
		return refKey{}, nil, errors.New("Lean could not resolve this name.")
	}
	args["context"] = map[string]bool{"includeDeclaration": false}
	res, e := s.request(ctx, "textDocument/references", args)
	var locs []defLocation
	if e == nil {
		e = json.Unmarshal(res, &locs)
	}
	return refKey{target.Module, target.Name}, locs, e
}

func (a *app) projectUses(ctx context.Context, d *document, q useRequest) (useResults, error) {
	live, e := a.checked(q.Preview)
	if e != nil {
		return useResults{}, e
	}
	if q.Offset < 0 || q.Offset >= len(live.offsets) || live.offsets[q.Offset] < 0 {
		return useResults{}, errors.New("Invalid cursor position.")
	}
	key, refs, e := selectedTheorem(ctx, live, live.pos(q.Offset))
	if e != nil {
		return useResults{}, e
	}
	root, files, skipped, e := a.projectSources(ctx, d, q.Source)
	if e != nil {
		return useResults{}, e
	}
	out := useResults{Name: key.N, Origin: "Open project", Rows: []useHit{}, Files: len(files) + skipped, Unindexed: skipped}
	if q.Deep {
		extra, miss, e := indexProjectDrafts(ctx, root, files, key)
		if e != nil {
			return out, e
		}
		out.Rows = extra
		out.Unindexed += miss
	} else {
		for _, f := range files {
			if ctx.Err() != nil {
				return out, ctx.Err()
			}
			h := useHit{File: f.rel, Project: true, root: root, hash: useHash(f.text)}
			if filepath.Clean(f.path) == filepath.Clean(d.path) && !d.originalSample && d.variation == nil && live.text == f.text && f.dependenciesReady {
				table := indexContents(f.rel, f.text)
				for _, loc := range refs {
					if !sameFileURI(loc.URI, live.lean.uri) {
						continue
					}
					v := h
					v.Range = loc.Range
					v.first = max(0, v.Range.Start.Line-6)
					v.last = v.Range.End.Line + 6
					for _, item := range table {
						if item.Name != "" && item.Line <= v.Range.Start.Line+1 {
							v.Owner = item.Name
						}
					}
					out.Rows = append(out.Rows, v)
				}
				live.lean.mu.Lock()
				for _, msg := range live.lean.diagnostics {
					if msg.Severity == 1 {
						out.Unindexed++
						break
					}
				}
				live.lean.mu.Unlock()
			} else if f.index != "" {
				hits, ok := indexUses(readSmall(f.index, 32<<20), key, h)
				out.Rows = append(out.Rows, hits...)
				if !ok {
					out.Unindexed++
				}
			} else {
				out.Unindexed++
			}
		}
	}
	if _, e = a.checked(q.Preview); e != nil {
		return out, e
	}
	sort.Slice(out.Rows, func(i, j int) bool {
		x, y := out.Rows[i], out.Rows[j]
		if x.File != y.File {
			return x.File < y.File
		}
		if x.Range.Start.Line != y.Range.Start.Line {
			return x.Range.Start.Line < y.Range.Start.Line
		}
		return x.Range.Start.Character < y.Range.Start.Character
	})
	out.Rows = slices.CompactFunc(out.Rows, func(a, b useHit) bool { return a.File == b.File && a.Range == b.Range })
	if q.Deep && out.Unindexed > 0 {
		out.Note = "Some files could not be indexed. Check their imports, dependencies and Lean errors."
	}
	return out, nil
}

// Elaborate drafts into a temporary Lean search path, in import order. This also
// makes an unsaved upstream edit visible to its downstream proofs during indexing.
func indexProjectDrafts(ctx context.Context, root string, files []useFile, key refKey) ([]useHit, int, error) {
	tmp, e := os.MkdirTemp("", "mira-references-")
	if e != nil {
		return nil, 0, e
	}
	defer os.RemoveAll(tmp)
	var env []string
	searchPath := ""
	roots := sourceRoots(root)
	if configFile(root) != "" {
		cmd, err := toolCommand(ctx, root, "lake", "env")
		if err != nil {
			return nil, 0, err
		}
		raw, err := cmd.Output()
		if err != nil {
			return nil, 0, errors.New("Lake could not load the project. Prepare its dependencies first.")
		}
		for _, l := range strings.Split(string(raw), "\n") {
			k, v, ok := strings.Cut(strings.TrimSuffix(l, "\r"), "=")
			if !ok {
				continue
			}
			switch k {
			case "LEAN_PATH":
				searchPath = v
			case "LEAN_SRC_PATH":
				for _, r := range filepath.SplitList(v) {
					if !filepath.IsAbs(r) {
						r = filepath.Join(root, r)
					}
					r = filepath.Clean(r)
					rel, err := filepath.Rel(root, r)
					if err == nil && filepath.IsLocal(rel) && !strings.HasPrefix(rel, ".") && !slices.Contains(roots, r) {
						roots = append(roots, r)
					}
				}
				env = append(env, l)
			case "LEAN_SYSROOT", "PATH", "LD_LIBRARY_PATH", "DYLD_LIBRARY_PATH", "ELAN_TOOLCHAIN":
				env = append(env, strings.TrimSuffix(l, "\r"))
			}
		}
	}
	sort.Slice(roots, func(i, j int) bool { return len(roots[i]) > len(roots[j]) })
	items := map[string]*useFile{}
	for i := range files {
		f := &files[i]
		f.module, f.srcRoot = moduleFor(f.path, roots)
		items[f.module] = f
	}
	env = append(env, "LEAN_PATH="+strings.TrimSuffix(tmp+string(os.PathListSeparator)+searchPath, string(os.PathListSeparator)))
	state := map[string]int{}
	rows := []useHit{}
	failed := 0
	var visit func(*useFile) bool
	visit = func(f *useFile) bool {
		if status := state[f.module]; status != 0 {
			return status == 2
		}
		if ctx.Err() != nil {
			return false
		}
		state[f.module] = 1
		for _, name := range importNames(f.text) {
			if dep := items[name]; dep != nil && !visit(dep) {
				state[f.module] = 3
				failed++
				return false
			}
		}
		rel := filepath.FromSlash(strings.ReplaceAll(f.module, ".", "/"))
		if !filepath.IsLocal(rel) || rel == "." {
			state[f.module] = 3
			failed++
			return false
		}
		modulePath := filepath.Join(tmp, rel)
		if e := os.MkdirAll(filepath.Dir(modulePath), 0700); e != nil {
			state[f.module] = 3
			failed++
			return false
		}
		cmd, err := toolCommand(ctx, root, "lean", "--root="+f.srcRoot, "-o", modulePath+".olean", "-i", modulePath+".ilean", "--stdin", f.path)
		if err == nil {
			cmd.Env = append(cmd.Env, env...)
			cmd.Stdin = strings.NewReader(f.text)
			configureBuildCancel(cmd)
			cmd.WaitDelay = 2 * time.Second
			err = cmd.Run()
		}
		h := useHit{File: f.rel, Project: true, root: root, hash: useHash(f.text)}
		hits, ok := indexUses(readSmall(modulePath+".ilean", 32<<20), key, h)
		rows = append(rows, hits...)
		if err != nil || !ok {
			failed++
			state[f.module] = 3
			return false
		}
		state[f.module] = 2
		return true
	}
	for i := range files {
		visit(&files[i])
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
	}
	return rows, failed, nil
}
