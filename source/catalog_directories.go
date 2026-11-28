package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

//go:embed offline/proof-directories.json.gz
var directoryIndex []byte

type directoryRecord struct {
	ID      string `json:"id"`
	Family  string `json:"family"`
	Title   string `json:"title"`
	Authors string `json:"authors,omitempty"`
	Tags    string `json:"tags,omitempty"`
	URL     string `json:"url"`
	Code    string `json:"code,omitempty"`
	Date    string `json:"date,omitempty"`
	Subdir  string `json:"subdir,omitempty"`
}

var directories = sync.OnceValues(func() (*struct {
	Date       string
	Records    []directoryRecord
	Dependents []string
}, error) {
	var d struct {
		Date       string
		Records    []directoryRecord
		Dependents []string
	}
	z, e := gzip.NewReader(bytes.NewReader(directoryIndex))
	if e != nil {
		return nil, e
	}
	defer z.Close()
	e = json.NewDecoder(z).Decode(&d)
	return &d, e
})

func directorySearch(q, family string, start, count int, filters ...subjects) ([]directoryRecord, int) {
	d, e := directories()
	if e != nil {
		return nil, 0
	}
	return searchDirectoryRecords(d.Records, q, family, start, count, filters...)
}
func searchDirectoryRecords(records []directoryRecord, q, family string, start, count int, filters ...subjects) ([]directoryRecord, int) {
	result := []rankedItem{}
	q = strings.ToLower(strings.TrimSpace(q))
	words := queryWords(q)
	for i, r := range records {
		if len(filters) > 0 && filters[0] != 0 && !subjectMask(r.Title+" "+r.Tags+" "+r.Code).matches(filters[0]) {
			continue
		}
		if family != "" && family != r.Family {
			continue
		}
		score := 1
		if q != "" {
			score = relevance(strings.ToLower(r.Title), strings.ToLower(r.Authors+" "+r.Tags), strings.ToLower(r.Code), q, words)
			if strings.Contains(strings.ToLower(r.ID), q) {
				score += 20
			}
		}
		if score > 0 {
			result = append(result, rankedItem{i, score})
		}
	}
	sort.SliceStable(result, func(i, j int) bool { return result[i].score > result[j].score })
	rows := []directoryRecord{}
	for _, r := range result[min(start, len(result)):min(start+count, len(result))] {
		rows = append(rows, records[r.index])
	}
	return rows, len(result)
}
func directoryByID(id string) (directoryRecord, error) {
	d, e := directories()
	if e != nil {
		return directoryRecord{}, e
	}
	for _, r := range d.Records {
		if r.ID == id {
			return r, nil
		}
	}
	return directoryRecord{}, errors.New("Select a paper or project in the directory.")
}

// Registry identifiers carry a revision recorded by Reservoir when one is available.
func (a *app) lookupDirectoryRecord(id, toolchain string) (directoryRecord, string, error) {
	if slug, ok := strings.CutPrefix(id, "repository:"); ok {
		if l, ok := repositoryLink("https://github.com/" + slug); ok && l.Label == slug {
			return directoryRecord{ID: id, Family: "Online", Title: slug, Code: l.URL}, "", nil
		}
		return directoryRecord{}, "", errors.New("Choose a public Lean repository.")
	}
	if !strings.HasPrefix(id, "package:") {
		if strings.HasPrefix(id, "paper:") {
			records, _, _, _ := a.paperView()
			for _, r := range records {
				if r.ID == id {
					return r, "", nil
				}
			}
		}
		for _, kind := range []string{"Papers", "Community"} {
			for _, r := range a.collectionRows(kind) {
				if r.ID == id {
					return r, "", nil
				}
			}
		}
		r, err := directoryByID(id)
		return r, "", err
	}
	c, err := loadCatalog()
	if err != nil {
		return directoryRecord{}, "", err
	}
	for _, p := range c.packages {
		if strings.EqualFold("package:"+p.Owner+"/"+p.Name, id) {
			hit := p.hit(toolchain)
			return directoryRecord{ID: id, Family: "Packages", Title: p.Name, Code: p.Repository}, hit.Revision, nil
		}
	}
	for _, kind := range []string{"Packages", "Dependents"} {
		for _, record := range a.collectionRows(kind) {
			if strings.EqualFold(id, record.ID) {
				ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
				defer cancel()
				r, e := resolveRegistryCode(ctx, record.ID)
				return r, "", e
			}
		}
	}
	return directoryRecord{}, "", errors.New("Choose a package listed in the directory.")
}

