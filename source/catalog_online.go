package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var catalogHTTP = &http.Client{Timeout: 75 * time.Second}
var githubPath = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
var registryPart = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)
var catalogRevision = regexp.MustCompile(`^[0-9a-f]{40}$`)

type onlineHit struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Repository  string   `json:"repository"`
	Subjects    []string `json:"subjects"`
}

func catalogGet(ctx context.Context, address string) (*http.Response, error) {
	req, e := http.NewRequestWithContext(ctx, "GET", address, nil)
	if e != nil {
		return nil, e
	}
	req.Header.Set("User-Agent", "MIRA-Lean-Proof-Browser")
	resp, e := catalogHTTP.Do(req)
	if e != nil {
		return nil, e
	}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		return nil, fmt.Errorf("%s returned HTTP %d. The local proof and package catalogs remain available.", req.URL.Hostname(), resp.StatusCode)
	}
	return resp, nil
}

func onlineProofs(ctx context.Context, query string) ([]onlineHit, error) {
	words := queryWords(query)
	if len(words) == 0 {
		return []onlineHit{}, nil
	}
	if len(words) > 6 {
		words = words[:6]
	}
	values := url.Values{"q": {strings.Join(words, " ") + " in:name,description,readme language:Lean"}, "per_page": {"10"}}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	resp, e := catalogGet(ctx, "https://api.github.com/search/repositories?"+values.Encode())
	if e != nil {
		return nil, e
	}
	defer resp.Body.Close()
	var list struct {
		Items []struct {
			FullName    string `json:"full_name"`
			Description string
			Topics      []string
		}
	}
	if e = json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&list); e != nil {
		return nil, e
	}
	results := []onlineHit{}
	for _, p := range list.Items {
		if githubPath.MatchString(p.FullName) {
			tags := subjectMask(strings.Join(p.Topics, " ") + " " + p.FullName + " " + p.Description)
			results = append(results, onlineHit{Name: p.FullName, Description: clip(p.Description, 340), Repository: "https://github.com/" + p.FullName, Subjects: tags.ids()})
		}
	}
	return results, nil
}

