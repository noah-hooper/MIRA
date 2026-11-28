package main

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

type contentEntry struct {
	Path     string `json:"path"`
	Name     string `json:"name,omitempty"`
	Title    string `json:"title"`
	Kind     string `json:"kind"`
	Line     int    `json:"line"`
	subjects subjects
}
type fileContents struct {
	size      int64
	changed   time.Time
	draftTime time.Time
	rows      []contentEntry
}

var indexedDecl = regexp.MustCompile(`^(?:@\[[^\]]*\]\s*)*(?:(?:public|private|protected|noncomputable|unsafe|partial|nonrec|local)\s+)*(theorem|lemma|def|abbrev|instance|structure|class|inductive|axiom|opaque)\s+([\pL_«][\pL\pM\pN_'!?.»«]*)`)
var sectionCommand = regexp.MustCompile(`^(?:(?:public|noncomputable|meta)\s+)*(namespace|section|end)(?:\s+([^\s]+))?\s*$`)

func indexContents(path, src string) []contentEntry {
	rows := []contentEntry{{Path: path, Title: strings.TrimSuffix(filepath.Base(path), ".lean"), Kind: "file", Line: 1}}
	fileSubjects := moduleSubjectMask(filepath.ToSlash(path))
	seenHeading := false
	var ns, scopes []string
	var docs strings.Builder
	depth := 0
	isDoc, moduleDoc, quoted := false, false, false
	headingLine := 0
	pending := ""
	for i, line := range strings.Split(src, "\n") {
		var code strings.Builder
		for j := 0; j < len(line); {
			if depth > 0 {
				if strings.HasPrefix(line[j:], "/-") {
					depth++
					j += 2
					continue
				}
				if strings.HasPrefix(line[j:], "-/") {
					depth--
					j += 2
					if depth == 0 && (isDoc || moduleDoc) {
						if isDoc {
							pending = clip(strings.Join(strings.Fields(docs.String()), " "), 230)
						}
						if moduleDoc {
							for k, l := range strings.Split(docs.String(), "\n") {
								l = strings.TrimSpace(l)
								if !strings.HasPrefix(l, "#") {
									continue
								}
								heading := strings.TrimSpace(strings.TrimLeft(l, "#"))
								if heading == "" {
									continue
								}
								if !seenHeading {
									rows[0].Title = heading
									rows[0].Line = headingLine + k
									seenHeading = true
								} else {
									rows = append(rows, contentEntry{path, "", heading, "heading", headingLine + k, 0})
								}
							}
						}
						isDoc, moduleDoc = false, false
						docs.Reset()
					}
					continue
				}
				if depth == 1 && (isDoc || moduleDoc) {
					docs.WriteByte(line[j])
				}
				j++
				continue
			}
			if quoted {
				if line[j] == '\\' && j+1 < len(line) {
					j += 2
					continue
				}
				if line[j] == '"' {
					quoted = false
				}
				j++
				continue
			}
			if strings.HasPrefix(line[j:], "--") {
				break
			}
			if strings.HasPrefix(line[j:], "/-") {
				isDoc = strings.HasPrefix(line[j:], "/--")
				moduleDoc = strings.HasPrefix(line[j:], "/-!")
				depth = 1
				headingLine = i + 1
				docs.Reset()
				j += 2
				if isDoc || moduleDoc {
					j++
				}
				continue
			}
			if line[j] == '"' {
				quoted = true
				code.WriteByte(' ')
				j++
				continue
			}
			code.WriteByte(line[j])
			j++
		}
		if depth > 0 && (isDoc || moduleDoc) {
			docs.WriteByte('\n')
		}
		s := strings.TrimSpace(code.String())
		if m := importHeader.FindStringSubmatch(s); m != nil {
			fileSubjects |= moduleSubjectMask(m[1])
		}
		if m := sectionCommand.FindStringSubmatch(s); m != nil {
			switch m[1] {
			case "namespace":
				scopes = append(scopes, "ns")
				ns = append(ns, m[2])
			case "section":
				scopes = append(scopes, "section")
			case "end":
				if k := len(scopes); k > 0 {
					if scopes[k-1] == "ns" && len(ns) > 0 {
						ns = ns[:len(ns)-1]
					}
					scopes = scopes[:k-1]
				}
			}
			pending = ""
			continue
		}
		if m := indexedDecl.FindStringSubmatch(s); m != nil {
			n := m[2]
			if strings.HasPrefix(n, "_root_.") {
				n = strings.TrimPrefix(n, "_root_.")
			} else if len(ns) > 0 {
				n = strings.Join(ns, ".") + "." + n
			}
			title := pending
			if title == "" {
				title = n
			}
			rows = append(rows, contentEntry{path, n, title, m[1], i + 1, 0})
			pending = ""
		} else if s != "" && !strings.HasPrefix(s, "@[") {
			pending = ""
		}
	}
	fileSubjects |= subjectMask(rows[0].Title)
	for i := range rows {
		rows[i].subjects = fileSubjects | subjectMask(rows[i].Title+" "+rows[i].Name)
		rows[0].subjects |= rows[i].subjects
	}
	return rows
}