type sourceLink struct {
	URL   string `json:"url"`
	Label string `json:"label"`
	Type  string `json:"type"`
	parts []supplementFile
}
type sourcePlace struct {
	Key         string `json:"key"`
	Path        string `json:"path"`
	Type        string `json:"type"`
	Toolchain   string `json:"toolchain,omitempty"`
	local, root string
	research    bool
}

var recordID = regexp.MustCompile(`^[0-9]{4}\.[0-9]{4,5}(?:v[0-9]+)?$`)
var zenodoDOI = regexp.MustCompile(`(?i)^https://doi\.org/10\.5281/zenodo\.([0-9]+)/*$`)
var webLinks = regexp.MustCompile(`(?i)href\s*=\s*["']([^"'<> ]+)["']`)

func repositoryLink(raw string) (sourceLink, bool) {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return sourceLink{}, false
	}
	host := strings.ToLower(u.Hostname())
	if host != "github.com" && host != "gitlab.com" && host != "codeberg.org" {
		return sourceLink{}, false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 {
		return sourceLink{}, false
	}
	repo := strings.TrimSuffix(strings.Join(parts[:2], "/"), ".git")
	if !githubPath.MatchString(repo) || !registryPart.MatchString(parts[0]) || !registryPart.MatchString(strings.TrimSuffix(parts[1], ".git")) {
		return sourceLink{}, false
	}
	switch parts[0] {
	case "orgs", "topics", "search", "settings", "features", "sponsors", "about", "collections":
		return sourceLink{}, false
	}
	return sourceLink{URL: "https://" + host + "/" + repo, Label: repo, Type: "repo"}, true
}
func readCatalogJSON(ctx context.Context, address string, v any) error {
	resp, e := catalogGet(ctx, address)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	return json.NewDecoder(io.LimitReader(resp.Body, 6<<20)).Decode(v)
}
func zenodoSources(ctx context.Context, id string) ([]sourceLink, error) {
	var z struct {
		ID    json.Number
		Files []struct {
			Key   string
			Links map[string]string
		}
		Metadata struct {
			Related []struct{ Identifier string } `json:"related_identifiers"`
		}
	}
	if e := readCatalogJSON(ctx, "https://zenodo.org/api/records/"+id, &z); e != nil {
		return nil, e
	}
	var out []sourceLink
	for _, f := range z.Files {
		ext := strings.ToLower(filepath.Ext(f.Key))
		if (ext != ".zip" && ext != ".lean") || filepath.Base(f.Key) != f.Key {
			continue
		}
		actual := id
		if n, e := z.ID.Int64(); e == nil && n > 0 {
			actual = z.ID.String()
		}
		address := "https://zenodo.org/api/records/" + actual + "/files/" + url.PathEscape(f.Key) + "/content"
		for _, key := range []string{"content", "download", "self"} {
			u, e := url.Parse(f.Links[key])
			if e == nil && u.Scheme == "https" && u.Host == "zenodo.org" && u.User == nil && strings.Contains(u.Path, "/files/") {
				address = u.String()
				break
			}
		}
		out = append(out, sourceLink{URL: address, Label: f.Key, Type: strings.TrimPrefix(ext, ".")})
	}
	for _, r := range z.Metadata.Related {
		if link, ok := repositoryLink(r.Identifier); ok {
			out = append(out, link)
		}
	}
	return out, nil
}
func articleSources(ctx context.Context, r directoryRecord) ([]sourceLink, error) {
	if l, ok := repositoryLink(r.Code); ok {
		return []sourceLink{l}, nil
	}
	if m := zenodoDOI.FindStringSubmatch(r.Code); m != nil {
		return zenodoSources(ctx, m[1])
	}
	id := strings.TrimPrefix(r.ID, "paper:")
	if !recordID.MatchString(id) {
		return nil, nil
	}
	addresses := []string{"https://arxiv.org/abs/" + id, "https://arxiv.org/html/" + id}
	if strings.HasPrefix(r.Code, "https://arxiv.org/src/") && strings.HasSuffix(r.Code, "/anc") {
		addresses = append([]string{r.Code}, addresses...)
	}
	seen := map[string]bool{}
	results := []sourceLink{}
	var lastErr error
	read := false
	for i := 0; i < len(addresses) && i < 5; i++ {
		addr := addresses[i]
		resp, e := catalogGet(ctx, addr)
		if e != nil {
			lastErr = e
			continue
		}
		data, e := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if e != nil {
			lastErr = e
			continue
		}
		read = true
		base, _ := url.Parse(addr)
		if strings.HasSuffix(base.Path, "/anc") {
			base.Path += "/"
			if group, ok := ancillarySource(base, data); ok {
				return []sourceLink{group}, nil
			}
		}
		for _, raw := range webLinks.FindAllSubmatch(data, -1) {
			u, e := base.Parse(html.UnescapeString(string(raw[1])))
			if e != nil {
				continue
			}
			if u.Scheme == "https" && u.Host == "arxiv.org" && strings.HasPrefix(u.Path, "/src/"+id) && strings.HasSuffix(u.Path, "/anc") && !seen[u.String()] {
				seen[u.String()] = true
				addresses = append(addresses, u.String())
				continue
			}
			l, ok := repositoryLink(u.String())
			if !ok && u.Scheme == "https" && u.Host == "arxiv.org" && strings.HasPrefix(u.Path, "/src/"+id) && strings.Contains(u.Path, "/anc/") {
				ext := strings.ToLower(filepath.Ext(u.Path))
				if ext == ".lean" || ext == ".zip" {
					l = sourceLink{URL: u.String(), Label: filepath.Base(u.Path), Type: ext[1:]}
					ok = true
				}
			}
			if ok && !seen[l.URL] {
				seen[l.URL] = true
				results = append(results, l)
				if len(results) == 12 {
					return results, nil
				}
			}
		}
		if len(results) > 0 {
			break
		}
	}
	if !read && lastErr != nil {
		return nil, lastErr
	}
	return results, nil
}
func repoDownload(ctx context.Context, l sourceLink, pin string) (string, string, error) {
	u, _ := url.Parse(l.URL)
	slug := strings.Trim(u.Path, "/")
	var sha = pin
	if sha == "" {
		switch u.Host {
		case "github.com":
			var v struct{ SHA string }
			if e := readCatalogJSON(ctx, "https://api.github.com/repos/"+slug+"/commits/HEAD", &v); e != nil {
				return "", "", e
			}
			sha = v.SHA
		case "gitlab.com":
			var v []struct{ ID string }
			if e := readCatalogJSON(ctx, "https://gitlab.com/api/v4/projects/"+url.PathEscape(slug)+"/repository/commits?per_page=1", &v); e != nil {
				return "", "", e
			}
			if len(v) > 0 {
				sha = v[0].ID
			}
		case "codeberg.org":
			var v []struct{ SHA string }
			if e := readCatalogJSON(ctx, "https://codeberg.org/api/v1/repos/"+slug+"/commits?limit=1", &v); e != nil {
				return "", "", e
			}
			if len(v) > 0 {
				sha = v[0].SHA
			}
		}
	}
	if !catalogRevision.MatchString(sha) {
		return "", "", errors.New("The repository did not return a commit.")
	}
	switch u.Host {
	case "github.com":
		return "https://codeload.github.com/" + slug + "/zip/" + sha, sha, nil
	case "gitlab.com":
		return l.URL + "/-/archive/" + sha + "/" + filepath.Base(slug) + "-" + sha + ".zip", sha, nil
	case "codeberg.org":
		return l.URL + "/archive/" + sha + ".zip", sha, nil
	}
	return "", "", errors.New("Unsupported repository.")
}