// Expand the pinned source into a new private staging directory. Existing working copies keep their edits.
func unpackCatalogProject(archive *zip.Reader, dir string, stripRoot bool) error {
	if len(archive.File) > 40000 {
		return errors.New("This project has too many entries for an editable download. Choose Start reading to browse its source.")
	}
	// Keep regular in-archive file aliases usable on Windows without creating OS links.
	regular := make(map[string]*zip.File)
	for _, entry := range archive.File {
		if entry.Mode().IsRegular() {
			regular[entry.Name] = entry
		}
	}
	var size uint64
	for _, entry := range archive.File {
		rel, found := entry.Name, true
		if stripRoot {
			_, rel, found = strings.Cut(entry.Name, "/")
		}
		if !found || rel == "" {
			continue
		}
		name := filepath.FromSlash(strings.TrimSuffix(rel, "/"))
		if strings.Contains(rel, "\\") || !filepath.IsLocal(name) || strings.Contains(name, ":") {
			return errors.New("Invalid file path in the project archive.")
		}
		if entry.FileInfo().IsDir() {
			continue
		}
		if entry.Mode()&os.ModeSymlink != 0 {
			if entry.UncompressedSize64 > 4096 {
				continue
			}
			link, err := entry.Open()
			if err != nil {
				return err
			}
			data, err := io.ReadAll(io.LimitReader(link, 4097))
			if err = errors.Join(err, link.Close()); err != nil {
				return err
			}
			dest := string(data)
			if len(data) > 4096 || dest == "" || strings.ContainsRune(dest, 0) || strings.ContainsAny(dest, `\:`) || path.IsAbs(dest) {
				continue
			}
			resolved := path.Join(path.Dir(rel), dest)
			if !filepath.IsLocal(filepath.FromSlash(resolved)) {
				continue
			}
			if stripRoot {
				root, _, _ := strings.Cut(entry.Name, "/")
				resolved = root + "/" + resolved
			}
			entry = regular[resolved]
			if entry == nil {
				continue
			}
		} else if !entry.Mode().IsRegular() {
			continue
		}
		if entry.UncompressedSize64 > 128<<20 || size+entry.UncompressedSize64 > 512<<20 {
			return errors.New("This project exceeds the editable download size. Choose Start reading to browse its source.")
		}
		size += entry.UncompressedSize64
		target := filepath.Join(dir, name)
		if e := os.MkdirAll(filepath.Dir(target), 0700); e != nil {
			return e
		}
		reader, e := entry.Open()
		if e != nil {
			return e
		}
		out, e := os.OpenFile(target, os.O_EXCL|os.O_CREATE|os.O_WRONLY, 0600|(entry.Mode().Perm()&0100))
		if e != nil {
			reader.Close()
			return e
		}
		_, copyErr := io.Copy(out, reader)
		if e = errors.Join(copyErr, out.Close(), reader.Close()); e != nil {
			return e
		}
	}

	return nil
}
func fetchSourceArchive(ctx context.Context, address, directory, kind, label string) error {
	if isDirectory(directory) {
		return nil
	}
	parent := filepath.Dir(directory)
	if e := os.MkdirAll(parent, 0700); e != nil {
		return e
	}
	stage, e := os.MkdirTemp(parent, ".fetch-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(stage)
	f, e := os.CreateTemp(parent, ".source-*.zip")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	defer f.Close()
	resp, e := catalogGet(ctx, address)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	const limit = 128 << 20
	n, e := io.Copy(f, io.LimitReader(resp.Body, limit+1))
	if e != nil {
		return e
	}
	if n > limit {
		return errors.New("Project archive exceeds 128 MiB.")
	}
	if kind == "lean" {
		if n > 4<<20 {
			return errors.New("Lean source exceeds the editor file limit.")
		}
		name := filepath.Base(label)
		if !strings.HasSuffix(name, ".lean") || strings.ContainsAny(name, "/:\\") {
			return errors.New("Invalid Lean filename.")
		}
		if _, e = f.Seek(0, 0); e != nil {
			return e
		}
		data, e := io.ReadAll(f)
		if e != nil {
			return e
		}
		if e = os.WriteFile(filepath.Join(stage, name), data, 0600); e != nil {
			return e
		}
	} else {
		arc, e := zip.NewReader(f, n)
		if e != nil {
			return e
		}
		if e = unpackCatalogProject(arc, stage, kind == "repo"); e != nil {
			return e
		}
	}
	if _, e = discoverPlaces(stage, ""); e != nil {
		return e
	}
	if e = os.Rename(stage, directory); e != nil && !isDirectory(directory) {
		return e
	}
	return nil
}

func (a *app) openCatalogProject(ctx context.Context, c *proofCatalog, q catalogQuery, d *document) (any, error) {
	if !registryPart.MatchString(q.Owner) || !registryPart.MatchString(q.Name) || !catalogRevision.MatchString(q.Revision) {
		return nil, errors.New("Choose a recorded package revision.")
	}
	for _, p := range c.packages {
		if p.Name != q.Name || p.Owner != q.Owner {
			continue
		}
		for _, rev := range p.Builds {
			if rev != q.Revision {
				continue
			}
			repo := strings.TrimSuffix(strings.TrimPrefix(p.Repository, "https://github.com/"), ".git")
			if !githubPath.MatchString(repo) {
				break
			}
			root := filepath.Join(filepath.Dir(a.draftDir), "ProofProjects", p.Owner, rev, p.Name)
			pristine := filepath.Join(filepath.Dir(a.draftDir), "CatalogSources", digestSource(p.Repository, rev)[:24], p.Name)
			if err := fetchSourceArchive(ctx, "https://codeload.github.com/"+repo+"/zip/"+rev, pristine, "repo", p.Name); err != nil {
				return nil, err
			}
			if e := workingCopy(pristine, root); e != nil {
				return nil, e
			}
			if e := a.rememberCitation(citationOrigin{Root: root, Original: pristine, Repository: p.Repository, Revision: rev, DOI: preferredDOI(pristine)}); e != nil {
				return nil, e
			}
			places, e := discoverPlaces(root, "")
			if e != nil {
				return nil, e
			}
			if places[0].Type == "file" {
				n, e := loadDocument(places[0].local, false)
				if e != nil {
					return nil, e
				}
				return a.replaceDocument(d, n)
			}
			return a.openFolder(places[0].local, d)
		}
	}
	return nil, errors.New("The selected revision is outside the proof catalog.")
}
