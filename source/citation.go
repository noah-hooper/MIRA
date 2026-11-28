package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type citationOrigin struct {
	Root, Original, Repository, Revision, Landing, Paper, Authors, Title, DOI string
}

func (a *app) rememberCitation(o citationOrigin) error {
	dir := filepath.Join(filepath.Dir(a.draftDir), "Citations")
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	f := filepath.Join(dir, digestSource(o.Root)+".json")
	var old citationOrigin
	if json.Unmarshal(readSmall(f, 16384), &old) == nil && o.Paper == "" && old.Paper != "" && old.Revision == o.Revision {
		o.Paper, o.Authors, o.Title, o.DOI = old.Paper, old.Authors, old.Title, old.DOI
	}
	b, e := json.Marshal(o)
	if e != nil {
		return e
	}
	return atomicPrivate(f, b)
}
func workingCopy(original, root string) error {
	if isDirectory(root) {
		return nil
	}
	parent := filepath.Dir(root)
	if e := os.MkdirAll(parent, 0700); e != nil {
		return e
	}
	stage, e := os.MkdirTemp(parent, ".working-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(stage)
	if e = os.CopyFS(stage, os.DirFS(original)); e != nil {
		return e
	}
	if e = os.Rename(stage, root); e != nil && !isDirectory(root) {
		return e
	}
	return nil
}
func (a *app) sourceOrigin(p string) (citationOrigin, bool) {
	for path := filepath.Dir(p); ; path = filepath.Dir(path) {
		var o citationOrigin
		if json.Unmarshal(readSmall(filepath.Join(filepath.Dir(a.draftDir), "Citations", digestSource(path)+".json"), 16384), &o) == nil && o.Root == path {
			return o, true
		}
		if filepath.Dir(path) == path {
			break
		}
	}
	return citationOrigin{}, false
}

var cffDOI = regexp.MustCompile(`(?mi)^doi:\s*["']?(10\.\d{4,9}/[^\s"'#]+)`)
var cffPreferredDOI = regexp.MustCompile(`(?mi)^\s+doi:\s*["']?(10\.\d{4,9}/[^\s"'#]+)`)

func preferredDOI(root string) string {
	data := string(readSmall(filepath.Join(root, "CITATION.cff"), 256<<10))
	if _, tail, ok := strings.Cut("\n"+data, "\npreferred-citation:"); ok {
		var section strings.Builder
		for i, line := range strings.Split(tail, "\n") {
			if i > 0 && line != "" && line[0] != ' ' && line[0] != '\t' && line[0] != '#' {
				break
			}
			section.WriteString(line + "\n")
		}
		if m := cffPreferredDOI.FindStringSubmatch(section.String()); m != nil {
			return m[1]
		}
	}
	if m := cffDOI.FindStringSubmatch(data); m != nil {
		return m[1]
	}
	return ""
}
func sourceText(s string) string {
	return strings.TrimPrefix(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"), "\ufeff")
}
func gitOutput(ctx context.Context, root string, args ...string) ([]byte, error) {
	p := exec.CommandContext(ctx, "git", append([]string{"--no-optional-locks", "-C", root}, args...)...)
	quietChild(p)
	return p.Output()
}
func gitRepository(ctx context.Context, dir string) citationOrigin {
	b, e := gitOutput(ctx, dir, "rev-parse", "--show-toplevel")
	if e != nil {
		return citationOrigin{}
	}
	root := filepath.FromSlash(strings.TrimSpace(string(b)))
	remote, e := gitOutput(ctx, root, "config", "--get", "remote.origin.url")
	if e != nil {
		return citationOrigin{}
	}
	raw := strings.TrimSpace(string(remote))
	if strings.HasPrefix(raw, "git@") {
		raw = "https://" + strings.Replace(strings.TrimPrefix(raw, "git@"), ":", "/", 1)
	}
	link, ok := repositoryLink(strings.TrimSuffix(raw, ".git"))
	if !ok {
		return citationOrigin{}
	}
	return citationOrigin{Root: root, Repository: link.URL}
}
func gitOrigin(ctx context.Context, p string) (citationOrigin, []byte) {
	o := gitRepository(ctx, filepath.Dir(p))
	root := o.Root
	if root == "" {
		return citationOrigin{}, nil
	}
	rev, e := gitOutput(ctx, root, "rev-parse", "--verify", "HEAD")
	sha := strings.TrimSpace(string(rev))
	if e != nil || !catalogRevision.MatchString(sha) {
		return citationOrigin{}, nil
	}
	rel, ok := relativeTo(root, p)
	if !ok {
		return citationOrigin{}, nil
	}
	original, e := gitOutput(ctx, root, "cat-file", "blob", sha+":"+rel)
	if e != nil {
		original = nil
	}
	o.Revision, o.DOI = sha, preferredDOI(root)
	return o, original
}
func citeURL(repo, revision, path string, first, last int) string {
	link, ok := repositoryLink(repo)
	if !ok || !catalogRevision.MatchString(revision) {
		return ""
	}
	prefix := "/blob/"
	if strings.HasPrefix(link.URL, "https://gitlab.com/") {
		prefix = "/-/blob/"
	} else if strings.HasPrefix(link.URL, "https://codeberg.org/") {
		prefix = "/src/commit/"
	}
	u := link.URL + prefix + revision + "/" + (&url.URL{Path: path}).EscapedPath()
	if first > 0 {
		u += fmt.Sprintf("#L%d", first)
		if last > first {
			if strings.HasPrefix(link.URL, "https://github.com/") {
				u += "-L"
			} else {
				u += "-"
			}
			u += fmt.Sprint(last)
		}
	}
	return u
}
func (a *app) citationRequest(r *http.Request) (any, error) {
	var q struct {
		Doc, Name, Source string
		Line, End         int
	}
	if e := decode(r, &q); e != nil {
		return nil, e
	}
	d, e := a.document(q.Doc)
	if e != nil {
		return nil, e
	}
	lines := strings.Count(q.Source, "\n") + 1
	if len(q.Source) > 4<<20 || len(q.Name) > 600 || q.Line < 1 || q.End < q.Line || q.End > lines {
		return nil, errors.New("Select a declaration or line in the active draft.")
	}
	if q.Name == "" {
		q.Name = d.name
	}
	p := d.path
	if d.variation != nil {
		p = d.variation.Path
	}
	o, found := a.sourceOrigin(p)
	var upstream []byte
	if found {
		rel, _ := filepath.Rel(o.Root, p)
		upstream = readSmall(filepath.Join(o.Original, rel), 4<<20)
	} else if d.originalSample {
		o = citationOrigin{Root: filepath.Dir(p), Repository: "https://github.com/leanprover-community/mathlib4", Revision: workedProof.Commit}
		upstream = []byte(workedProof.Source)
	} else {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		o, upstream = gitOrigin(ctx, p)
	}
	rel := filepath.Base(p)
	if o.Root != "" {
		if relative, e := filepath.Rel(o.Root, p); e == nil {
			rel = filepath.ToSlash(relative)
		}
	} else if d.workspace != "" {
		if v, ok := relativeTo(d.workspace, p); ok {
			rel = v
		}
	}
	match := upstream != nil && sourceText(q.Source) == sourceText(string(upstream))
	l, end := q.Line, q.End
	if d.originalSample {
		rel = workedProof.Path
		l += workedProof.FirstLine - 1
		end += workedProof.FirstLine - 1
	}
	anchorStart, anchorEnd := l, end
	if !match {
		anchorStart, anchorEnd = 0, 0
	}
	var link string
	if upstream != nil {
		link = citeURL(o.Repository, o.Revision, rel, anchorStart, anchorEnd)
	}
	label := fmt.Sprintf("%s — %s, line %d", q.Name, rel, l)
	if end > l {
		label += fmt.Sprintf("–%d", end)
	}
	if !match || (link == "" && o.Landing == "") {
		label += " (local draft " + digestSource(q.Source)[:12] + ")"
	}
	fields := []string{label}
	if link != "" {
		if !match {
			link = "Upstream source: " + link
		}
		fields = append(fields, link)
	} else if o.Landing != "" {
		fields = append(fields, "Source: "+o.Landing)
	}
	if o.Revision != "" {
		fields = append(fields, "Revision "+o.Revision)
	}
	if o.Paper != "" {
		title := o.Title
		if o.Authors != "" {
			title = o.Authors + " · " + title
		}
		fields = append(fields, strings.TrimSpace(title+"\n"+o.Paper))
	}
	if o.DOI != "" {
		fields = append(fields, "https://doi.org/"+o.DOI)
	}
	if tc := toolchainFor(d.workspace); tc != "" {
		fields = append(fields, tc)
	}
	return map[string]any{"text": strings.Join(fields, "\n"), "pinned": match && link != ""}, nil
}
