package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gofrs/flock"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

// Bookmarks are shared across this user's workspaces. Use stable catalog identities,
// and capture local paths from the active document rather than from a browser request.
type bookmarkItem struct {
	Edition     string `json:"edition,omitempty"`
	File        string `json:"file,omitempty"`
	ID          string `json:"id,omitempty"`
	Name        string `json:"name,omitempty"`
	Title       string `json:"title,omitempty"`
	Module      string `json:"module,omitempty"`
	Owner       string `json:"owner,omitempty"`
	Revision    string `json:"revision,omitempty"`
	Repository  string `json:"repository,omitempty"`
	URL         string `json:"url,omitempty"`
	Code        string `json:"code,omitempty"`
	Family      string `json:"family,omitempty"`
	Authors     string `json:"authors,omitempty"`
	Tags        string `json:"tags,omitempty"`
	Date        string `json:"date,omitempty"`
	Description string `json:"description,omitempty"`
	Toolchain   string `json:"toolchain,omitempty"`
	Start       int    `json:"start,omitempty"`
	Line        int    `json:"line,omitempty"`
	End         int    `json:"end,omitempty"`
	Compatible  bool   `json:"compatible,omitempty"`
}
type bookmark struct {
	Key    string       `json:"key"`
	Folder string       `json:"folder"`
	Kind   string       `json:"kind"`
	Title  string       `json:"title"`
	Item   bookmarkItem `json:"item"`
	Path   string       `json:"path,omitempty"`
	Line   int          `json:"line,omitempty"`
}
type bookmarkShelf struct {
	Folders []string   `json:"folders"`
	Entries []bookmark `json:"entries"`
}

