package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// The index comes from Lean's compiled declaration ranges, matched to the pinned source.
//
//go:embed offline/proof-catalog.tsv.gz
var proofIndex []byte

//go:embed offline/proof-packages.json.gz
var packageIndex []byte

type catalogTheorem struct {
	Name            string `json:"name"`
	Module          string `json:"module"`
	Summary         string `json:"summary,omitempty"`
	Start           int    `json:"start"`
	Line            int    `json:"line"`
	End             int    `json:"end"`
	lower, keywords string
	subjects        subjects
}
type catalogPackage struct {
	Owner, Name, Description, Repository, DefaultToolchain string
	Builds                                                 map[string]string
}
type proofCatalog struct {
	theorems   []catalogTheorem
	named      map[string]int
	modules    map[string]bool
	packages   []catalogPackage
	dependents map[string]bool
}

var loadCatalog = sync.OnceValues(func() (*proofCatalog, error) {
	c := &proofCatalog{modules: map[string]bool{}, named: map[string]int{}}
	raw, e := gzip.NewReader(bytes.NewReader(proofIndex))
	if e != nil {
		return nil, e
	}
	defer raw.Close()
	scan := bufio.NewScanner(raw)
	module := ""
	var moduleSubjects subjects
	for scan.Scan() {
		f := strings.Split(scan.Text(), "\t")
		if len(f) == 2 && f[0] == "M" {
			module = f[1]
			c.modules[module] = true
			moduleSubjects = moduleSubjectMask(module)
			continue
		}
		if len(f) != 6 || module == "" {
			return nil, errors.New("Unreadable proof catalog.")
		}
		start, e1 := strconv.Atoi(f[2])
		line, e2 := strconv.Atoi(f[3])
		end, e3 := strconv.Atoi(f[4])
		if e1 != nil || e2 != nil || e3 != nil {
			return nil, errors.New("Unreadable proof location.")
		}
		c.named[f[1]] = len(c.theorems)
		tags := moduleSubjects | subjectMask(f[1] + " " + f[5])
		c.theorems = append(c.theorems, catalogTheorem{f[1], module, f[5], start, line, end, strings.ToLower(f[1]), strings.ToLower(f[5]), tags})
	}
	if e = scan.Err(); e != nil {
		return nil, e
	}
	reg, e := gzip.NewReader(bytes.NewReader(packageIndex))
	if e != nil {
		return nil, e
	}
	defer reg.Close()
	if e = json.NewDecoder(reg).Decode(&c.packages); e != nil {
		return nil, e
	}
	ds, e := directories()
	if e != nil {
		return nil, e
	}
	c.dependents = map[string]bool{}
	for _, n := range ds.Dependents {
		c.dependents[strings.ToLower(n)] = true
	}
	return c, nil
})

func (c *proofCatalog) namedTheorem(name string) (catalogTheorem, bool) {
	i, ok := c.named[name]
	if !ok {
		return catalogTheorem{}, false
	}
	return c.theorems[i], true
}

var queryStop = func() map[string]bool {
	words := "a an and or of for in using with the it its by at on about as is has have s if that this to from than are can you me we want i my our please should could would where how why do does did what which when so still there see use let lets really also as well some was get put into out one asking give help find show known prove proof proofs theorem theorems conjecture generate implement write code lean lean4 mathlib question online internet web search project package packages repository repositories verified full formally formal formalize editor text in app look up existing check original archived directly"
	m := map[string]bool{}
	for _, s := range strings.Fields(words) {
		m[s] = true
	}
	return m
}()

func queryWords(query string) []string {
	words := strings.FieldsFunc(strings.ToLower(query), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	seen := map[string]bool{}
	var out []string
	for _, w := range words {
		if queryStop[w] {
			continue
		}
		if len(w) > 4 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") {
			w = strings.TrimSuffix(w, "s")
		}
		if !queryStop[w] && !seen[w] && len([]rune(w)) > 1 {
			out = append(out, w)
			seen[w] = true
			if len(out) == 10 {
				break
			}
		}
	}
	return out
}
func relevance(name, doc, module, phrase string, words []string) int {
	if phrase != "" && (name == phrase || (len(name) > 8 && strings.Contains(phrase, name))) {
		return 10000
	}
	score, matched := 0, 0
	if len(phrase) > 2 && strings.Contains(name, phrase) {
		score += 24
	}
	for _, w := range words {
		switch {
		case strings.Contains(name, w):
			score += 12
		case strings.Contains(doc, w):
			score += 7
		case strings.Contains(module, w):
			score += 2
		default:
			continue
		}
		matched++
	}
	if matched == 0 && score == 0 {
		return 0
	}
	return score + matched*matched*5
}

