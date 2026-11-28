package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

type document struct {
	statementMu                  sync.Mutex
	statements                   []checkedStatement
	variation                    *variationOrigin
	id, name, text, path, tabKey string
	original                     string
	workspace                    string
	grhEdition                   string
	version                      int
	diskText                     string
	virtual                      bool
	starter                      bool

	cachedImportsOnly  bool
	previewStockConfig bool
	configStamp        [4]int64
	originalSample     bool
	sample             bool
	lines              []string
	offsets, starts    []int
	lean               *leanServer
	problem            string
}
type selection struct {
	Doc   string `json:"doc"`
	Start int    `json:"start"`
	End   int    `json:"end"`
}
type passage struct {
	File   string   `json:"file"`
	First  int      `json:"firstLine"`
	Last   int      `json:"lastLine"`
	Start  position `json:"start"`
	End    position `json:"end"`
	Cursor bool     `json:"cursor"`
	Code   string   `json:"code"`
	Header string   `json:"declarationExcerpt,omitempty"`
	Nearby string   `json:"nearby"`
}
type evidence struct {
	Mode        string       `json:"mode"`
	Detail      string       `json:"detail,omitempty"`
	Start       goal         `json:"start"`
	End         goal         `json:"end"`
	Diagnostics []diagnostic `json:"diagnostics,omitempty"`
}
type reading struct {
	Passage  passage  `json:"passage"`
	Evidence evidence `json:"evidence"`
}
type savedGoals struct {
	Version   string          `json:"version"`
	Positions map[string]goal `json:"positions"`
}

