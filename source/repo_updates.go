package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

type repoOffer struct {
	Repository  string `json:"repository"`
	Revision    string `json:"revision"`
	Release     string `json:"release,omitempty"`
	Previous    string `json:"previous,omitempty"`
	Description string `json:"description,omitempty"`
}

func newerRelease(a, b string) bool {
	var am, an, ap, bm, bn, bp int
	fmt.Sscanf(a, "v%d.%d.%d", &am, &an, &ap)
	fmt.Sscanf(b, "v%d.%d.%d", &bm, &bn, &bp)
	if am != bm {
		return am > bm
	}
	if an != bn {
		return an > bn
	}
	return ap > bp
}
func (a *app) installedEdition(repo string) repoEdition {
	x := &a.repoIndex
	x.mu.RLock()
	defer x.mu.RUnlock()
	if repo != mathlibRepo {
		return x.shelf.Editions[editionKey(repoEdition{Repository: repo})]
	}
	current := repoEdition{Repository: repo, Release: "v" + workedProof.Version, Revision: workedProof.Commit, Toolchain: "leanprover/lean4:v" + workedProof.Version}
	for _, ed := range x.shelf.Editions {
		if repositoryKey(ed.Repository) == repo && newerRelease(ed.Release, current.Release) {
			current = ed
		}
	}
	return current
}
func (a *app) checkRepository(ctx context.Context, repo string) error {
	old := a.installedEdition(repo)
	offer := repoOffer{Repository: repo, Previous: old.Revision}
	if repo == mathlibRepo {
		var release struct {
			Tag               string `json:"tag_name"`
			Name              string
			Draft, Prerelease bool
		}
		if err := readCatalogJSON(ctx, "https://api.github.com/repos/leanprover-community/mathlib4/releases/latest", &release); err != nil {
			return err
		}
		if !releaseTag.MatchString(release.Tag) || release.Draft || release.Prerelease {
			return errors.New("No stable mathlib release was returned.")
		}
		if newerRelease(release.Tag, old.Release) {
			var commit struct{ SHA string }
			if err := readCatalogJSON(ctx, "https://api.github.com/repos/leanprover-community/mathlib4/commits/"+url.PathEscape(release.Tag), &commit); err != nil {
				return err
			}
			if !catalogRevision.MatchString(commit.SHA) {
				return errors.New("Invalid release revision.")
			}
			offer.Revision, offer.Release, offer.Description = commit.SHA, release.Tag, old.Release+" → "+release.Tag
		}
	} else {
		link, ok := repositoryLink(repo)
		if !ok {
			return errors.New("Invalid repository.")
		}
		_, sha, err := repoDownload(ctx, link, "")
		if err != nil {
			return err
		}
		if sha != old.Revision {
			offer.Revision = sha
			offer.Description = "First catalog download"
			if old.Revision != "" {
				offer.Description = old.Revision[:8] + " → " + sha[:8]
			}
		}
	}
	x := &a.repoIndex
	x.mu.Lock()
	defer x.mu.Unlock()
	if offer.Revision == "" {
		delete(x.shelf.Offers, repo)
	} else {
		x.shelf.Offers[repo] = offer
	}
	return a.saveShelf()
}
func indexedPath(name string) bool {
	if !fs.ValidPath(name) || strings.ContainsAny(name, "\\:") || !strings.HasSuffix(name, ".lean") {
		return false
	}
	for _, s := range strings.Split(name, "/") {
		if strings.HasPrefix(s, ".") || s == "node_modules" || s == "build" || s == "lake-packages" {
			return false
		}
	}
	return true
}

