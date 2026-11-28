package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Keep the source budget independent of model and limit directory work on very large checkouts.
const contextBudget = 64000
const manifestLimit = 1500

type contextFile struct {
	Path    string `json:"path"`
	From    int    `json:"from"`
	Text    string `json:"text"`
	Partial bool   `json:"partial,omitempty"`
}
type workspaceContext struct {
	Name     string        `json:"name"`
	Manifest []string      `json:"manifest"`
	Files    []contextFile `json:"files"`
	Partial  bool          `json:"partial"`
}

func termsForQuestion(q string) []string {
	words := strings.FieldsFunc(strings.ToLower(q), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) && r != '_' })
	var terms []string
	for _, w := range words {
		if len(w) > 2 && !strings.Contains(" the and this does what how files project explain code that are with proof about ", " "+w+" ") {
			terms = append(terms, w)
		}
	}
	return terms
}

func (a *app) chatContext(r *http.Request) (any, error) {
	var in struct{ Doc, Source, Question string }
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	d, e := a.document(in.Doc)
	if e != nil {
		return nil, e
	}
	if len(in.Source) > 4<<20 || len(in.Question) > 14000 {
		return nil, errors.New("This source or question exceeds the editor limit.")
	}
	return a.collectWorkspace(r.Context(), d, in.Source, in.Question)
}

func (a *app) collectWorkspace(ctx context.Context, d *document, active, question string) (workspaceContext, error) {
	root := d.workspace
	activePath := d.name
	c := workspaceContext{Name: d.name, Files: []contextFile{}}
	if rel, err := filepath.Rel(root, d.path); root != "" && err == nil && filepath.IsLocal(rel) {
		activePath = filepath.ToSlash(rel)
		c.Name = filepath.Base(root)
	}
	c.Manifest = []string{activePath}
	scanned := 0
	var walk func(string) error
	walk = func(rel string) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		entries, e := projectEntries(root, rel)
		if e != nil {
			c.Partial = true
			return nil
		}
		for _, file := range entries {
			scanned++
			if len(c.Manifest) >= manifestLimit || scanned > 4000 {
				c.Partial = true
				break
			}
			if file.Dir {
				if e := walk(file.Path); e != nil {
					return e
				}
			} else if file.Path != activePath {
				c.Manifest = append(c.Manifest, file.Path)
			}
		}
		return nil
	}
	if root != "" {
		if e := walk(""); e != nil {
			return c, e
		}
		for _, name := range []string{"lakefile.toml", "lean-toolchain"} {
			i, e := os.Lstat(filepath.Join(root, name))
			if e == nil && i.Mode().IsRegular() {
				c.Manifest = append(c.Manifest, name)
			}
		}
	}
	sort.Strings(c.Manifest)
	terms := termsForQuestion(question)
	score := func(s string) int {
		n := 0
		s = strings.ToLower(s)
		for _, w := range terms {
			if strings.Contains(s, w) {
				n++
			}
		}
		return n
	}
	type candidate struct {
		path string
		rank int
	}
	order := make([]candidate, 0, len(c.Manifest))
	for _, path := range c.Manifest {
		rank := 3 * score(path)
		if path == activePath {
			rank += 100
		}
		mod := strings.TrimSuffix(strings.ReplaceAll(path, "/", "."), ".lean")
		if strings.Contains(active, "import "+mod) {
			rank += 2
		}
		order = append(order, candidate{path, rank})
	}
	sort.SliceStable(order, func(i, j int) bool { return order[i].rank > order[j].rank })
	// Make room for sibling modules even if the active file alone exceeds the budget.
	type sourceFile struct {
		path, body string
		points     []int
		best, rank int
	}
	var files []sourceFile
	readBytes := 0
	for i, item := range order {
		if ctx.Err() != nil {
			return c, ctx.Err()
		}
		if i >= 160 || readBytes >= 16<<20 {
			c.Partial = true
			break
		}
		body := active
		if item.path != activePath {
			p, e := projectPath(root, item.path)
			if e != nil {
				c.Partial = true
				continue
			}
			b := readSmall(p, 4<<20)
			if b == nil || !utf8.Valid(b) {
				c.Partial = true
				continue
			}
			body = a.workspaceText(p, b)
		}
		readBytes += len(body)
		f := sourceFile{path: item.path, body: body, points: []int{0}, rank: item.rank}
		top := 0
		for ofs := 0; ofs < len(body); {
			end := strings.IndexByte(body[ofs:], '\n')
			if end < 0 {
				end = len(body) - ofs
			}
			hit := score(body[ofs : ofs+end])
			if hit > top {
				top = hit
				f.best = len(f.points) - 1
			}
			ofs += end + 1
			if ofs < len(body) {
				f.points = append(f.points, ofs)
			}
		}
		f.rank += top * 4
		files = append(files, f)
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].rank > files[j].rank })
	total := 0
	for _, f := range files {
		total += utf8.RuneCountInString(f.body)
	}
	available := contextBudget
	for i, f := range files {
		if available < 1 {
			c.Partial = true
			break
		}
		cap := available
		if total > contextBudget && len(files) > 1 {
			cap = min(cap, max(1600, available/min(5, len(files)-i)))
		}
		from := 0
		body := f.body
		truncated := utf8.RuneCountInString(body) > cap
		if truncated {
			from = max(0, f.best-3)
			if from > 0 && utf8.RuneCountInString(body[f.points[from]:]) < cap/2 {
				for from > 0 && f.points[f.best]-f.points[from] < cap/2 {
					from--
				}
			}
			body = string([]rune(body[f.points[from]:])[:min(cap, utf8.RuneCountInString(body[f.points[from]:]))])
			c.Partial = true
		}
		available -= utf8.RuneCountInString(body)
		c.Files = append(c.Files, contextFile{f.path, from + 1, body, truncated})
	}
	return c, nil
}

