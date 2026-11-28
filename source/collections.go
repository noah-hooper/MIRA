package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const communitySource = "https://leanprover-community.github.io/lean_projects.html"
const reservoirTree = "https://api.github.com/repos/leanprover/reservoir-index/git/trees/HEAD?recursive=1"
const reservoirSite = "https://reservoir.lean-lang.org"

var collectionKinds = []string{"Papers", "Community", "Packages", "Dependents"}

type collectionState struct {
	Following bool
	Automatic bool
	Baseline  bool
	Checked   time.Time
	Issue     string
	Seen      map[string]bool
	Rows      []directoryRecord
	Pending   []string
}
type collectionView struct {
	Following bool              `json:"following"`
	Automatic bool              `json:"automatic"`
	Ready     bool              `json:"ready"`
	Issue     string            `json:"issue,omitempty"`
	Added     []directoryRecord `json:"added,omitempty"`
}

func (a *app) collectionPath(kind string) string {
	return filepath.Join(a.repoDir(), "directory-"+kind+".json")
}
func (a *app) loadCollections() {
	x := &a.repoIndex
	x.collections = map[string]collectionState{}
	for _, k := range collectionKinds {
		var s collectionState
		if json.Unmarshal(readSmall(a.collectionPath(k), 24<<20), &s) == nil {
			x.collections[k] = s
		}
	}
}
func (a *app) collectionRows(kind string) []directoryRecord {
	a.initRepos()
	x := &a.repoIndex
	x.mu.RLock()
	defer x.mu.RUnlock()
	return x.collections[kind].Rows
}
func collectionViews(states map[string]collectionState) map[string]collectionView {
	out := map[string]collectionView{}
	for _, k := range collectionKinds {
		s := states[k]
		v := collectionView{Following: s.Following, Automatic: s.Automatic, Ready: s.Baseline, Issue: s.Issue}
		if len(s.Pending) > 0 {
			byID := map[string]directoryRecord{}
			for _, r := range s.Rows {
				byID[directoryIdentity(r)] = r
			}
			for _, id := range s.Pending {
				if r, ok := byID[id]; ok {
					v.Added = append(v.Added, r)
				}
			}
		}
		out[k] = v
	}
	return out
}
func directoryIdentity(r directoryRecord) string {
	id := strings.ToLower(r.ID)
	if r.Family == "Papers" {
		if i := strings.LastIndexByte(id, 'v'); i > 0 {
			id = id[:i]
		}
	}
	return id
}
func compareCollection(s collectionState, rows []directoryRecord) collectionState {
	known := mapsCopy(s.Seen)
	pending := append([]string(nil), s.Pending...)
	for _, r := range rows {
		key := directoryIdentity(r)
		if s.Baseline && !known[key] {
			pending = append(pending, key)
		}
		known[key] = true
	}
	s.Seen = known
	s.Rows = rows
	s.Pending = pending
	s.Baseline = true
	s.Issue = ""
	return s
}
func (a *app) changeCollection(ctx context.Context, kind, op string, enabled bool) error {
	x := &a.repoIndex
	x.mu.RLock()
	s := x.collections[kind]
	x.mu.RUnlock()
	switch op {
	case "unfollow":
		s.Following = false
		s.Automatic = false
		s.Baseline = false
		s.Seen = nil
		s.Pending = nil
		s.Issue = ""
	case "read":
		s.Pending = nil
	case "automatic":
		if !s.Following {
			return errors.New("Follow this directory first.")
		}
		s.Automatic = enabled
	case "follow", "check", "auto":
		if op == "follow" && s.Following {
			return nil
		}
		if op == "auto" && (!s.Automatic || time.Since(s.Checked) < 24*time.Hour) {
			return nil
		}
		if op != "follow" && !s.Following {
			return nil
		}
		s.Following = true
		var rows []directoryRecord
		var err error
		if kind == "Papers" {
			a.paperView()
			p := &a.papers
			p.mu.Lock()
			prior := p.snapshot
			p.mu.Unlock()
			var snap paperSnapshot
			snap, err = fetchPaperSnapshot(ctx, catalogHTTP, prior)
			if err == nil {
				rows = snap.Papers
				p.mu.Lock()
				if !snap.Checked.Before(p.snapshot.Checked) {
					p.install(snap)
					p.next = snap.Checked.Add(24 * time.Hour)
					p.offline = false
					if raw, e := json.Marshal(snap); e == nil && os.MkdirAll(filepath.Dir(a.paperCachePath()), 0700) == nil {
						_ = atomicPrivate(a.paperCachePath(), raw)
					}
				}
				p.mu.Unlock()
			}
		} else {
			rows, err = fetchCollection(ctx, kind)
		}
		s.Checked = time.Now()
		if err == nil && len(rows) == 0 {
			err = errors.New("The directory returned an empty listing.")
		}
		if err != nil {
			s.Issue = clip(err.Error(), 300)
		} else {
			s = compareCollection(s, rows)
		}
	default:
		return errors.New("Unknown directory action.")
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(a.repoDir(), 0700); err != nil {
		return err
	}
	if err = atomicPrivate(a.collectionPath(kind), raw); err != nil {
		return err
	}
	x.mu.Lock()
	x.collections[kind] = s
	x.mu.Unlock()
	return nil
}
func registryRecord(slug, kind string) (directoryRecord, bool) {
	owner, name, ok := strings.Cut(slug, "/")
	if !ok || !registryPart.MatchString(owner) || !registryPart.MatchString(name) {
		return directoryRecord{}, false
	}
	return directoryRecord{ID: "package:" + strings.ToLower(slug), Family: kind, Title: slug, URL: reservoirSite + "/@" + owner + "/" + name}, true
}

var communityCard = regexp.MustCompile(`(?is)<h5\b[^>]*class="[^"]*card-title[^"]*"[^>]*>(.*?)</h5>(.*?)<a\b([^>]*\bclass="[^"]*card-link[^"]*"[^>]*)>`)
var cardHref = regexp.MustCompile(`\bhref="([^"]+)"`)
var htmlTags = regexp.MustCompile(`<[^>]+>`)
var nuxtBundle = regexp.MustCompile(`href="(/_nuxt/[a-zA-Z0-9_.-]+\.js)"`)
var dependentName = regexp.MustCompile(`fullName:"([^"]+)"`)

func fetchCollection(ctx context.Context, kind string) ([]directoryRecord, error) {
	var out []directoryRecord
	switch kind {

	case "Community":
		raw, err := fetchBounded(ctx, communitySource, 4<<20)
		if err != nil {
			return nil, err
		}
		dirs, _ := directories()
		subdirs := map[string]string{}
		if dirs != nil {
			for _, r := range dirs.Records {
				if r.Family == kind {
					subdirs[r.ID] = r.Subdir
				}
			}
		}
		for _, card := range communityCard.FindAllSubmatch(raw, -1) {
			href := cardHref.FindSubmatch(card[3])
			if len(href) < 2 {
				continue
			}
			link, ok := repositoryLink(html.UnescapeString(string(href[1])))
			if !ok {
				continue
			}
			id := "community:" + strings.ToLower(link.Label)
			out = append(out, directoryRecord{ID: id, Family: kind, Title: strings.TrimSpace(html.UnescapeString(htmlTags.ReplaceAllString(string(card[1]), ""))), Code: link.URL, URL: communitySource, Subdir: subdirs[id]})
		}
	case "Packages":
		raw, err := fetchBounded(ctx, reservoirTree, 16<<20)
		if err != nil {
			return nil, err
		}
		var tree struct {
			Truncated bool
			Tree      []struct{ Path string }
		}
		if json.Unmarshal(raw, &tree) != nil || tree.Truncated {
			return nil, errors.New("Reservoir returned an incomplete package index.")
		}
		for _, e := range tree.Tree {
			if slug, ok := strings.CutSuffix(e.Path, "/metadata.json"); ok {
				if r, ok := registryRecord(slug, kind); ok {
					out = append(out, r)
				}
			}
		}
	case "Dependents":
		page, err := fetchBounded(ctx, reservoirSite+"/@leanprover-community/mathlib/dependents", 4<<20)
		if err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		for _, m := range nuxtBundle.FindAllSubmatch(page, 80) {
			path := string(m[1])
			if seen[path] {
				continue
			}
			seen[path] = true
			body := dependentListing(ctx, reservoirSite+path)
			for _, v := range dependentName.FindAllStringSubmatch(body, -1) {
				if r, ok := registryRecord(v[1], kind); ok {
					out = append(out, r)
				}
			}
			if len(out) > 0 {
				break
			}
		}
	default:
		return nil, errors.New("Unknown directory.")
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s returned no readable records. Try checking again later.", kind)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Title < out[j].Title })
	return out, nil
}

// New listings may predate the next bundled Reservoir build snapshot. Resolve their actual
// repository from registry metadata when the user opens one. A package name need not match its repository.
func resolveRegistryCode(ctx context.Context, id string) (directoryRecord, error) {
	slug := strings.TrimPrefix(id, "package:")
	r, ok := registryRecord(slug, "Packages")
	if !ok {
		return r, errors.New("Invalid package.")
	}
	parts := strings.Split(slug, "/")
	var meta struct {
		Sources []struct{ RepoURL, GitURL string }
	}
	err := readCatalogJSON(ctx, "https://raw.githubusercontent.com/leanprover/reservoir-index/HEAD/"+url.PathEscape(strings.ToLower(parts[0]))+"/"+url.PathEscape(strings.ToLower(parts[1]))+"/metadata.json", &meta)
	if err != nil {
		return r, err
	}
	for _, s := range meta.Sources {
		for _, address := range []string{s.RepoURL, s.GitURL} {
			if l, ok := repositoryLink(address); ok {
				r.Code = l.URL
				return r, nil
			}
		}
	}
	return r, errors.New("This package has no supported public source repository.")
}

// Reservoir publishes this list near the beginning of its package data bundle.
// Stop reading at the end of the list instead of downloading the entire registry.
func dependentListing(ctx context.Context, address string) string {
	resp, e := catalogGet(ctx, address)
	if e != nil {
		return ""
	}
	defer resp.Body.Close()
	reader := io.LimitReader(resp.Body, 6<<20)
	marker := []byte(`owner:"leanprover-community",fullName:"leanprover-community/mathlib"`)
	var window []byte
	phase := 0
	buffer := make([]byte, 32768)
	for {
		n, err := reader.Read(buffer)
		window = append(window, buffer[:n]...)
		if phase == 0 {
			if at := bytes.Index(window, marker); at >= 0 {
				window = window[at+len(marker):]
				phase++
			} else if len(window) > len(marker) {
				window = append([]byte(nil), window[len(window)-len(marker):]...)
			}
		}
		if phase == 1 {
			if at := bytes.Index(window, []byte("dependents:[")); at >= 0 {
				window = window[at+len("dependents:["):]
				phase++
			}
		}
		if phase == 2 {
			if at := bytes.IndexByte(window, ']'); at >= 0 {
				return string(window[:at])
			}
		}
		if err != nil {
			return ""
		}
	}
}