func (a *app) contentsRequest(r *http.Request) (any, error) {
	var q struct {
		Doc, Query, Source, Subject string
		Offset                      int
	}
	if e := decode(r, &q); e != nil {
		return nil, e
	}
	d, e := a.document(q.Doc)
	if e != nil {
		return nil, e
	}
	if len(q.Source) > 4<<20 || len(q.Query) > 1200 || q.Offset < 0 || q.Offset > 1000000 {
		return nil, errors.New("Invalid contents search.")
	}
	filter, ok := subjectIDs[q.Subject]
	if !ok {
		return nil, errors.New("Unknown math subject.")
	}
	a.contentsMu.Lock()
	defer a.contentsMu.Unlock()
	if a.contentsRoot != d.workspace || a.contentsCache == nil {
		a.contentsRoot = d.workspace
		a.contentsCache = map[string]fileContents{}
	}
	words := strings.Fields(strings.ToLower(strings.TrimSpace(q.Query)))
	hits := []contentEntry{}
	add := func(entries []contentEntry) {
		for _, entry := range entries {
			if !entry.subjects.matches(filter) || (len(words) == 0 && entry.Kind != "file") {
				continue
			}
			hay := strings.ToLower(entry.Title + " " + entry.Name + " " + entry.Path)
			matches := true
			for _, w := range words {
				if !strings.Contains(hay, w) {
					matches = false
					break
				}
			}
			if matches {
				hits = append(hits, entry)
			}
		}
	}
	partial := false
	if d.workspace == "" {
		add(indexContents(d.name, q.Source))
	} else {
		// Drafts have a content-addressed filename. A changed draft directory invalidates the cached view.
		draftDirInfo, _ := os.Stat(a.draftDir)
		var dt time.Time
		if draftDirInfo != nil {
			dt = draftDirInfo.ModTime()
		}
		err := filepath.WalkDir(d.workspace, func(p string, v fs.DirEntry, err error) error {
			if r.Context().Err() != nil {
				return r.Context().Err()
			}
			if err != nil {
				partial = true
				return nil
			}
			if v.IsDir() {
				if p != d.workspace && (strings.HasPrefix(v.Name(), ".") || v.Name() == "node_modules" || v.Name() == "build" || v.Name() == "lake-packages") {
					return filepath.SkipDir
				}
				return nil
			}
			if !v.Type().IsRegular() || !strings.HasSuffix(v.Name(), ".lean") {
				return nil
			}
			rel, _ := filepath.Rel(d.workspace, p)
			rel = filepath.ToSlash(rel)
			if filepath.Clean(p) == filepath.Clean(d.path) {
				add(indexContents(rel, q.Source))
				return nil
			}
			info, err := v.Info()
			if err != nil || info.Size() > 4<<20 {
				partial = true
				return nil
			}
			item, has := a.contentsCache[p]
			if has && item.size == info.Size() && item.changed.Equal(info.ModTime()) && item.draftTime.Equal(dt) {
				add(item.rows)
				return nil
			}
			data := readSmall(p, 4<<20)
			if data == nil {
				partial = true
				return nil
			}
			src := strings.ReplaceAll(strings.TrimPrefix(string(data), "\ufeff"), "\r\n", "\n")
			other := &document{path: p, original: src, text: src}
			a.restoreBaseline(other)
			var saved draft
			if json.Unmarshal(readSmall(a.draftFile(other), 20<<20), &saved) == nil {
				src = saved.Source
			}
			rows := indexContents(rel, src)
			a.contentsCache[p] = fileContents{info.Size(), info.ModTime(), dt, rows}
			add(rows)
			return nil
		})
		if err != nil && !errors.Is(err, context.Canceled) {
			return nil, err
		}
		if r.Context().Err() != nil {
			return nil, r.Context().Err()
		}
	}
	if len(words) > 0 {
		query := strings.Join(words, " ")
		score := func(x contentEntry) int {
			title, name := strings.ToLower(x.Title), strings.ToLower(x.Name)
			switch {
			case name == query || title == query:
				return 0
			case x.Kind == "file" && strings.Contains(title, query):
				return 1
			case strings.Contains(name, query) || strings.Contains(title, query):
				return 2
			default:
				return 3
			}
		}
		sort.SliceStable(hits, func(i, j int) bool { return score(hits[i]) < score(hits[j]) })
	}
	return map[string]any{"rows": hits[min(len(hits), q.Offset):min(len(hits), q.Offset+75)], "total": len(hits), "partial": partial}, nil
}
