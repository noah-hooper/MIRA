package main

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// A shard is immutable and contains only discovery metadata. Proof text comes
// from the identical revision when the reader requests it.
//
//go:embed offline/repositories/*
var repoSeed embed.FS

type indexedDeclRow struct {
	Name    string `json:"name"`
	File    string `json:"file"`
	Line    int    `json:"line"`
	End     int    `json:"end"`
	Summary string `json:"summary,omitempty"`
	Module  string `json:"module,omitempty"`
	fields  subjects
}
type repoEdition struct {
	Repository string `json:"repository"`
	Revision   string `json:"revision"`
	Release    string `json:"release,omitempty"`
	Toolchain  string `json:"toolchain,omitempty"`
	Date       string `json:"date"`
	Count      int    `json:"count"`
	Issue      string `json:"issue,omitempty"`
}
type repoShard struct {
	repoEdition
	Rows []indexedDeclRow `json:"rows"`
}
type repoShelf struct {
	Follow    map[string]bool
	Automatic map[string]bool
	Offers    map[string]repoOffer
	Ignored   map[string]bool
	Pending   int
	Editions  map[string]repoEdition
	Last      map[string]time.Time
	Issues    map[string]string
	Feed      string
}
type repoLibrary struct {
	collections map[string]collectionState
	once        sync.Once
	generation  uint64
	mu          sync.RWMutex
	load        sync.Mutex
	update      sync.Mutex
	shelf       repoShelf
	order       []string
	shards      map[string]*repoShard
}

func editionKey(r repoEdition) string { return repositoryKey(r.Repository) + "@" + r.Release }
func shardName(r repoEdition) string {
	return digestSource(repositoryKey(r.Repository), r.Revision) + ".json.gz"
}
func (a *app) repoDir() string { return filepath.Join(filepath.Dir(a.draftDir), "TheoremIndex") }
func (a *app) initRepos() {
	x := &a.repoIndex
	x.once.Do(func() {
		x.shelf = repoShelf{Follow: map[string]bool{}, Editions: map[string]repoEdition{}, Last: map[string]time.Time{}, Issues: map[string]string{}}
		var saved repoShelf
		if json.Unmarshal(readSmall(filepath.Join(a.repoDir(), "shelf.json"), 8<<20), &saved) == nil && saved.Editions != nil && saved.Last != nil && saved.Follow != nil && saved.Issues != nil {
			x.shelf = saved
		}
		if x.shelf.Ignored == nil {
			x.shelf.Ignored = map[string]bool{}
		}
		if x.shelf.Automatic == nil {
			x.shelf.Automatic = map[string]bool{}
		}
		if x.shelf.Offers == nil {
			x.shelf.Offers = map[string]repoOffer{}
		}
		a.loadCollections()
		x.shards = map[string]*repoShard{}
		var bundled repoManifest
		raw, _ := repoSeed.ReadFile("offline/repositories/manifest.json")
		if json.Unmarshal(raw, &bundled) == nil {
			for _, ed := range bundled.Editions {
				key := editionKey(ed)
				if _, ok := x.shelf.Editions[key]; !ok {
					x.shelf.Editions[key] = ed
				}
			}
		}

	})
}