func randomID() string {
	var b [24]byte
	if _, e := rand.Read(b[:]); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b[:])
}
func loadDocument(path string, sample bool) (*document, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(filepath.Ext(path), ".lean") {
		return nil, errors.New("Choose a Lean source file (.lean).")
	}
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > 4<<20 {
		return nil, errors.New("Choose a regular Lean file smaller than 4 MiB.")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(b) {
		return nil, errors.New("This file must use UTF-8 text encoding.")
	}
	txt := strings.TrimPrefix(strings.ReplaceAll(strings.ReplaceAll(string(b), "\r\n", "\n"), "\r", "\n"), "\uFEFF")
	return newDocument(path, txt, txt, sample), nil
}

// Each snapshot has its own Lean document and points back to the text first opened.
func newDocument(path, txt, original string, originalSample bool) *document {
	d := &document{
		id: randomID(), name: filepath.Base(path), path: path, text: txt,
		version: 1, diskText: original, original: original, originalSample: originalSample, sample: originalSample && txt == original,
		lines: strings.Split(txt, "\n"), starts: []int{0},
	}
	for i, r := range txt {
		d.offsets = append(d.offsets, i)
		if r > 0xffff {
			d.offsets = append(d.offsets, -1)
		}
		if r == '\n' {
			d.starts = append(d.starts, len(d.offsets))
		}
	}
	d.offsets = append(d.offsets, len(txt))
	d.problem = "Run a local check to see live Lean information."
	return d
}
func (d *document) start() {
	server, err := startLean(d)
	d.lean = server
	if err != nil {
		d.problem = err.Error()
	}
}

func (d *document) close() {
	if d != nil && d.lean != nil {
		d.lean.close()
	}
}
func (d *document) public() any {
	result := map[string]any{"id": d.id, "tabKey": d.tabKey, "name": d.name, "source": d.text, "original": d.original, "sample": d.sample, "modified": d.text != d.original, "virtual": d.virtual, "starter": d.starter}
	if d.workspace != "" {
		result["chatProject"] = d.workspace
	}
	if d.grhEdition != "" {
		result["grhEdition"] = d.grhEdition
		if rel, err := filepath.Rel(d.workspace, d.path); err == nil {
			result["grhFile"] = filepath.ToSlash(rel)
		}
	}
	if d.variation != nil {
		result["variation"] = true
		result["sampleContext"] = d.variation.Sample
	}
	if d.starter {
		template, _ := assets.ReadFile("examples/Addition.lean")
		source := string(template)
		// Existing installations keep their original example and its edit history.
		legacy := strings.ReplaceAll(source, "MIRA", "ProofLens")
		if d.original == legacy {
			source = legacy
		}
		result["starterSource"] = source
	}
	return result
}
func (d *document) pos(index int) position {
	line := sort.Search(len(d.starts), func(i int) bool { return d.starts[i] > index }) - 1
	return position{line, index - d.starts[line]}
}

var declaration = regexp.MustCompile(`^\s*(?:(?:private|protected|noncomputable|unsafe|partial|nonrec)\s+)*(?:theorem|lemma|example|def|abbrev|instance|opaque|axiom|structure|inductive|class)\b`)

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "\n… [excerpt shortened]"
}
func (d *document) passage(sel selection) (passage, error) {
	a, b := sel.Start, sel.End
	if a < 0 || b < a || b >= len(d.offsets) || d.offsets[a] < 0 || d.offsets[b] < 0 {
		return passage{}, errors.New("Invalid text selection. Select the passage again.")
	}
	if b-a > 24000 {
		return passage{}, errors.New("Select a passage under 24,000 characters.")
	}
	start, end := d.pos(a), d.pos(b)
	code := d.text[d.offsets[a]:d.offsets[b]]
	cursor := a == b
	if cursor {
		code = d.lines[start.Line]
	} else if end.Character == 0 && end.Line > start.Line {
		end = d.pos(b - 1)
	}
	header := ""
	for i := start.Line; i >= max(0, start.Line-300); i-- {
		if declaration.MatchString(d.lines[i]) {
			to := i
			for ; to < min(len(d.lines), i+20); to++ {
				if strings.Contains(d.lines[to], ":=") || strings.HasSuffix(strings.TrimSpace(d.lines[to]), " where") {
					to++
					break
				}
			}
			header = clip(strings.Join(d.lines[i:to], "\n"), 2000)
			break
		}
	}
	contextLines := []string{}
	lo, hi := max(0, start.Line-4), min(len(d.lines)-1, end.Line+4)
	for i := lo; i <= hi; i++ {
		if i > start.Line+3 && i < end.Line-3 {
			if i == start.Line+4 {
				contextLines = append(contextLines, "…")
			}
			continue
		}
		contextLines = append(contextLines, fmt.Sprintf("%d  %s", i+1, d.lines[i]))
	}
	return passage{File: d.name, First: start.Line + 1, Last: end.Line + 1, Start: start, End: end, Cursor: cursor, Code: code, Header: header, Nearby: clip(strings.Join(contextLines, "\n"), 5000)}, nil
}
func keyFor(p position) string { return fmt.Sprintf("%d:%d", p.Line, p.Character) }
func (d *document) fallback(p passage, reason string, record savedGoals) evidence {
	e := evidence{Mode: "source", Detail: reason, Start: goal{Kind: "unavailable"}, End: goal{Kind: "unavailable"}}
	if !d.sample {
		return e
	}
	a, aok := record.Positions[keyFor(p.Start)]
	b, bok := record.Positions[keyFor(p.End)]
	if aok {
		e.Start = a
	}
	if bok {
		e.End = b
	}
	if aok || bok {
		e.Mode = "recorded"
		e.Detail = record.Version
	}
	return e
}
func (d *document) read(ctx context.Context, sel selection, record savedGoals) (reading, error) {
	p, err := d.passage(sel)
	if err != nil {
		return reading{}, err
	}
	if d.lean == nil {
		return reading{p, d.fallback(p, d.problem, record)}, nil
	}
	if err = d.lean.wait(ctx); err != nil {
		return reading{p, d.fallback(p, err.Error(), record)}, nil
	}
	points := []position{p.Start, p.End}
	gs := [2]goal{}
	errs := [2]error{}
	var wg sync.WaitGroup
	count := 2
	if p.Start == p.End {
		count = 1
	}
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func(i int) { defer wg.Done(); gs[i], errs[i] = d.lean.goalAt(ctx, points[i]) }(i)
	}
	wg.Wait()
	if count == 1 {
		gs[1], errs[1] = gs[0], errs[0]
	}
	if errs[0] != nil && errs[1] != nil {
		return reading{p, d.fallback(p, errs[0].Error(), record)}, nil
	}
	e := evidence{Mode: "live", Start: gs[0], End: gs[1]}
	if errs[0] != nil {
		e.Start = goal{Kind: "unavailable", Text: errs[0].Error()}
	}
	if errs[1] != nil {
		e.End = goal{Kind: "unavailable", Text: errs[1].Error()}
	}
	d.lean.mu.Lock()
	for _, dg := range d.lean.diagnostics {
		if dg.Range.End.Line >= p.Start.Line && dg.Range.Start.Line <= p.End.Line && len(e.Diagnostics) < 8 {
			dg.Message = clip(dg.Message, 1200)
			e.Diagnostics = append(e.Diagnostics, dg)
		}
	}
	d.lean.mu.Unlock()
	return reading{p, e}, nil
}
func parseRecord(b []byte) savedGoals { var r savedGoals; _ = json.Unmarshal(b, &r); return r }