func folderParts(s string) ([]string, error) {
	if s == "" {
		return nil, nil
	}
	parts := strings.Split(s, "/")
	if len(parts) > 12 || len(s) > 500 {
		return nil, errors.New("Choose a shorter folder name.")
	}
	out := []string{}
	for i, v := range parts {
		v = strings.TrimSpace(v)
		if v == "" || v == "." || v == ".." || len(v) > 100 || strings.ContainsAny(v, "\\\r\n\t\x00") {
			return nil, errors.New("Use a name for each folder, separated by /.")
		}
		parts[i] = v
		out = append(out, strings.Join(parts[:i+1], "/"))
	}
	return out, nil
}
func (a *app) bookmarksRequest(r *http.Request) (any, error) {
	var q struct {
		Doc, Action, Key, Folder, Kind, Title string
		Item                                  bookmarkItem
		Line                                  int
	}
	if e := decode(r, &q); e != nil {
		return nil, e
	}
	p := filepath.Join(filepath.Dir(a.draftDir), "bookmarks.json")
	lock := flock.New(p + ".lock")
	ok, e := lock.TryLockContext(r.Context(), 30*time.Millisecond)
	if e != nil || !ok {
		return nil, errors.New("Bookmarks are in use. Try again.")
	}
	defer lock.Unlock()
	s := bookmarkShelf{Folders: []string{}, Entries: []bookmark{}}
	data, e := os.ReadFile(p)
	if e == nil {
		if e = json.Unmarshal(data, &s); e != nil {
			return nil, errors.New("The saved bookmarks could not be read.")
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	if q.Action == "list" {
		return s, nil
	}
	idx := slices.IndexFunc(s.Entries, func(b bookmark) bool { return b.Key == q.Key })
	if q.Action == "open" {
		if idx < 0 || s.Entries[idx].Kind != "file" {
			return nil, errors.New("Choose a saved file.")
		}
		d, e := a.document(q.Doc)
		if e != nil {
			return nil, e
		}
		next, e := loadDocument(s.Entries[idx].Path, false)
		if e != nil {
			return nil, fmt.Errorf("The saved file could not be opened: %w", e)
		}
		return a.replaceDocument(d, next)
	}
	folders, e := folderParts(q.Folder)
	if e != nil {
		return nil, e
	}
	folder := ""
	if len(folders) > 0 {
		folder = folders[len(folders)-1]
	}
	if q.Action != "remove" {
		for _, f := range folders {
			if !slices.Contains(s.Folders, f) {
				s.Folders = append(s.Folders, f)
			}
		}
		sort.Strings(s.Folders)
	}
	switch q.Action {
	case "folder":
		if folder == "" {
			return nil, errors.New("Enter a folder name.")
		}
	case "remove":
		if idx < 0 {
			return s, nil
		}
		s.Entries = slices.Delete(s.Entries, idx, idx+1)
	case "move":
		if idx < 0 {
			return nil, errors.New("This bookmark has been removed.")
		}
		s.Entries[idx].Folder = folder
		if q.Title != "" {
			s.Entries[idx].Title = q.Title
		}
	case "save":
		b := bookmark{Folder: folder, Kind: q.Kind, Item: q.Item, Title: strings.TrimSpace(q.Title)}
		switch q.Kind {
		case "reader-location":
			link, ok := repositoryLink(q.Item.Repository)
			if !ok || link.URL != q.Item.Repository || !catalogRevision.MatchString(q.Item.Revision) || !fs.ValidPath(q.Item.File) || strings.Contains(q.Item.File, "\\\\") || !strings.HasSuffix(q.Item.File, ".lean") || q.Item.Module == "" || q.Item.Line < 1 {
				return nil, errors.New("Choose a revision and line in the proof reader.")
			}
			b.Key = digestSource("reader-location", link.URL, q.Item.Revision, q.Item.File, fmt.Sprint(q.Item.Line))
		case "repository-proof":
			sh, e := a.shardAt(q.Item.Repository, q.Item.Revision)
			if e != nil {
				return nil, e
			}
			if _, ok := knownRow(sh, catalogQuery{Name: q.Item.Name, File: q.Item.File, Line: q.Item.Line}); !ok {
				return nil, errors.New("Select an indexed theorem.")
			}
			b.Key = digestSource(q.Item.Repository, q.Item.Revision, q.Item.File, fmt.Sprint(q.Item.Line))
		case "proof":
			c, e := loadCatalog()
			if e != nil {
				return nil, e
			}
			row, ok := c.namedTheorem(q.Item.Name)
			if !ok {
				return nil, errors.New("Choose a catalog theorem.")
			}
			b.Item.Repository, b.Item.Revision = mathlibRepo, workedProof.Commit
			b.Item.File, b.Item.Module, b.Item.Line = moduleFile(row.Module), row.Module, row.Line
			b.Key = "proof:" + q.Item.Name
		case "directory":
			if q.Item.ID == "" {
				return nil, errors.New("Choose a paper or project.")
			}
			b.Key = "directory:" + q.Item.ID
		case "project":
			if _, ok := repositoryLink(q.Item.Repository); !ok {
				return nil, errors.New("Choose a project repository.")
			}
			b.Key = "project:" + repositoryKey(q.Item.Repository)
			if q.Item.Repository == shortGRHRepo && (q.Item.Edition == "grh" || q.Item.Edition == "grh-compact") {
				b.Key += "#" + q.Item.Edition
			}
		case "package", "online":
			b.Key = q.Kind + ":" + q.Item.Owner + "/" + q.Item.Name + "@" + q.Item.Revision
		case "file":
			d, e := a.document(q.Doc)
			if e != nil {
				return nil, e
			}
			if d.originalSample || d.virtual || !fileExists(d.path) {
				return nil, errors.New("Save this file before bookmarking it.")
			}
			b.Path = d.path
			b.Line = max(1, q.Line)
			b.Key = fmt.Sprintf("file:%s#%d", d.path, b.Line)
		default:
			return nil, errors.New("Unknown bookmark type.")
		}
		if b.Title == "" {
			b.Title = q.Item.Name
		}
		if b.Title == "" || len(b.Title) > 1000 || len(b.Key) > 5000 {
			return nil, errors.New("Choose a shorter bookmark name.")
		}
		i := slices.IndexFunc(s.Entries, func(old bookmark) bool { return old.Key == b.Key })
		if i >= 0 {
			s.Entries[i] = b
		} else {
			s.Entries = append(s.Entries, b)
		}
	default:
		return nil, errors.New("Unknown bookmark action.")
	}
	raw, e := json.Marshal(s)
	if e == nil {
		e = atomicPrivate(p, raw)
	}
	return s, e
}