type rankedItem struct{ index, score int }
type theoremPage struct {
	Rows  []catalogTheorem `json:"rows"`
	Total int              `json:"total"`
}

func (c *proofCatalog) search(q, family string, prefix bool, offset, limit int, filters ...subjects) theoremPage {
	q = strings.ToLower(strings.TrimSpace(q))
	words := queryWords(q)
	hits := make([]rankedItem, 0, 64)
	for i, t := range c.theorems {
		if len(filters) > 0 && !t.subjects.matches(filters[0]) {
			continue
		}
		if family != "" && !strings.HasPrefix(t.Module, family+".") {
			continue
		}
		score := 1
		if prefix {
			_, leaf := splitLeanName(t.lower)
			switch {
			case t.lower == q || leaf == q:
				score = 10000
			case strings.HasPrefix(t.lower, q) || strings.HasPrefix(leaf, q):
				score = 1000 - min(500, len(t.Name))
			default:
				continue
			}
		} else if q != "" {
			score = relevance(t.lower, t.keywords, strings.ToLower(t.Module), q, words)
			if score == 0 {
				continue
			}
		}
		hits = append(hits, rankedItem{i, score})
	}
	if q != "" {
		sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	}
	rows := []catalogTheorem{}
	for _, hit := range hits[min(max(0, offset), len(hits)):min(max(0, offset)+limit, len(hits))] {
		rows = append(rows, c.theorems[hit.index])
	}
	return theoremPage{rows, len(hits)}
}
func splitLeanName(s string) (string, string) {
	i := strings.LastIndexByte(s, '.')
	if i < 0 {
		return "", s
	}
	return s[:i], s[i+1:]
}

type packageHit struct {
	Name        string `json:"name"`
	Owner       string `json:"owner"`
	Description string `json:"description"`
	Repository  string `json:"repository"`
	Toolchain   string `json:"toolchain,omitempty"`
	Revision    string `json:"revision,omitempty"`
	Compatible  bool   `json:"compatible"`
}