// The GitHub compare response reports at most 300 changed files. Incomplete
// comparisons and rewritten histories require a complete snapshot.
func (a *app) incrementalEdition(ctx context.Context, old repoEdition, ed repoEdition) (*repoShard, error) {
	u, _ := url.Parse(ed.Repository)
	if old.Revision == "" || u.Host != "github.com" {
		return nil, nil
	}
	endpoint := "https://api.github.com/repos" + u.Path + "/compare/" + old.Revision + "..." + ed.Revision + "?per_page=1"
	raw, e := fetchBounded(ctx, endpoint, 16<<20)
	if e != nil {
		if strings.Contains(e.Error(), "HTTP 404") || strings.Contains(e.Error(), "HTTP 409") || strings.Contains(e.Error(), "HTTP 422") || strings.Contains(e.Error(), "exceeds size limit") {
			return nil, nil
		}
		return nil, e
	}
	var diff struct {
		Status string
		Base   struct{ SHA string } `json:"merge_base_commit"`
		Files  []struct {
			Filename, Status string
			Previous         string `json:"previous_filename"`
		}
	}
	if err := json.Unmarshal(raw, &diff); err != nil {
		return nil, err
	}
	if diff.Status != "ahead" || diff.Base.SHA != old.Revision || diff.Files == nil || len(diff.Files) >= 300 {
		return nil, nil
	}
	touched := map[string]bool{}
	var additions []indexedDeclRow
	ed.Toolchain = old.Toolchain
	bytesRead := 0
	for _, f := range diff.Files {
		if f.Filename == "lean-toolchain" || f.Previous == "lean-toolchain" {
			ed.Toolchain = ""
			if f.Filename == "lean-toolchain" && f.Status != "removed" {
				b, err := fetchBounded(ctx, "https://raw.githubusercontent.com"+u.Path+"/"+ed.Revision+"/lean-toolchain", 4096)
				if err != nil {
					return nil, err
				}
				ed.Toolchain = strings.TrimSpace(string(b))
			}
		}
		switch f.Status {
		case "added", "modified", "removed", "renamed", "copied", "changed":
		default:
			return nil, nil
		}
		if f.Status == "renamed" && indexedPath(f.Previous) {
			touched[f.Previous] = true
		}
		if !indexedPath(f.Filename) {
			continue
		}
		touched[f.Filename] = true
		if f.Status == "removed" {
			continue
		}
		b, err := pinnedRaw(ctx, ed.Repository, ed.Revision, f.Filename)
		if err != nil {
			return nil, err
		}
		bytesRead += len(b)
		if bytesRead > 64<<20 {
			return nil, errors.New("Changed files exceed 64 MiB.")
		}
		additions = append(additions, declsInFile(f.Filename, b)...)
	}
	s := &repoShard{repoEdition: ed}
	if old.Revision == workedProof.Commit && ed.Repository == mathlibRepo {
		c, err := loadCatalog()
		if err != nil {
			return nil, err
		}
		for _, r := range c.theorems {
			file := strings.ReplaceAll(r.Module, ".", "/") + ".lean"
			if !touched[file] {
				s.Rows = append(s.Rows, indexedDeclRow{Name: r.Name, Module: r.Module, File: file, Line: r.Line, End: r.End, Summary: r.Summary, fields: r.subjects})
			}
		}
	} else {
		prior, err := a.shardAt(ed.Repository, old.Revision)
		if err != nil {
			return nil, nil
		}
		for _, r := range prior.Rows {
			if !touched[r.File] {
				s.Rows = append(s.Rows, r)
			}
		}
	}
	s.Rows = append(s.Rows, additions...)
	sort.SliceStable(s.Rows, func(i, j int) bool {
		a, b := s.Rows[i], s.Rows[j]
		if a.File != b.File {
			return a.File < b.File
		}
		return a.Line < b.Line
	})
	s.Count = len(s.Rows)
	return s, nil
}
func (a *app) applyRepository(ctx context.Context, repo, rev string) error {
	x := &a.repoIndex
	x.mu.RLock()
	offer, found := x.shelf.Offers[repo]
	x.mu.RUnlock()
	if !found || rev != offer.Revision {
		return errors.New("The offered revision changed. Check for updates again.")
	}
	old := a.installedEdition(repo)
	ed := repoEdition{Repository: repo, Release: offer.Release, Revision: rev, Date: time.Now().UTC().Format(time.RFC3339)}
	if old.Revision != rev {
		shard, err := a.incrementalEdition(ctx, old, ed)
		if err != nil {
			return err
		}
		if shard == nil {
			shard, err = remoteEdition(ctx, ed)
			if err != nil {
				return err
			}
		}
		raw, err := packShard(shard)
		if err != nil {
			return err
		}
		if err = a.installShard(shard, raw); err != nil {
			return err
		}
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	delete(x.shelf.Offers, repo)
	return a.saveShelf()
}
func (a *app) repoAction(r *http.Request) (any, error) {
	var q struct {
		Action, Repository, Revision, Collection string
		Enabled                                  bool
	}
	if err := decode(r, &q); err != nil {
		return nil, err
	}
	a.initRepos()
	x := &a.repoIndex
	if q.Action == "list" {
		return a.repoCoverage(), nil
	}
	x.update.Lock()
	defer x.update.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Minute)
	defer cancel()
	if q.Collection != "" {
		valid := false
		for _, k := range collectionKinds {
			if k == q.Collection {
				valid = true
			}
		}
		if !valid {
			return nil, errors.New("Unknown directory.")
		}
		if err := a.changeCollection(ctx, q.Collection, q.Action, q.Enabled); err != nil {
			return nil, err
		}
		return a.repoCoverage(), nil
	}
	key := ""
	if q.Repository != "" {
		link, ok := repositoryLink(q.Repository)
		if !ok {
			return nil, errors.New("Choose a supported public repository.")
		}
		key = repositoryKey(link.URL)
	}
	x.mu.RLock()
	start := x.generation
	x.mu.RUnlock()
	switch q.Action {
	case "follow", "unfollow", "automatic":
		if key == "" {
			return nil, errors.New("Select a repository.")
		}
		x.mu.Lock()
		switch q.Action {
		case "follow":
			x.shelf.Follow[key] = true
			delete(x.shelf.Ignored, key)
		case "unfollow":
			delete(x.shelf.Follow, key)
			delete(x.shelf.Automatic, key)
			delete(x.shelf.Offers, key)
			delete(x.shelf.Issues, key)
			x.shelf.Ignored[key] = true
		case "automatic":
			if !x.shelf.Follow[key] {
				x.mu.Unlock()
				return nil, errors.New("Follow this repository first.")
			}
			x.shelf.Automatic[key] = q.Enabled
		}
		err := a.saveShelf()
		x.mu.Unlock()
		if err != nil {
			return nil, err
		}
	case "apply":
		if key == "" {
			return nil, errors.New("Select an update.")
		}
		err := a.applyRepository(ctx, key, q.Revision)
		if e := a.trackResult(key, err); e != nil {
			return nil, e
		}
		if err != nil {
			return nil, err
		}
	case "check", "auto":
		if key == "" {
			for _, k := range collectionKinds {
				if err := a.changeCollection(ctx, k, q.Action, false); err != nil {
					return nil, err
				}
			}
		}
		x.mu.RLock()
		var targets []string
		for repo := range x.shelf.Follow {
			if key != "" && repo != key {
				continue
			}
			if q.Action == "auto" && (!x.shelf.Automatic[repo] || time.Since(x.shelf.Last[repo]) < 24*time.Hour) {
				continue
			}
			targets = append(targets, repo)
		}
		x.mu.RUnlock()
		sort.Strings(targets)
		for _, repo := range targets {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			err := a.checkRepository(ctx, repo)
			if err == nil && q.Action == "auto" {
				x.mu.RLock()
				offer := x.shelf.Offers[repo]
				x.mu.RUnlock()
				if offer.Revision != "" {
					err = a.applyRepository(ctx, repo, offer.Revision)
				}
			}
			if e := a.trackResult(repo, err); e != nil {
				return nil, e
			}
		}
	default:
		return nil, errors.New("Unknown repository action.")
	}
	out := a.repoCoverage()
	x.mu.RLock()
	out["changed"] = x.generation != start
	x.mu.RUnlock()
	return out, nil
}