func (a *app) workspaceText(path string, data []byte) string {
	body := strings.TrimPrefix(strings.ReplaceAll(string(data), "\r\n", "\n"), "\uFEFF")
	if strings.HasSuffix(path, ".lean") && a.draftDir != "" {
		other := &document{path: path, text: body, original: body}
		a.restoreBaseline(other)
		var saved draft
		if json.Unmarshal(readSmall(a.draftFile(other), 20<<20), &saved) == nil {
			return saved.Source
		}
	}
	return body
}

// Read a named Lean file from an attached project. Use the in-memory draft for the active file.
func (a *app) chatFile(r *http.Request) (any, error) {
	var q struct {
		Doc, Path, Active string
		From              int
	}
	if e := decode(r, &q); e != nil {
		return nil, e
	}
	d, e := a.document(q.Doc)
	if e != nil {
		return nil, e
	}
	if d.workspace == "" || len(q.Active) > 4<<20 {
		return nil, errors.New("No project scope for this request.")
	}
	if !strings.HasSuffix(q.Path, ".lean") && q.Path != "lean-toolchain" && q.Path != "lakefile.toml" {
		return nil, errors.New("Choose a listed Lean project file.")
	}
	for _, part := range strings.Split(q.Path, "/") {
		if part == "" || strings.HasPrefix(part, ".") || part == "lake-packages" || part == "build" || part == "node_modules" {
			return nil, errors.New("File outside project source.")
		}
	}
	file, e := projectPath(d.workspace, q.Path)
	if e != nil {
		return nil, e
	}
	var source string
	if filepath.Clean(file) == filepath.Clean(d.path) {
		source = q.Active
	} else {
		data := readSmall(file, 4<<20)
		if data == nil {
			return nil, errors.New("Could not read this source file.")
		}
		source = a.workspaceText(file, data)
	}
	lines := strings.Split(source, "\n")
	from := min(max(q.From, 1), len(lines))
	return map[string]any{"from": from, "total": len(lines), "text": clip(strings.Join(lines[from-1:min(from+99, len(lines))], "\n"), 8500)}, nil
}