func (p catalogPackage) hit(pin string) packageHit {
	chain := pin
	if p.Builds[chain] == "" {
		chain = p.DefaultToolchain
	}
	return packageHit{p.Name, p.Owner, p.Description, p.Repository, chain, p.Builds[chain], pin != "" && p.Builds[pin] != ""}
}
func (c *proofCatalog) packageSearch(q, pin string, offset, limit int, onlyDependents bool, filters ...subjects) ([]packageHit, int) {
	q = strings.ToLower(strings.TrimSpace(q))
	words := queryWords(q)
	hits := []rankedItem{}
	for i, p := range c.packages {
		if len(filters) > 0 && filters[0] != 0 && !subjectMask(p.Name+" "+p.Description).matches(filters[0]) {
			continue
		}
		if onlyDependents && !c.dependents[strings.ToLower(p.Owner+"/"+p.Name)] {
			continue
		}
		score := 1
		if q != "" {
			score = relevance(strings.ToLower(p.Name), strings.ToLower(p.Description), strings.ToLower(p.Owner+"/"+p.Name), q, words)
		}
		if score > 0 {
			hits = append(hits, rankedItem{i, score})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	rows := []packageHit{}
	for _, h := range hits[min(offset, len(hits)):min(offset+limit, len(hits))] {
		rows = append(rows, c.packages[h.index].hit(pin))
	}
	return rows, len(hits)
}
func theoremSource(t catalogTheorem) (string, string, error) {
	path, e := bundledArchive()
	if e != nil {
		return "", "", e
	}
	z, e := zip.OpenReader(path)
	if e != nil {
		return "", "", e
	}
	defer z.Close()
	file, e := z.Open("mathlib/" + strings.ReplaceAll(t.Module, ".", "/") + ".lean")
	if e != nil {
		return "", "", e
	}
	defer file.Close()
	contents, e := io.ReadAll(file)
	if e != nil {
		return "", "", e
	}
	lines := strings.Split(string(contents), "\n")
	if t.Start < 1 || t.End > len(lines) || t.Line < t.Start {
		return "", "", errors.New("Source location does not match this mathlib release.")
	}
	statement := strings.Join(lines[t.Line-1:t.End], "\n")
	// Preserve actual hypotheses, including multiline theorem heads.
	if before, _, ok := strings.Cut(statement, " := by"); ok {
		statement = before
	} else if before, _, ok := strings.Cut(statement, " :="); ok {
		statement = before
	}
	return strings.Join(lines[t.Start-1:t.End], "\n"), clip(statement, 1600), nil
}
func (t catalogTheorem) sourceURL() string {
	return fmt.Sprintf("https://github.com/leanprover-community/mathlib4/blob/%s/%s.lean#L%d-L%d", workedProof.Commit, strings.ReplaceAll(t.Module, ".", "/"), t.Start, t.End)
}

type catalogQuery struct {
	Repository, File                                             string
	Line                                                         int
	Doc, Query, Previous, Family, Name, Owner, Revision, Subject string
	Offset                                                       int
	Online                                                       bool
}

func (a *app) catalogRequest(r *http.Request) (any, error) {
	var q catalogQuery
	if e := decode(r, &q); e != nil {
		return nil, e
	}
	if len([]rune(q.Query)) > 4000 || len([]rune(q.Previous)) > 4000 || q.Offset < 0 || q.Offset > 1000000 {
		return nil, errors.New("Invalid proof search.")
	}
	c, e := loadCatalog()
	if e != nil {
		return nil, e
	}
	pin := "leanprover/lean4:v" + workedProof.Version
	var d *document
	if q.Doc != "" {
		d, e = a.document(q.Doc)
		if e != nil {
			return nil, e
		}
		if tc := toolchainFor(d.workspace); d.workspace != "" && tc != "" {
			pin = tc
		}
	}
	filter, known := subjectIDs[q.Subject]
	if !known {
		return nil, errors.New("Unknown math subject.")
	}
	switch r.URL.Path {
	case "/api/catalog/papers-refresh":
		return map[string]bool{"updated": a.refreshPapers(r.Context())}, nil
	case "/api/catalog/repo-proof":
		return a.readRepoProof(r.Context(), d, q)
	case "/api/catalog/search":
		if q.Family == "Indexed" {
			rows, total := a.searchEditions(c, q, activePins(d), filter, 25)
			return map[string]any{"rows": rows, "total": total}, nil
		}
		if q.Family == "Papers" {
			records, date, due, offline := a.paperView()
			rows, total := searchDirectoryRecords(records, q.Query, q.Family, q.Offset, 25, filter)
			return map[string]any{"rows": rows, "total": total, "date": date, "refreshDue": due, "offline": offline}, nil
		}
		if q.Family == "Community" {
			records := a.collectionRows("Community")
			if records == nil {
				d, e := directories()
				if e != nil {
					return nil, e
				}
				records = d.Records
			}
			rows, total := searchDirectoryRecords(records, q.Query, q.Family, q.Offset, 25, filter)
			return map[string]any{"rows": rows, "total": total}, nil
		}
		if q.Family == "Packages" || q.Family == "Dependents" {
			view := *c
			if records := a.collectionRows(q.Family); len(records) > 0 {
				known := map[string]catalogPackage{}
				for _, p := range c.packages {
					known[strings.ToLower(p.Owner+"/"+p.Name)] = p
				}
				view.packages = make([]catalogPackage, 0, len(records))
				for _, r := range records {
					slug := strings.TrimPrefix(r.ID, "package:")
					p, ok := known[slug]
					if !ok {
						p.Owner, p.Name, _ = strings.Cut(r.Title, "/")
					}
					view.packages = append(view.packages, p)
				}
			}
			rows, total := view.packageSearch(q.Query, pin, q.Offset, 25, q.Family == "Dependents" && len(a.collectionRows(q.Family)) == 0, filter)
			return map[string]any{"rows": rows, "total": total}, nil
		}
		if q.Family != "" && q.Family != "Archive" && q.Family != "Mathlib" && q.Family != "Counterexamples" {
			return nil, errors.New("Unknown proof collection.")
		}
		return c.search(q.Query, q.Family, false, q.Offset, 25, filter), nil
	case "/api/catalog/complete":
		if len([]rune(q.Query)) < 3 {
			return []catalogTheorem{}, nil
		}
		return c.search(q.Query, "", true, 0, 10).Rows, nil
	case "/api/catalog/source", "/api/catalog/read":
		t, ok := c.namedTheorem(q.Name)
		if !ok {
			return nil, errors.New("Theorem is outside this release's catalog.")
		}
		if r.URL.Path == "/api/catalog/read" {
			if d == nil {
				return nil, errors.New("Open the workspace first.")
			}
			return a.openCatalogTheorem(d, t)
		}
		code, statement, e := theoremSource(t)
		if e != nil {
			return nil, e
		}
		locked, found := activePins(d)[repositoryKey(mathlibRepo)]
		return map[string]any{"theorem": t, "code": code, "statement": statement, "url": t.sourceURL(), "mismatchedRevision": found && locked.Rev != workedProof.Commit}, nil
	case "/api/catalog/online":
		return onlineProofs(r.Context(), q.Query)
	case "/api/catalog/project":
		if d == nil {
			return nil, errors.New("Open the workspace first.")
		}
		return a.openCatalogProject(r.Context(), c, q, d)
	case "/api/catalog/evidence":
		if d == nil {
			return nil, errors.New("Open the workspace first.")
		}
		evidence := []string{fmt.Sprintf("Bundled mathlib v%s. Active toolchain: %s.", workedProof.Version, pin)}
		if d.workspace != "" {
			evidence = append(evidence, fmt.Sprintf("Active Lake project declares or locks mathlib: %t. For missing dependencies use Check in Lean → Enable mathlib for this project, or Files → Libraries → Prepare project.", hasMathlib(d.workspace)))
		}
		search := q.Query
		if len(queryWords(search)) == 0 && q.Previous != "" {
			search = q.Previous
		}
		matches := []catalogTheorem{}
		if len(queryWords(search)) > 0 {
			matches = c.search(search, "", false, 0, 3).Rows
		}
		if named, ok := c.namedTheorem(q.Name); ok {
			matches = []catalogTheorem{named}
		}
		for i, t := range matches {
			code, statement, err := theoremSource(t)
			if err != nil {
				statement = t.Summary
			}
			evidence = append(evidence, fmt.Sprintf("Pinned mathlib: %s | import %s\n%s\n%s", t.Name, t.Module, statement, t.sourceURL()))
			if i == 0 && code != "" {
				evidence = append(evidence, "Recorded theorem source (excerpt if long):\n"+clip(code, 3600))
			}
		}
		var pkgMatches []packageHit
		var records []directoryRecord
		if len(queryWords(search)) > 0 {
			indexed, _ := a.searchEditions(c, catalogQuery{Query: search}, activePins(d), 0, 7)
			for _, hit := range indexed {
				if hit.Repository != "" {
					evidence = append(evidence, fmt.Sprintf("Repository theorem %s · %s", hit.Name, pinnedSourceLink(hit.Repository, hit.Revision, hit.File, hit.Start, hit.End)))
				}
			}
			all, _, _, _ := a.paperView()
			records, _ = searchDirectoryRecords(all, search, "", 0, 3)
			for _, r := range records {
				evidence = append(evidence, fmt.Sprintf("Directory %s: %s (ID %s). Paper or listing %s. Author-linked code %s", r.Family, r.Title, r.ID, r.URL, r.Code))
			}
			pkgs, _ := c.packageSearch(search, pin, 0, 2, false)
			pkgMatches = pkgs
			for _, p := range pkgs {
				evidence = append(evidence, fmt.Sprintf("Reservoir: %s/%s — %s. Recorded successful build: %s %s. %s", p.Owner, p.Name, p.Description, p.Toolchain, p.Revision, p.Repository))
			}
		}
		var liveSources []onlineHit
		if q.Online {
			hits, err := onlineProofs(r.Context(), search)
			if err != nil {
				evidence = append(evidence, "Online search unavailable: "+err.Error())
			} else {
				evidence = append(evidence, fmt.Sprintf("Live GitHub repository search: %d results shown. These are discovery leads; inspect and check before using.", len(hits)))
				liveSources = hits
				for _, h := range hits {
					evidence = append(evidence, h.Repository+" — "+h.Description)
				}
			}
		}
		return map[string]any{"text": strings.Join(evidence, "\n"), "matches": matches, "directories": records, "packages": pkgMatches, "online": liveSources}, nil
	}
	return nil, errors.New("Unknown catalog action.")
}

// A source tab gives a catalog conversation a document even after the last editor tab was closed.
func (a *app) openCatalogTheorem(d *document, t catalogTheorem) (any, error) {
	body, err := libraryText("", moduleFile(t.Module))
	if err != nil {
		return nil, err
	}
	return a.openLibraryText(d, moduleFile(t.Module), body)
}

func (a *app) openLibraryText(d *document, relative, body string) (any, error) {
	if !filepath.IsLocal(filepath.FromSlash(relative)) {
		return nil, errors.New("Invalid proof location.")
	}
	dir := filepath.Join(filepath.Dir(a.draftDir), "ProofLibrary", useHash(body)[:16])
	path := filepath.Join(dir, filepath.FromSlash(relative))
	var err error
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	if err = createMissing(path, body); err != nil {
		return nil, err
	}
	next, err := loadDocument(path, false)
	if err != nil {
		return nil, err
	}
	return a.replaceDocument(d, next)
}