// Keep a bounded number of decoded indexes; all revisions remain available on disk.
func (x *repoLibrary) rememberShard(key string, s *repoShard) {
	for i, k := range x.order {
		if k == key {
			x.order = append(x.order[:i], x.order[i+1:]...)
			break
		}
	}
	x.order = append(x.order, key)
	x.shards[key] = s
	if len(x.order) > 8 {
		delete(x.shards, x.order[0])
		x.order = x.order[1:]
	}
}
func packShard(s *repoShard) ([]byte, error) {
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	if e := json.NewEncoder(gz).Encode(s); e != nil {
		return nil, e
	}
	if e := gz.Close(); e != nil {
		return nil, e
	}
	return b.Bytes(), nil
}
func decodeShard(raw []byte) (*repoShard, error) {
	gz, e := gzip.NewReader(bytes.NewReader(raw))
	if e != nil {
		return nil, e
	}
	defer gz.Close()
	var s repoShard
	limit := &io.LimitedReader{R: gz, N: 100 << 20}
	dec := json.NewDecoder(limit)
	if e = dec.Decode(&s); e != nil {
		return nil, e
	}
	if dec.Decode(new(any)) != io.EOF || limit.N == 0 {
		return nil, errors.New("Incomplete theorem index.")
	}
	if _, ok := repositoryLink(s.Repository); !ok || !catalogRevision.MatchString(s.Revision) || s.Count != len(s.Rows) {
		return nil, errors.New("Invalid theorem index.")
	}
	paths := map[string]string{}
	intern := func(str string) string {
		if existing, ok := paths[str]; ok {
			return existing
		}
		paths[str] = str
		return str
	}
	fieldCache := map[string]subjects{}
	for i := range s.Rows {
		r := &s.Rows[i]
		r.Module = intern(r.Module)
		r.File = intern(r.File)
		if !fs.ValidPath(r.File) || strings.ContainsAny(r.File, "\\:") || !strings.HasSuffix(r.File, ".lean") || r.Line < 1 || r.End < r.Line || r.Name == "" {
			return nil, errors.New("Invalid theorem location.")
		}
		tags, ok := fieldCache[r.File]
		if !ok {
			tags = moduleSubjectMask(r.File)
			fieldCache[r.File] = tags
		}
		r.fields = tags | subjectMask(r.Name + " " + r.Summary)
	}
	return &s, nil
}
func sourceModule(filename string) string {
	return strings.TrimSuffix(strings.ReplaceAll(filename, "/", "."), ".lean")
}
func indexRepoTree(ctx context.Context, tree fs.FS, ed repoEdition) (*repoShard, error) {
	s := &repoShard{repoEdition: ed}
	if b, e := fs.ReadFile(tree, "lean-toolchain"); e == nil {
		s.Toolchain = clip(strings.TrimSpace(string(b)), 120)
	}
	var size int64
	e := fs.WalkDir(tree, ".", func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if entry.IsDir() {
			if file != "." && (strings.HasPrefix(entry.Name(), ".") || entry.Name() == "build" || entry.Name() == "node_modules" || entry.Name() == "lake-packages") {
				return fs.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() || !strings.HasSuffix(file, ".lean") || strings.ContainsAny(file, "\\:") {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		size += info.Size()
		if info.Size() > 4<<20 || size > 320<<20 {
			return errors.New("Lean sources exceed the indexing limit.")
		}
		b, err := fs.ReadFile(tree, file)
		if err != nil {
			return err
		}
		s.Rows = append(s.Rows, declsInFile(file, b)...)
		return nil
	})
	s.Count = len(s.Rows)
	return s, e
}
func declsInFile(file string, b []byte) []indexedDeclRow {
	var rows []indexedDeclRow
	src := strings.ReplaceAll(string(b), "\r\n", "\n")
	lines := strings.Split(src, "\n")
	entries := indexContents(file, src)
	for i, t := range entries {
		if t.Kind != "lemma" && t.Kind != "theorem" {
			continue
		}
		if strings.Contains(lines[t.Line-1], "private "+t.Kind+" ") {
			continue
		}
		end := len(lines)
		if i+1 < len(entries) {
			end = entries[i+1].Line - 1
		}
		for n := t.Line; n < end; n++ {
			line := lines[n]
			v := strings.TrimSpace(line)
			if v != "" && len(line) == len(strings.TrimLeft(line, " \t")) && (sectionCommand.MatchString(v) || strings.HasPrefix(v, "@[") || strings.HasPrefix(v, "/--") || strings.HasPrefix(v, "/-!") || strings.HasPrefix(v, "#") || strings.HasPrefix(v, "open ") || strings.HasPrefix(v, "variable ") || strings.HasPrefix(v, "example ") || strings.HasPrefix(v, "set_option ")) {
				end = n
				break
			}
		}
		for end > t.Line && strings.TrimSpace(lines[end-1]) == "" {
			end--
		}
		summary := t.Title
		if summary == t.Name {
			summary = ""
		}
		rows = append(rows, indexedDeclRow{Name: t.Name, File: file, Line: t.Line, End: max(t.Line, end), Summary: summary, Module: sourceModule(file), fields: t.subjects})
	}

	return rows
}
func remoteEdition(ctx context.Context, base repoEdition) (*repoShard, error) {
	link, ok := repositoryLink(base.Repository)
	if !ok {
		return nil, errors.New("Select a public source repository.")
	}
	address, rev, e := repoDownload(ctx, link, base.Revision)
	if e != nil {
		return nil, e
	}
	resp, e := catalogGet(ctx, address)
	if e != nil {
		return nil, e
	}
	defer resp.Body.Close()
	tmp, e := os.CreateTemp("", "mira-repo-*.zip")
	if e != nil {
		return nil, e
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	const maxBytes = 128 << 20
	n, e := io.Copy(tmp, io.LimitReader(resp.Body, maxBytes+1))
	if e != nil {
		return nil, e
	}
	if n > maxBytes {
		return nil, errors.New("Repository archive exceeds 128 MiB.")
	}
	ar, e := zip.NewReader(tmp, n)
	if e != nil {
		return nil, e
	}
	if len(ar.File) == 0 || len(ar.File) > 100000 {
		return nil, errors.New("Unsupported source archive.")
	}
	first, _, ok := strings.Cut(ar.File[0].Name, "/")
	if !ok || !fs.ValidPath(first) {
		return nil, errors.New("Invalid archive root.")
	}
	tree, e := fs.Sub(ar, first)
	if e != nil {
		return nil, e
	}
	base.Revision = rev
	base.Date = time.Now().UTC().Format(time.RFC3339)
	return indexRepoTree(ctx, tree, base)
}
func (a *app) saveShelf() error {
	if e := os.MkdirAll(a.repoDir(), 0700); e != nil {
		return e
	}
	b, e := json.Marshal(a.repoIndex.shelf)
	if e != nil {
		return e
	}
	return atomicPrivate(filepath.Join(a.repoDir(), "shelf.json"), b)
}
func (a *app) installShard(s *repoShard, raw []byte) error {
	if e := os.MkdirAll(a.repoDir(), 0700); e != nil {
		return e
	}
	k := shardName(s.repoEdition)
	if e := atomicPrivate(filepath.Join(a.repoDir(), k), raw); e != nil {
		return e
	}
	x := &a.repoIndex
	x.mu.Lock()
	defer x.mu.Unlock()
	prior := x.shelf.Editions[editionKey(s.repoEdition)]
	x.generation++
	x.rememberShard(k, s)
	x.shelf.Editions[editionKey(s.repoEdition)] = s.repoEdition
	if prior.Revision != "" && prior.Revision != s.Revision {
		keep := false
		for _, ed := range x.shelf.Editions {
			if shardName(ed) == shardName(prior) {
				keep = true
				break
			}
		}
		if !keep {
			delete(x.shards, shardName(prior))
		}
	}
	return a.saveShelf()
}
func fetchBounded(ctx context.Context, address string, limit int64) ([]byte, error) {
	r, e := catalogGet(ctx, address)
	if e != nil {
		return nil, e
	}
	defer r.Body.Close()
	b, e := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if int64(len(b)) > limit {
		return nil, errors.New("Index download exceeds size limit.")
	}
	return b, e
}
func (a *app) syncFeed(ctx context.Context, address string) error {
	u, e := url.Parse(address)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("Use the HTTPS URL of the shared index manifest.")
	}
	raw, e := fetchBounded(ctx, u.String(), 8<<20)
	if e != nil {
		return e
	}
	var manifest struct {
		Version  int
		Editions []repoEdition
	}
	if e = json.Unmarshal(raw, &manifest); e != nil || manifest.Version != 1 || len(manifest.Editions) == 0 {
		return errors.New("Unrecognized shared theorem index.")
	}
	x := &a.repoIndex
	changedCount, downloaded, remaining := 0, 0, 0
	for _, ed := range manifest.Editions {
		if _, ok := repositoryLink(ed.Repository); !ok || !catalogRevision.MatchString(ed.Revision) {
			return errors.New("Invalid shared repository revision.")
		}
		x.mu.RLock()
		existing := x.shards[shardName(ed)] != nil
		prior := x.shelf.Editions[editionKey(ed)]
		x.mu.RUnlock()
		if !existing {
			_, err := fs.Stat(repoSeed, "offline/repositories/"+shardName(ed))
			existing = err == nil || fileExists(filepath.Join(a.repoDir(), shardName(ed)))
		}
		if existing && ed.Revision == prior.Revision {
			if prior.Issue != ed.Issue {
				x.mu.Lock()
				prior.Issue = ed.Issue
				x.shelf.Editions[editionKey(ed)] = prior
				e = a.saveShelf()
				x.mu.Unlock()
				if e != nil {
					return e
				}
			}
			continue
		}
		if changedCount >= 16 || downloaded >= 16<<20 {
			remaining++
			continue
		}
		shardURL := u.ResolveReference(&url.URL{Path: shardName(ed)})
		data, e := fetchBounded(ctx, shardURL.String(), 48<<20)
		if e != nil {
			return e
		}
		s, e := decodeShard(data)
		if e != nil {
			return e
		}
		if repositoryKey(s.Repository) != repositoryKey(ed.Repository) || s.Revision != ed.Revision || s.Count != ed.Count {
			return errors.New("Shared shard revision mismatch.")
		}
		s.Release, s.Issue = ed.Release, ed.Issue
		if e = a.installShard(s, data); e != nil {
			return e
		}
		changedCount++
		downloaded += len(data)
	}
	x.mu.Lock()
	x.shelf.Pending = remaining
	err := a.saveShelf()
	x.mu.Unlock()
	return err
}
func (a *app) trackResult(key string, err error) error {
	x := &a.repoIndex
	x.mu.Lock()
	defer x.mu.Unlock()
	x.shelf.Last[key] = time.Now()
	if err == nil {
		delete(x.shelf.Issues, key)
	} else {
		x.shelf.Issues[key] = clip(err.Error(), 340)
	}
	return a.saveShelf()
}
func (a *app) repoCoverage() map[string]any {
	x := &a.repoIndex
	x.mu.RLock()
	defer x.mu.RUnlock()
	eds := make([]repoEdition, 0, len(x.shelf.Editions)+1)
	if c, err := loadCatalog(); err == nil {
		eds = append(eds, repoEdition{Repository: mathlibRepo, Revision: workedProof.Commit, Release: "v" + workedProof.Version, Toolchain: "leanprover/lean4:v" + workedProof.Version, Count: len(c.theorems)})
	}
	for _, ed := range x.shelf.Editions {
		if repositoryKey(ed.Repository) != mathlibRepo || ed.Revision != workedProof.Commit {
			eds = append(eds, ed)
		}
	}
	sort.Slice(eds, func(i, j int) bool { return editionKey(eds[i]) < editionKey(eds[j]) })
	return map[string]any{"collections": collectionViews(x.collections), "editions": eds, "follow": mapsCopy(x.shelf.Follow), "issues": mapsCopy(x.shelf.Issues), "automatic": mapsCopy(x.shelf.Automatic), "offers": mapsCopy(x.shelf.Offers), "last": mapsCopy(x.shelf.Last)}
}
func mapsCopy[T any](in map[string]T) map[string]T {
	out := make(map[string]T, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
func pinnedSourceLink(repo, rev, file string, line, end int) string {
	base := repo + "/blob/" + rev + "/"
	if strings.HasPrefix(repo, "https://gitlab.com/") {
		base = repo + "/-/blob/" + rev + "/"
	} else if strings.HasPrefix(repo, "https://codeberg.org/") {
		base = repo + "/src/commit/" + rev + "/"
	}
	encoded := (&url.URL{Path: "/" + file}).EscapedPath()
	return fmt.Sprintf("%s%s#L%d-L%d", base, strings.TrimPrefix(encoded, "/"), line, end)
}
func pinnedRaw(ctx context.Context, repo, rev, file string) ([]byte, error) {
	l, ok := repositoryLink(repo)
	if !ok || !catalogRevision.MatchString(rev) || !fs.ValidPath(file) || strings.ContainsAny(file, "\\:") || path.Ext(file) != ".lean" {
		return nil, errors.New("Invalid pinned source.")
	}
	u, _ := url.Parse(l.URL)
	switch u.Host {
	case "github.com":
		u.Host = "raw.githubusercontent.com"
		u.Path += "/" + rev + "/" + file
	case "gitlab.com":
		u.Path += "/-/raw/" + rev + "/" + file
	case "codeberg.org":
		u.Path += "/raw/commit/" + rev + "/" + file
	}
	return fetchBounded(ctx, u.String(), 4<<20)
}
