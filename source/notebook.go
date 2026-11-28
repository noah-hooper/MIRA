package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/gofrs/flock"
)

type lemmaLink struct {
	Uses    string `json:"uses,omitempty"`
	Quote   string `json:"quote,omitempty"`
	Capture bool   `json:"capture,omitempty"`
	Ref     string `json:"ref,omitempty"`
	Path    string `json:"path"`
	Name    string `json:"name"`
	Line    int    `json:"line"`
}
type notebookEntry struct {
	Updated string      `json:"updated,omitempty"`
	ID      string      `json:"id"`
	Kind    string      `json:"kind"`
	Title   string      `json:"title"`
	Text    string      `json:"text"`
	Lemmas  []lemmaLink `json:"lemmas,omitempty"`
}
type projectNotebook struct {
	Version int             `json:"version"`
	Entries []notebookEntry `json:"entries"`
}

var noteID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,80}$`)

func notebookPath(root string) string { return filepath.Join(root, "MIRA-notebook.json") }
func loadNotebook(path string) (projectNotebook, string, error) {
	n := projectNotebook{Version: 1, Entries: []notebookEntry{}}
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return n, "", nil
	}
	if err != nil {
		return n, "", err
	}
	if !st.Mode().IsRegular() || st.Size() > 4<<20 {
		return n, "", errors.New("The notebook must be a regular file under 4 MiB.")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return n, "", err
	}
	if err = json.Unmarshal(b, &n); err != nil {
		return n, "", err
	}
	if n.Version != 1 {
		return n, "", errors.New("Unsupported project notebook version.")
	}
	return n, digestSource(string(b)), nil
}
func validateNotes(n projectNotebook) error {
	seen := map[string]bool{}
	if len(n.Entries) > 2000 {
		return errors.New("The notebook is full.")
	}
	for _, entry := range n.Entries {
		if !noteID.MatchString(entry.ID) || seen[entry.ID] || strings.TrimSpace(entry.Title) == "" || len(entry.Title) > 500 || len(entry.Text) > 128<<10 {
			return errors.New("Each entry needs a unique ID and a title (up to 500 bytes).")
		}
		seen[entry.ID] = true
		switch entry.Kind {
		case "Note", "Conjecture", "Analogy", "Attempt", "Counterexample", "Finding", "Outline step":
		default:
			return errors.New("Choose a notebook entry type.")
		}
		seenLinks := map[string]bool{}
		for _, link := range entry.Lemmas {
			if !noteID.MatchString(link.Ref) || seenLinks[link.Ref] {
				return errors.New("Invalid notebook link ID.")
			}
			seenLinks[link.Ref] = true
			if !fs.ValidPath(link.Path) || strings.ContainsAny(link.Path, "\\:") || !strings.HasSuffix(link.Path, ".lean") || link.Name == "" || len(link.Name) > 600 || link.Line < 1 {
				return errors.New("Invalid project lemma link.")
			}
		}
	}
	return nil
}
func versoProse(s string) string {
	var text strings.Builder
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		if text.Len() > 0 {
			text.WriteString("\n\n")
		}
		for _, r := range strings.TrimSpace(line) {
			if strings.ContainsRune("\\`*_{}[]()#!:|>$%+-=", r) {
				text.WriteRune('\\')
			}
			if !unicode.IsControl(r) {
				text.WriteRune(r)
			}
		}
	}
	return text.String()
}