func discoverPlaces(root, preferred string) ([]sourcePlace, error) {
	var projects, loose []sourcePlace
	err := filepath.WalkDir(root, func(p string, e os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if e.IsDir() {
			if p != root && (strings.HasPrefix(e.Name(), ".") || e.Name() == "node_modules" || e.Name() == "build" || e.Name() == "lake-packages") {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if e.Name() == "lakefile.lean" || e.Name() == "lakefile.toml" {
			dir := filepath.Dir(p)
			show := filepath.ToSlash(filepath.Dir(rel))
			if !catalogLean3(dir) {
				if len(projects) == 0 || projects[len(projects)-1].Path != show {
					projects = append(projects, sourcePlace{Path: show, Type: "project", Toolchain: toolchainFor(dir), local: dir})
				}
			}
		} else if strings.HasSuffix(rel, ".lean") && len(loose) < 80 {
			loose = append(loose, sourcePlace{Path: rel, Type: "file", local: p})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(projects) > 0 {
		sort.SliceStable(projects, func(i, j int) bool {
			rank := func(s string) int {
				if s == preferred {
					return 0
				}
				if s == "." {
					return 1
				}
				return 2
			}
			return rank(projects[i].Path) < rank(projects[j].Path)
		})
		return projects, nil
	}
	legacy := false
	for _, s := range loose {
		for dir := filepath.Dir(s.local); ; dir = filepath.Dir(dir) {
			if catalogLean3(dir) {
				legacy = true
				break
			}
			if dir == root {
				break
			}
		}
		if legacy {
			break
		}
	}
	if legacy {
		return nil, errors.New("This source uses Lean 3. MIЯA checks Lean 4 projects.")
	}
	if len(loose) == 0 {
		return nil, errors.New("This download contains no Lean project or .lean source.")
	}
	return loose, nil
}
func catalogLean3(root string) bool {
	_, e := os.Stat(filepath.Join(root, "leanpkg.toml"))
	return e == nil && configFile(root) == "" && !strings.Contains(toolchainFor(root), "lean4")
}
func digestSource(parts ...string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(parts, "\n"))))
}
func (a *app) directoryRequest(r *http.Request) (any, error) {
	var q struct {
		Doc, ID, Link, Key, Path, Revision string
		From                               int
		Research                           bool
	}
	if e := decode(r, &q); e != nil {
		return nil, e
	}
	d, e := a.document(q.Doc)
	if e != nil {
		return nil, e
	}
	if r.URL.Path == "/api/catalog/open-source" || r.URL.Path == "/api/catalog/read-source" {
		a.mu.RLock()
		s, ok := a.sourcePlaces[q.Key]
		a.mu.RUnlock()
		if !ok {
			return nil, errors.New("Choose a downloaded project or file.")
		}
		if r.URL.Path == "/api/catalog/read-source" {
			if !s.research {
				return nil, errors.New("Choose an original public source.")
			}
			return readCatalogPlace(s, q.Path, q.From)
		}
		if s.research {
			return nil, errors.New("Open the source from its directory entry.")
		}
		if s.Type == "project" {
			return a.openFolder(s.local, d)
		}
		n, e := loadDocument(s.local, false)
		if e != nil {
			return nil, e
		}
		n.workspace = s.root
		return a.replaceDocument(d, n)
	}
	toolchain := "leanprover/lean4:v" + workedProof.Version
	if d.workspace != "" && toolchainFor(d.workspace) != "" {
		toolchain = toolchainFor(d.workspace)
	}
	record, pin, e := a.lookupDirectoryRecord(q.ID, toolchain)
	if e != nil {
		return nil, e
	}
	if r.URL.Path == "/api/catalog/code-links" {
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		links, e := articleSources(ctx, record)
		if e != nil {
			return nil, e
		}
		a.mu.Lock()
		if a.sourceLinks == nil {
			a.sourceLinks = map[string]sourceLink{}
		}
		for _, l := range links {
			a.sourceLinks[digestSource(q.ID, l.URL)] = l
		}
		a.mu.Unlock()
		if links == nil {
			links = []sourceLink{}
		}
		return links, nil
	}
	var link sourceLink
	if l, ok := repositoryLink(record.Code); ok && l.URL == q.Link {
		link = l
	} else {
		a.mu.RLock()
		l, ok := a.sourceLinks[digestSource(q.ID, q.Link)]
		a.mu.RUnlock()
		if !ok {
			return nil, errors.New("Resolve the author's source link first.")
		}
		link = l
	}
	ctx, cancel := context.WithTimeout(r.Context(), 85*time.Second)
	defer cancel()
	if r.URL.Path == "/api/catalog/preview-source" {
		if link.Type != "lean" {
			return nil, errors.New("Choose a linked Lean file.")
		}
		resp, err := catalogGet(ctx, link.URL)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		const limit = 4 << 20
		data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if err != nil {
			return nil, err
		}
		if len(data) > limit || !utf8.Valid(data) || bytes.ContainsRune(data, 0) {
			return nil, errors.New("This file cannot be displayed as Lean source.")
		}
		return map[string]string{"source": string(data)}, nil
	}
	if q.Revision != "" {
		if !catalogRevision.MatchString(q.Revision) {
			return nil, errors.New("Invalid repository revision.")
		}
		pin = q.Revision
	}
	address, revision := link.URL, ""
	if link.Type == "repo" {
		// A paper's source link identifies the repository. Record the actual downloaded commit.
		address, revision, e = repoDownload(ctx, link, pin)
		if e != nil {
			return nil, e
		}
	}
	folder := "ProofSources"
	if q.Research {
		folder = "CatalogSources"
	}
	label := strings.TrimSuffix(filepath.Base(link.Label), filepath.Ext(link.Label))
	if link.Type == "repo" {
		label = filepath.Base(link.Label)
	}
	if !registryPart.MatchString(label) {
		label = "LeanSource"
	}
	root := filepath.Join(filepath.Dir(a.draftDir), folder, digestSource(link.URL, revision)[:24], label)
	pristine := filepath.Join(filepath.Dir(a.draftDir), "CatalogSources", digestSource(link.URL, revision)[:24], label)
	if link.Type == "supplement" {
		e = fetchSupplement(ctx, link.parts, pristine)
	} else {
		e = fetchSourceArchive(ctx, address, pristine, link.Type, link.Label)
	}
	if e != nil {
		return nil, e
	}
	if !q.Research {
		if e = workingCopy(pristine, root); e != nil {
			return nil, e
		}
		o := citationOrigin{Root: root, Original: pristine, Landing: link.URL, Revision: revision, DOI: preferredDOI(pristine)}
		if link.Type == "repo" {
			o.Repository = link.URL
		}
		if record.Family == "Papers" {
			o.Paper, o.Authors, o.Title = record.URL, record.Authors, record.Title
		}
		if e = a.rememberCitation(o); e != nil {
			return nil, e
		}
	}
	places, e := discoverPlaces(root, record.Subdir)
	if e != nil {
		return nil, e
	}
	a.mu.Lock()
	if a.sourcePlaces == nil {
		a.sourcePlaces = map[string]sourcePlace{}
	}
	for i := range places {
		places[i].root = root
		places[i].research = q.Research
		places[i].Key = digestSource(root, places[i].Path)
		a.sourcePlaces[places[i].Key] = places[i]
	}
	a.mu.Unlock()
	return map[string]any{"places": places, "revision": revision}, nil
}

// Only original downloaded source is available for background reading. The editor uses a separate working copy.
func readCatalogPlace(s sourcePlace, relative string, line int) (any, error) {
	file := s.local
	if s.Type == "project" && relative == "" {
		var paths []string
		err := filepath.WalkDir(s.local, func(p string, entry os.DirEntry, e error) error {
			if e != nil {
				return e
			}
			name := entry.Name()
			if entry.IsDir() && p != s.local && (strings.HasPrefix(name, ".") || name == "build" || name == "node_modules" || name == "lake-packages") {
				return filepath.SkipDir
			}
			if entry.Type().IsRegular() && strings.HasSuffix(name, ".lean") {
				rel, e := filepath.Rel(s.local, p)
				if e != nil {
					return e
				}
				paths = append(paths, filepath.ToSlash(rel))
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		return map[string]any{"files": paths[:min(len(paths), 230)], "total": len(paths), "toolchain": s.Toolchain}, nil
	}
	if s.Type == "project" {
		if !strings.HasSuffix(relative, ".lean") {
			return nil, errors.New("Choose a listed Lean file.")
		}
		for _, part := range strings.Split(relative, "/") {
			if part == "" || strings.HasPrefix(part, ".") || part == "node_modules" || part == "build" || part == "lake-packages" {
				return nil, errors.New("Choose a listed Lean source file.")
			}
		}
		var err error
		file, err = projectPath(s.local, relative)
		if err != nil {
			return nil, err
		}
	} else if relative != "" && relative != s.Path {
		return nil, errors.New("Choose a listed Lean file.")
	}
	data := readSmall(file, 4<<20)
	if data == nil {
		return nil, errors.New("Unable to read this Lean source.")
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	from := min(max(line, 1), len(lines))
	return map[string]any{"from": from, "total": len(lines), "text": clip(strings.Join(lines[from-1:min(len(lines), from+99)], "\n"), 8000)}, nil
}

func openCatalogLink(r *http.Request) (any, error) {
	var q struct{ URL string }
	if e := decode(r, &q); e != nil {
		return nil, e
	}
	u, e := url.Parse(q.URL)
	if e != nil || len(q.URL) > 3072 || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return nil, errors.New("Unknown public source link.")
	}
	switch u.Host {
	case "github.com", "gitlab.com", "codeberg.org", "doi.org", "zenodo.org", "arxiv.org", "huggingface.co", "paperswithlean.com", "reservoir.lean-lang.org", "leanprover-community.github.io", "leanprover.github.io", "lean-lang.org", "imperialcollegelondon.github.io", "verified-zkevm.github.io":
		if e = openBrowser(u.String()); e != nil {
			return nil, e
		}
		return map[string]bool{"opened": true}, nil
	}
	if publishedURL(u) {
		if e = openBrowser(u.String()); e != nil {
			return nil, e
		}
		return map[string]bool{"opened": true}, nil
	}
	return nil, errors.New("Unknown public source host.")
}
