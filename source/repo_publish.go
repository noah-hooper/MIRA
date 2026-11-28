package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"
)

const mathlibRepo = "https://github.com/leanprover-community/mathlib4"

type repoManifest struct {
	Version  int           `json:"version"`
	Editions []repoEdition `json:"editions"`
}

var releaseTag = regexp.MustCompile(`^v4\.[0-9]+\.[0-9]+$`)

// Publish immutable revision shards first and replace the manifest last.
// Only source data is read from upstream repositories.
func publishCatalog(ctx context.Context, out, source, repo, rev string, extras []string) error {
	if e := os.MkdirAll(out, 0755); e != nil {
		return e
	}
	manifestPath := filepath.Join(out, "manifest.json")
	stored := map[string]repoEdition{}
	var prior repoManifest
	if b, e := os.ReadFile(manifestPath); e == nil {
		if e = json.Unmarshal(b, &prior); e != nil {
			return e
		}
		for _, ed := range prior.Editions {
			stored[editionKey(ed)] = ed
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	save := func() error {
		m := repoManifest{Version: 1, Editions: []repoEdition{}}
		for _, ed := range stored {
			m.Editions = append(m.Editions, ed)
		}
		sort.Slice(m.Editions, func(i, j int) bool { return editionKey(m.Editions[i]) < editionKey(m.Editions[j]) })
		b, e := json.Marshal(m)
		if e != nil {
			return e
		}
		return atomicPrivate(manifestPath, b)
	}
	emit := func(s *repoShard) error {
		b, e := packShard(s)
		if e != nil {
			return e
		}
		if e = atomicPrivate(filepath.Join(out, shardName(s.repoEdition)), b); e != nil {
			return e
		}
		stored[editionKey(s.repoEdition)] = s.repoEdition
		return nil
	}
	if source != "" {
		link, ok := repositoryLink(repo)
		if !ok || !catalogRevision.MatchString(rev) {
			return errors.New("Supply a public repository and its exact commit.")
		}
		s, e := indexRepoTree(ctx, os.DirFS(source), repoEdition{Repository: link.URL, Revision: rev, Date: time.Now().UTC().Format(time.RFC3339)})
		if e != nil {
			return e
		}
		if e = emit(s); e != nil {
			return e
		}
		return save()
	}
	targets := map[string]repoEdition{}
	add := func(ed repoEdition) { targets[editionKey(ed)] = ed }
	// Previously published repositories continue to receive updates even if a directory changes.
	for _, previous := range stored {
		if previous.Release == "" {
			add(repoEdition{Repository: previous.Repository})
		}
	}
	catalog, err := loadCatalog()
	if err != nil {
		return err
	}
	dir, err := directories()
	if err != nil {
		return err
	}
	addURL := func(raw string) {
		if l, ok := repositoryLink(raw); ok && repositoryKey(l.URL) != mathlibRepo {
			add(repoEdition{Repository: l.URL})
		}
	}
	for _, p := range dir.Records {
		if p.Family == "Community" {
			addURL(p.Code)
		}
	}
	for _, p := range catalog.packages {
		addURL(p.Repository)
	}
	papers, e := fetchPaperSnapshot(ctx, catalogHTTP, paperSnapshot{})
	if e != nil {
		fmt.Fprintln(os.Stderr, "Paper directory:", e)
		papers.Papers = dir.Records
	}
	for _, p := range papers.Papers {
		if l, ok := repositoryLink(p.Code); ok && repositoryKey(l.URL) != repositoryKey(mathlibRepo) {
			add(repoEdition{Repository: l.URL})
		}
	}
	for _, raw := range extras {
		if l, ok := repositoryLink(raw); ok {
			add(repoEdition{Repository: l.URL})
		} else {
			return errors.New("Unsupported repository: " + raw)
		}
	}
	// Stable releases are separate editions. Older published releases remain available.
	var tags []struct {
		Name   string
		Commit struct{ SHA string }
	}
	if e = readCatalogJSON(ctx, "https://api.github.com/repos/leanprover-community/mathlib4/tags?per_page=100", &tags); e != nil {
		fmt.Fprintln(os.Stderr, "Mathlib tags:", e)
	}
	for _, tag := range tags {
		if releaseTag.MatchString(tag.Name) && catalogRevision.MatchString(tag.Commit.SHA) {
			add(repoEdition{Repository: mathlibRepo, Revision: tag.Commit.SHA, Release: tag.Name})
		}
	}
	keys := make([]string, 0, len(targets))
	for k := range targets {
		keys = append(keys, k)
	}
	// Rotate through large registries in bounded batches. The next scheduled
	// run resumes with the repositories that have waited longest.
	checked := map[string]int64{}
	stateFile := filepath.Join(out, ".publisher-state.json")
	if data, err := os.ReadFile(stateFile); err == nil {
		if err = json.Unmarshal(data, &checked); err != nil {
			return err
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if checked[a] != checked[b] {
			return checked[a] < checked[b]
		}
		if (targets[a].Release != "") != (targets[b].Release != "") {
			return targets[a].Release != ""
		}
		return a < b
	})
	if len(keys) > 64 {
		keys = keys[:64]
	}
	var failures int
	for _, key := range keys {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		ed := targets[key]
		previous := stored[key]
		link, _ := repositoryLink(ed.Repository)
		itemCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		_, ed.Revision, e = repoDownload(itemCtx, link, ed.Revision)
		if e == nil && (ed.Revision != previous.Revision || !fileExists(filepath.Join(out, shardName(previous)))) {
			var s *repoShard
			s, e = remoteEdition(itemCtx, ed)
			if e == nil {
				e = emit(s)
			}
		}
		cancel()
		if e != nil {
			failures++
			if previous.Revision != "" {
				previous.Issue = "Latest revision could not be indexed"
				stored[key] = previous
			}
			fmt.Fprintln(os.Stderr, link.URL, e)
		} else if current := stored[key]; current.Issue != "" {
			current.Issue = ""
			stored[key] = current
		}
		checked[key] = time.Now().Unix()
		state, err := json.Marshal(checked)
		if err != nil {
			return err
		}
		if err = atomicPrivate(stateFile, state); err != nil {
			return err
		}
		if e = save(); e != nil {
			return e
		}
	}
	if failures > 0 {
		return fmt.Errorf("%d repositories could not be updated; successful indexes have been published", failures)
	}
	return nil
}

// Keep GitHub API credentials on its API host when the publisher runs in CI.
type publisherTransport struct{ token string }

func (p publisherTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme == "https" && r.URL.Host == "api.github.com" && p.token != "" {
		r = r.Clone(r.Context())
		r.Header.Set("Authorization", "Bearer "+p.token)
	}
	return http.DefaultTransport.RoundTrip(r)
}
