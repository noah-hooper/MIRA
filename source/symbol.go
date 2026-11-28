package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"path"
	"strings"
	"sync"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

type symbolHit struct {
	Doc    string   `json:"doc"`
	Offset int      `json:"offset"`
	Goal   *goalHit `json:"goal,omitempty"`
}

type goalHit struct {
	Index  int    `json:"index"`
	Offset int    `json:"offset"`
	Text   string `json:"text"`
	Kind   string `json:"kind"`
}

type symbolCard struct {
	Mode          string   `json:"mode"`
	Label         string   `json:"label"`
	Line          int      `json:"line"`
	Summary       string   `json:"summary,omitempty"`
	Requires      []string `json:"requires,omitempty"`
	Gives         string   `json:"gives,omitempty"`
	Use           string   `json:"use,omitempty"`
	Before        string   `json:"before,omitempty"`
	After         string   `json:"after,omitempty"`
	Signature     string   `json:"signature,omitempty"`
	TypeAtPoint   string   `json:"typeAtPoint,omitempty"`
	Docs          string   `json:"docs,omitempty"`
	Defined       string   `json:"defined,omitempty"`
	DefinedLine   int      `json:"definedLine,omitempty"`
	Detail        string   `json:"detail,omitempty"`
	SourceRange   *[2]int  `json:"sourceRange,omitempty"`
	PlainLanguage bool     `json:"plainLanguage,omitempty"`
	hoverRange    *span
	expanded      string
}

type defLocation struct {
	URI       string `json:"uri"`
	Range     span   `json:"range"`
	TargetURI string `json:"targetUri"`
	Selection span   `json:"targetSelectionRange"`
}

// Normalize both Location and LocationLink replies. The UI only receives a filename and line.
func definition(raw json.RawMessage) defLocation {
	var locations []defLocation
	if err := json.Unmarshal(raw, &locations); err != nil {
		var loc defLocation
		if json.Unmarshal(raw, &loc) == nil {
			locations = []defLocation{loc}
		}
	}
	for _, loc := range locations {
		if loc.TargetURI != "" {
			loc.URI, loc.Range = loc.TargetURI, loc.Selection
		}
		if loc.URI != "" {
			return loc
		}
	}
	return defLocation{}
}

func utf16Length(text string) int {
	n := 0
	for _, r := range text {
		n += utf16.RuneLen(r)
	}
	return n
}

func leanNameRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) || r == '_' || r == '\'' || r == '!' || r == '?'
}

// The supplied index is a UTF-8 byte boundary inside this line, derived from the document's UTF-16 map.
func wordAt(line string, at int) (string, int) {
	if at < 0 || at >= len(line) {
		return "", at
	}
	r, size := utf8.DecodeRuneInString(line[at:])
	if unicode.IsSpace(r) {
		return "", at
	}
	end := at + size
	if !leanNameRune(r) {
		return string(r), end
	}
	start := at
	for start > 0 {
		c, n := utf8.DecodeLastRuneInString(line[:start])
		if !leanNameRune(c) {
			break
		}
		start -= n
	}
	for end < len(line) {
		c, n := utf8.DecodeRuneInString(line[end:])
		if !leanNameRune(c) {
			break
		}
		end += n
	}
	return line[start:end], end
}

func (d *document) inspectSymbol(ctx context.Context, hit symbolHit) (symbolCard, error) {
	if hit.Offset < 0 || hit.Offset >= len(d.offsets) || d.offsets[hit.Offset] < 0 {
		return symbolCard{}, errors.New("Choose a symbol in the open proof.")
	}
	pos := d.pos(hit.Offset)
	line := d.lines[pos.Line]
	word, end := wordAt(line, d.offsets[hit.Offset]-d.offsets[d.starts[pos.Line]])
	card := symbolCard{Mode: "none", Label: word, Line: pos.Line + 1}
	if hit.Goal != nil {
		if hit.Goal.Index < 0 || hit.Goal.Index > 1024 || len(hit.Goal.Text) > 100000 || (hit.Goal.Kind != "tactic" && hit.Goal.Kind != "term") {
			return card, errors.New("Select a symbol in the current Lean goal.")
		}
	} else if word == "" {
		return card, nil
	}
	if d.lean == nil {
		card.Mode, card.Detail = "unavailable", d.problem
		return card, nil
	}
	if err := d.lean.wait(ctx); err != nil {
		card.Mode, card.Detail = "unavailable", err.Error()
		return card, nil
	}

	var loc defLocation
	var err error
	if hit.Goal != nil {
		loc, err = d.lean.inspectGoal(ctx, pos, *hit.Goal, &card)
	} else {
		loc, err = d.lean.inspectSource(ctx, pos, &card)
	}
	if err != nil {
		card.Mode, card.Detail = "unavailable", err.Error()
		return card, nil
	}
	if card.Mode != "live" {
		return card, nil
	}
	startByte := end - len(word)
	if hit.Goal == nil && card.hoverRange != nil {
		r := card.hoverRange
		if r.Start.Line == pos.Line && r.End.Line == pos.Line {
			first, last := d.starts[pos.Line]+r.Start.Character, d.starts[pos.Line]+r.End.Character
			if first >= d.starts[pos.Line] && first <= hit.Offset && hit.Offset < last && last < len(d.offsets) && d.offsets[first] >= 0 && d.offsets[last] >= 0 {
				spelling := d.text[d.offsets[first]:d.offsets[last]]
				if qualifiedName.MatchString(spelling) {
					card.Label = spelling
					startByte = d.offsets[first] - d.offsets[d.starts[pos.Line]]
					end = startByte + len(spelling)
				}
			}
		}
	}
	parsed, _ := url.Parse(loc.URI)
	defPath := ""
	if parsed != nil && parsed.Scheme == "file" {
		defPath = parsed.Path
		card.Defined, card.DefinedLine = path.Base(defPath), loc.Range.Start.Line+1
	}
	// Whole-line endpoints keep a nested argument's type separate from what the complete tactic did.
	first := len(line) - len(strings.TrimLeftFunc(line, unicode.IsSpace))
	start := position{pos.Line, utf16Length(line[:first])}
	stop := position{pos.Line, utf16Length(line)}
	var contexts [2]string
	var wg sync.WaitGroup
	for i, p := range []position{start, stop} {
		wg.Add(1)
		go func(i int, p position) {
			defer wg.Done()
			g, e := d.lean.goalAt(ctx, p)
			if e == nil {
				contexts[i] = targetSummary(g)
			}
		}(i, p)
	}
	wg.Wait()
	card.Before, card.After = contexts[0], contexts[1]
	applySymbolGuide(&card, defPath, line, end, hit.Goal != nil)
	if hit.Goal == nil && strings.HasPrefix(line[startByte:], card.Label) {
		a := d.starts[pos.Line] + utf16Length(line[:startByte])
		card.SourceRange = &[2]int{a, a + utf16Length(card.Label)}
	}
	return card, nil
}

