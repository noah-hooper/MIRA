package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

type repoHit struct {
	catalogTheorem
	Repository string `json:"repository,omitempty"`
	Revision   string `json:"revision,omitempty"`
	File       string `json:"file,omitempty"`
	ID         string `json:"id,omitempty"`
	Release    string `json:"release,omitempty"`
	Toolchain  string `json:"toolchain,omitempty"`
}
type scoredRepo struct {
	hit   repoHit
	score int
}

func (a *app) searchEditions(c *proofCatalog, q catalogQuery, pins map[string]dependencyPin, subject subjects, limit int) ([]repoHit, int) {
	a.initRepos()
	x := &a.repoIndex
	x.mu.RLock()
	eds := make([]repoEdition, 0, len(x.shelf.Editions))
	for _, ed := range x.shelf.Editions {
		if q.Repository != "" && repositoryKey(q.Repository) != repositoryKey(ed.Repository) {
			continue
		}
		if q.Revision != "" && ed.Revision != q.Revision {
			continue
		}
		eds = append(eds, ed)
	}
	x.mu.RUnlock()
	sort.Slice(eds, func(i, j int) bool { return editionKey(eds[i]) < editionKey(eds[j]) })
	selected := workedProof.Commit
	if _, pinned := pins[repositoryKey(mathlibRepo)]; !pinned {
		selected = a.installedEdition(mathlibRepo).Revision
	}
	if pin, ok := pins[repositoryKey(mathlibRepo)]; ok {
		for _, s := range eds {
			if repositoryKey(s.Repository) == repositoryKey(mathlibRepo) && s.Revision == pin.Rev {
				selected = pin.Rev
				break
			}
		}
	}
	term := strings.ToLower(strings.TrimSpace(q.Query))
	words := queryWords(term)
	top := q.Offset + limit
	external := []scoredRepo{}
	trim := func() {
		sort.SliceStable(external, func(i, j int) bool { return external[i].score > external[j].score })
		if len(external) > top {
			clear(external[top:])
			external = external[:top]
		}
	}
	total := 0
	for _, ed := range eds {
		if repositoryKey(ed.Repository) == repositoryKey(mathlibRepo) && (ed.Revision == workedProof.Commit || (q.Revision == "" && ed.Revision != selected)) {
			continue
		}
		if term == "" && subject == 0 && len(external) >= top {
			total += ed.Count
			continue
		}
		s, err := a.shardAt(ed.Repository, ed.Revision)
		if err != nil {
			continue
		}
		for _, d := range s.Rows {
			if len(external) > top+512 {
				trim()
			}
			if !d.fields.matches(subject) {
				continue
			}
			score := 1
			if term != "" {
				score = relevance(strings.ToLower(d.Name), strings.ToLower(d.Summary), strings.ToLower(d.Module+" "+s.Repository), term, words)
				if score == 0 {
					continue
				}
			}
			total++
			if term == "" && len(external) >= top {
				continue
			}
			external = append(external, scoredRepo{repoHit{catalogTheorem: catalogTheorem{Name: d.Name, Summary: d.Summary, Module: d.Module, Line: d.Line, Start: d.Line, End: d.End}, Repository: s.Repository, Revision: s.Revision, Release: s.Release, Toolchain: s.Toolchain, File: d.File, ID: fmt.Sprintf("%s@%s/%s#%d", s.Repository, s.Revision, d.File, d.Line)}, score})
		}
	}

	if (q.Repository == "" || repositoryKey(q.Repository) == repositoryKey(mathlibRepo)) && (q.Revision == workedProof.Commit || (q.Revision == "" && selected == workedProof.Commit)) {
		p := c.search(q.Query, "", false, 0, top, subject)
		total += p.Total
		for _, r := range p.Rows {
			score := 1
			if term != "" {
				score = relevance(r.lower, r.keywords, strings.ToLower(r.Module), term, words)
			}
			external = append(external, scoredRepo{repoHit{catalogTheorem: r}, score})
		}
	}
	trim()
	out := []repoHit{}
	for _, i := range external[min(q.Offset, len(external)):min(top, len(external))] {
		out = append(out, i.hit)
	}
	return out, total
}
func activePins(d *document) map[string]dependencyPin {
	pins := map[string]dependencyPin{}
	if d != nil && d.workspace != "" {
		for _, p := range readDependencyManifest(filepath.Join(d.workspace, "lake-manifest.json")).Packages {
			if p.Type == "git" {
				pins[repositoryKey(p.URL)] = p
			}
		}
	}
	return pins
}
func (a *app) shardAt(repo, rev string) (*repoShard, error) {
	a.initRepos()
	ed := repoEdition{Repository: repo, Revision: rev}
	key := shardName(ed)
	a.repoIndex.mu.RLock()
	s := a.repoIndex.shards[key]
	a.repoIndex.mu.RUnlock()
	if s != nil {
		return s, nil
	}
	a.repoIndex.load.Lock()
	defer a.repoIndex.load.Unlock()
	a.repoIndex.mu.RLock()
	s = a.repoIndex.shards[key]
	a.repoIndex.mu.RUnlock()
	if s != nil {
		return s, nil
	}
	if s == nil {
		s, _ = decodeShard(readSmall(filepath.Join(a.repoDir(), key), 48<<20))
	}
	if s == nil {
		sraw, _ := repoSeed.ReadFile("offline/repositories/" + key)
		s, _ = decodeShard(sraw)
	}
	if s == nil || repositoryKey(s.Repository) != repositoryKey(repo) || s.Revision != rev {
		return nil, errors.New("This repository revision is not indexed.")
	}
	a.repoIndex.mu.Lock()
	for _, ed := range a.repoIndex.shelf.Editions {
		if shardName(ed) == key {
			a.repoIndex.rememberShard(key, s)
			break
		}
	}
	a.repoIndex.mu.Unlock()
	return s, nil
}
func knownRow(s *repoShard, q catalogQuery) (indexedDeclRow, bool) {
	for _, r := range s.Rows {
		if r.Name == q.Name && r.File == q.File && r.Line == q.Line {
			return r, true
		}
	}
	return indexedDeclRow{}, false
}
func (a *app) readRepoProof(ctx context.Context, d *document, q catalogQuery) (any, error) {
	s, e := a.shardAt(q.Repository, q.Revision)
	if e != nil {
		return nil, e
	}
	row, ok := knownRow(s, q)
	if !ok {
		return nil, errors.New("The theorem could not be located at this revision.")
	}
	rev, repo := s.Revision, s.Repository
	local := ""
	pin, locked := activePins(d)[repositoryKey(repo)]
	if locked && pin.Rev == rev {
		m := readDependencyManifest(filepath.Join(d.workspace, "lake-manifest.json"))
		local = filepath.Join(packagesDirectory(d.workspace, m), pin.Name)
	}
	key := digestSource(repo, rev, row.File)
	cache := a.readingCache()
	b := cache.get("sources", key, 4<<20)
	if b == nil {
		l, _ := repositoryLink(repo)
		original := filepath.Join(filepath.Dir(a.draftDir), "CatalogSources", digestSource(l.URL, rev)[:24], filepath.Base(l.Label))
		b = readSmall(filepath.Join(original, filepath.FromSlash(row.File)), 4<<20)
	}
	// Declarations are displayed from the recorded upstream commit. Edited package
	// checkouts must never silently substitute their text for a cited revision.
	if b == nil && local != "" {
		if blob, err := gitOutput(ctx, local, "show", rev+":"+row.File); err == nil && len(blob) <= 4<<20 {
			b = blob
		}
	}
	if b == nil {
		b, e = pinnedRaw(ctx, repo, rev, row.File)
		if e != nil {
			return nil, e
		}
		_ = cache.put(ctx, "sources", key, b)
	}
	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	if row.End > len(lines) {
		return nil, errors.New("The recorded source range is unavailable.")
	}
	code := strings.Join(lines[row.Line-1:row.End], "\n")
	statement := code
	if head, _, found := strings.Cut(statement, " :="); found {
		statement = head
	}
	available := false
	module := row.Module
	if local != "" && plainModule.MatchString(module) {
		actual := readSmall(filepath.Join(local, filepath.FromSlash(row.File)), 4<<20)
		available = actual != nil && strings.ReplaceAll(string(actual), "\r\n", "\n") == strings.Join(lines, "\n") && fileExists(filepath.Join(local, ".lake", "build", "lib", "lean", filepath.FromSlash(strings.TrimSuffix(row.File, ".lean")+".olean")))
	}
	return map[string]any{"code": code, "statement": clip(statement, 1600), "available": available, "url": pinnedSourceLink(repo, rev, row.File, row.Line, row.End)}, nil
}