// A notebook is prose. A Lean block displays its source without evaluating it.
var noteFormula = regexp.MustCompile(`(?s)\\\[(.*?)\\\]|\\\((.*?)\\\)|\$\$(.*?)\$\$|\$([^\s$][^$\n]*?)\$`)
var noteFence = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})([^`]*)$")

func ticks(text string, minCount int) string {
	longest, run := 0, 0
	for _, c := range text {
		if c == 96 {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	return strings.Repeat(string(rune(96)), max(minCount, longest+1))
}
func notebookProse(text string) string {
	var out strings.Builder
	plain := func(s string) {
		for _, r := range s {
			if r == '\n' {
				out.WriteByte('\n')
				continue
			}
			if strings.ContainsRune("\\`*_{}[]()#!:|>$%+-=", r) {
				out.WriteByte('\\')
			}
			if !unicode.IsControl(r) {
				out.WriteRune(r)
			}
		}
	}
	last := 0
	for _, p := range noteFormula.FindAllStringSubmatchIndex(text, -1) {
		plain(text[last:p[0]])
		for k := 2; k < len(p); k += 2 {
			if p[k] >= 0 {
				formula := strings.TrimSpace(text[p[k]:p[k+1]])
				// Verso's inline math takes a single inline-code span.
				formula = strings.Join(strings.FieldsFunc(formula, func(r rune) bool { return r == '\r' || r == '\n' }), " ")
				fence := ticks(formula, 1)
				if k == 2 || k == 6 {
					out.WriteString("$$")
				} else {
					out.WriteByte('$')
				}
				out.WriteString(fence + formula + fence)
				break
			}
		}
		last = p[1]
	}
	plain(text[last:])
	return out.String()
}
func notebookVersoBody(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r", ""), "\n")
	var chunks []string
	start := 0
	for i := 0; i < len(lines); i++ {
		match := noteFence.FindStringSubmatch(lines[i])
		if match == nil {
			continue
		}
		if i > start {
			chunks = append(chunks, notebookProse(strings.Join(lines[start:i], "\n")))
		}
		from := i + 1
		fence := match[1]
		for i = from; i < len(lines); i++ {
			end := strings.TrimSpace(lines[i])
			if len(end) >= len(fence) && strings.Trim(end, fence[:1]) == "" {
				break
			}
		}
		literal := strings.Join(lines[from:i], "\n")
		marks := ticks(literal, 3)
		chunks = append(chunks, marks+"\n"+literal+"\n"+marks)
		start = i + 1
	}
	if start < len(lines) {
		chunks = append(chunks, notebookProse(strings.Join(lines[start:], "\n")))
	}
	return strings.Join(chunks, "\n\n")
}
func versoOutline(n projectNotebook) (string, error) {
	var body strings.Builder
	body.WriteString("import VersoManual\nopen Verso Genre Manual\n\n#doc (Manual) \"Proof outline\" =>\n")
	steps := 0
	for _, entry := range n.Entries {
		if entry.Kind != "Outline step" {
			continue
		}
		steps++
		fmt.Fprintf(&body, "\n# %s\n\n%s\n", versoProse(strings.Join(strings.Fields(entry.Title), " ")), notebookVersoBody(entry.Text))
		for _, l := range entry.Lemmas {
			fmt.Fprintf(&body, "\n[%s](#mira-lemma-%s.%s)\n", versoProse(l.Name), entry.ID, l.Ref)
		}
	}
	if steps == 0 {
		return "", errors.New("Add an outline step first.")
	}
	return body.String(), nil
}
func (a *app) notebookRequest(r *http.Request) (any, error) {
	var q struct {
		Doc, Action, Revision, Source, ID, Ref, Edition string
		Entries                                         []notebookEntry
	}
	if e := decode(r, &q); e != nil {
		return nil, e
	}
	d, e := a.document(q.Doc)
	if e != nil {
		return nil, e
	}
	root := d.workspace
	ed := a.workEdition(root)
	if q.Edition != "" {
		ed = explorerEdition(q.Edition)
		if ed == nil {
			return nil, errors.New("Unknown edition notebook.")
		}
		if root != a.explorerWork(ed) {
			root = ""
		}
	}
	if root == "" && ed == nil {
		return nil, errors.New("Open a project folder to use its notebook.")
	}
	path := notebookPath(root)
	if ed != nil {
		dir := filepath.Join(filepath.Dir(a.draftDir), "ReadingNotebooks", shortGRHRev, ed.directory)
		if e := os.MkdirAll(dir, 0700); e != nil {
			return nil, e
		}
		path = notebookPath(dir)
	}
	if q.Action == "save" {
		lock := flock.New(path + ".lock")
		ok, err := lock.TryLockContext(r.Context(), 30*time.Millisecond)
		if err != nil || !ok {
			return nil, errors.New("The notebook is in use.")
		}
		defer lock.Unlock()
	}
	n, rev, err := loadNotebook(path)
	if err != nil {
		return nil, err
	}
	switch q.Action {
	case "read":
	case "save":
		if rev != q.Revision {
			return nil, errors.New("The notebook changed in another window. Copy your edits, then reopen the notebook.")
		}
		n.Entries = q.Entries
		if e := validateNotes(n); e != nil {
			return nil, e
		}
		b, e := json.MarshalIndent(n, "", "  ")
		if e != nil {
			return nil, e
		}
		if len(b) > 4<<20 {
			return nil, errors.New("Notebook exceeds 4 MiB.")
		}
		if e = atomicPrivate(path, b); e != nil {
			return nil, e
		}
		rev = digestSource(string(b))
	case "resolve":
		var link *lemmaLink
		for _, entry := range n.Entries {
			if entry.ID != q.ID {
				continue
			}
			for j := range entry.Lemmas {
				if entry.Lemmas[j].Ref == q.Ref {
					link = &entry.Lemmas[j]
					break
				}
			}
			break
		}
		if link == nil {
			return nil, errors.New("The lemma link is no longer in this notebook.")
		}
		if ed != nil && root == "" {
			return map[string]any{"path": link.Path, "line": link.Line, "name": link.Name, "uses": link.Uses, "edition": ed.directory}, nil
		}
		full, e := projectPath(root, link.Path)
		if e != nil {
			return nil, e
		}
		b := readSmall(full, 4<<20)
		if b == nil {
			return nil, errors.New("The linked file cannot be read.")
		}
		src := string(b)
		if full == d.path {
			src = q.Source
		} else if other, e := loadDocument(full, false); e == nil {
			a.restoreBaseline(other)
			var saved draft
			if json.Unmarshal(readSmall(a.draftFile(other), 20<<20), &saved) == nil {
				src = saved.Source
			}
		}
		if link.Capture {
			if link.Quote != "" {
				lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
				line := link.Line
				if line > len(lines) || strings.TrimSpace(lines[line-1]) != link.Quote {
					line = 0
					for i, text := range lines {
						if strings.TrimSpace(text) == link.Quote {
							if line != 0 {
								return nil, errors.New("This source occurrence is ambiguous in the edited file.")
							}
							line = i + 1
						}
					}
					if line == 0 {
						return nil, errors.New("This line has changed in the working copy. Use its pinned edition in Connections.")
					}
				}
				return map[string]any{"path": link.Path, "line": line}, nil
			}
			return map[string]any{"path": link.Path, "line": min(link.Line, strings.Count(src, "\n")+1)}, nil
		}
		var matches []contentEntry
		for _, r := range indexContents(link.Path, src) {
			if r.Name == link.Name && (r.Kind == "theorem" || r.Kind == "lemma") {
				matches = append(matches, r)
			}
		}
		if len(matches) != 1 {
			return nil, errors.New("The linked declaration moved, was renamed, or is ambiguous. Relink it in the notebook.")
		}
		return matches[0], nil
	case "verso":
		if root == "" {
			return nil, errors.New("Open the edition in the Lean editor to export a Verso outline.")
		}
		body, e := versoOutline(n)
		if e != nil {
			return nil, e
		}
		for i := 1; i <= 1000; i++ {
			name := "MiraProofOutline.lean"
			if i > 1 {
				name = fmt.Sprintf("MiraProofOutline%d.lean", i)
			}
			dest := filepath.Join(root, name)
			if _, e = os.Lstat(dest); e == nil {
				continue
			}
			if e = newSource(dest, body); e != nil {
				return nil, e
			}
			return map[string]string{"path": name}, nil
		}
		return nil, errors.New("Choose a new outline filename.")
	default:
		return nil, errors.New("Unknown notebook action.")
	}
	return map[string]any{"revision": rev, "entries": n.Entries}, nil
}