func targetSummary(g goal) string {
	if g.Kind == "closed" {
		return "No open goals."
	}
	if g.Kind != "tactic" {
		return ""
	}
	var targets []string
	for _, s := range strings.Split(g.Text, "\n\n") {
		if i := strings.LastIndex(s, "⊢ "); i >= 0 {
			targets = append(targets, s[i:])
		}
	}
	return clip(strings.Join(targets, "\n"), 1100)
}

func (s *leanServer) inspectSource(ctx context.Context, p position, c *symbolCard) (defLocation, error) {
	params := map[string]any{"textDocument": map[string]string{"uri": s.uri}, "position": p}
	hover, err := s.request(ctx, "textDocument/hover", params)
	if err != nil {
		return defLocation{}, err
	}
	var h *struct {
		Range    *span `json:"range"`
		Contents struct {
			Value string `json:"value"`
		} `json:"contents"`
	}
	if err = json.Unmarshal(hover, &h); err != nil {
		return defLocation{}, err
	}
	if h == nil || strings.TrimSpace(h.Contents.Value) == "" {
		return defLocation{}, nil
	}
	c.Mode = "live"
	c.hoverRange = h.Range
	sig, docs := hoverParts(h.Contents.Value)
	c.Signature, c.Docs = clip(sig, 4500), clip(docs, 6500)
	d, err := s.request(ctx, "textDocument/definition", params)
	if err != nil {
		return defLocation{}, nil
	} // The hover still provides authoritative type information.
	loc := definition(d)
	if loc.URI == "" && c.Signature != "" {
		loc = s.localDefinition(ctx, params)
	}
	return loc, nil
}

// A standalone file can have a fully resolved local constant but an empty
// go-to-definition reply. Intersect Lean's references with its own declaration
// ranges; this also distinguishes two names with identical spellings.
func (s *leanServer) localDefinition(ctx context.Context, params map[string]any) defLocation {
	var none defLocation
	raw, err := s.request(ctx, "textDocument/documentHighlight", params)
	var hits []struct {
		Range span `json:"range"`
	}
	if err != nil || json.Unmarshal(raw, &hits) != nil || len(hits) == 0 {
		return none
	}
	s.mu.Lock()
	decls := s.declarations
	s.mu.Unlock()
	if decls == nil {
		type entry struct {
			Selection span    `json:"selectionRange"`
			Children  []entry `json:"children"`
		}
		raw, err = s.request(ctx, "textDocument/documentSymbol", map[string]any{"textDocument": params["textDocument"]})
		var entries []entry
		if err != nil || json.Unmarshal(raw, &entries) != nil {
			return none
		}
		decls = make(map[span]bool)
		for len(entries) > 0 {
			e := entries[len(entries)-1]
			entries = entries[:len(entries)-1]
			if e.Selection.End != e.Selection.Start {
				decls[e.Selection] = true
			}
			entries = append(entries, e.Children...)
		}
		s.mu.Lock()
		s.declarations = decls
		s.mu.Unlock()
	}
	var found defLocation
	for _, h := range hits {
		if !decls[h.Range] {
			continue
		}
		if found.URI != "" && found.Range != h.Range {
			return none
		}
		found = defLocation{URI: s.uri, Range: h.Range}
	}
	return found
}
