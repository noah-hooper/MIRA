package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf16"
)

type draftChange struct {
	From   int    `json:"from"`
	To     int    `json:"to"`
	Insert string `json:"insert"`
}
type suggestion struct {
	Title   string        `json:"title"`
	Changes []draftChange `json:"changes,omitempty"`
	Resolve string        `json:"resolve,omitempty"`
}
type lspEdit struct {
	Range   *span   `json:"range"`
	NewText *string `json:"newText"`
}
type lspAction struct {
	Title    string
	Kind     string
	Command  json.RawMessage
	Disabled *struct{}
	Data     json.RawMessage
	Edit     *struct {
		Changes         map[string][]lspEdit
		DocumentChanges []struct {
			Kind         string
			TextDocument *struct {
				URI     string
				Version *int
			}
			Edits []lspEdit
		}
	}
}

func (d *document) sourceOffset(p position) (int, bool) {
	if p.Line < 0 || p.Line >= len(d.starts) || p.Character < 0 {
		return 0, false
	}
	start := d.starts[p.Line]
	end := len(d.offsets) - 1
	if p.Line+1 < len(d.starts) {
		end = d.starts[p.Line+1] - 1
	}
	if p.Character > end-start || d.offsets[start+p.Character] < 0 {
		return 0, false
	}
	return start + p.Character, true
}

// Translate the complete edit or none of it. A suggestion only changes the open draft.
func (d *document) localAction(a lspAction) (suggestion, bool) {
	if a.Title == "" || a.Disabled != nil || (len(a.Command) > 0 && string(a.Command) != "null") || a.Edit == nil {
		return suggestion{}, false
	}
	var edits []lspEdit
	for uri, list := range a.Edit.Changes {
		if !sameFileURI(uri, d.lean.uri) {
			return suggestion{}, false
		}
		edits = append(edits, list...)
	}
	for _, change := range a.Edit.DocumentChanges {
		id := change.TextDocument
		if change.Kind != "" || id == nil || !sameFileURI(id.URI, d.lean.uri) || (id.Version != nil && *id.Version != d.version) {
			return suggestion{}, false
		}
		edits = append(edits, change.Edits...)
	}
	out := suggestion{Title: a.Title}
	for _, edit := range edits {
		if edit.Range == nil || edit.NewText == nil {
			return suggestion{}, false
		}
		lo, ok := d.sourceOffset(edit.Range.Start)
		hi, valid := d.sourceOffset(edit.Range.End)
		if !ok || !valid || hi < lo {
			return suggestion{}, false
		}
		out.Changes = append(out.Changes, draftChange{lo, hi, *edit.NewText})
	}
	sort.SliceStable(out.Changes, func(i, j int) bool { return out.Changes[i].From < out.Changes[j].From })
	for i := 1; i < len(out.Changes); i++ {
		if out.Changes[i].From < out.Changes[i-1].To {
			return suggestion{}, false
		}
	}
	return out, len(out.Changes) > 0
}

func (d *document) codeActions(ctx context.Context, p position, resolve string) ([]suggestion, error) {
	server := d.lean
	server.mu.Lock()
	diags := []diagnostic{}
	for _, v := range server.diagnostics {
		if v.Range.Start.Line <= p.Line && v.Range.End.Line >= p.Line {
			diags = append(diags, v)
		}
	}
	server.mu.Unlock()
	params := map[string]any{"textDocument": map[string]string{"uri": server.uri}, "range": span{p, p}, "context": map[string]any{"diagnostics": diags}}
	raw, err := server.request(ctx, "textDocument/codeAction", params)
	if err != nil {
		return nil, err
	}
	var rows []json.RawMessage
	if err = json.Unmarshal(raw, &rows); err != nil {
		return nil, err
	}
	out := []suggestion{}
	for _, row := range rows {
		var a lspAction
		if json.Unmarshal(row, &a) != nil || a.Disabled != nil || a.Title == "" {
			continue
		}
		if a.Edit == nil && len(a.Data) > 0 && len(a.Command) == 0 {
			key := fmt.Sprintf("%x", sha256.Sum256(row))
			if resolve == "" {
				out = append(out, suggestion{Title: a.Title, Resolve: key})
				continue
			}
			if key != resolve {
				continue
			}
			res, err := server.request(ctx, "codeAction/resolve", row)
			if err != nil {
				return nil, err
			}
			if json.Unmarshal(res, &a) != nil {
				continue
			}
		} else if resolve != "" {
			continue
		}
		if item, ok := d.localAction(a); ok {
			out = append(out, item)
		}
	}
	return out, nil
}

// Ask the project's Lean in a separate in-memory document with the original file path.
// The live editor and the source on disk keep their version throughout the search.
func (d *document) suggestStep(ctx context.Context, from, to int, prefix string) ([]suggestion, error) {
	if from < 0 || to < from || to >= len(d.offsets) || d.offsets[from] < 0 || d.offsets[to] < 0 || len(prefix) > 600 ||
		(strings.TrimSpace(prefix) != "" && strings.TrimSpace(prefix) != "by") {
		return nil, errors.New("Select a tactic or a blank proof step.")
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	const probe = "try?"
	source := d.text[:d.offsets[from]] + prefix + probe + d.text[d.offsets[to]:]
	trial := newDocument(d.path, source, source, false)
	trial.start()
	if trial.lean == nil {
		return nil, errors.New(trial.problem)
	}
	defer trial.close()
	if err := trial.lean.wait(ctx); err != nil {
		return nil, err
	}
	at := from + len(utf16.Encode([]rune(prefix)))
	candidates, err := trial.codeActions(ctx, trial.pos(at), "")
	if err != nil {
		return nil, err
	}
	out := []suggestion{}
	for _, s := range candidates {
		if len(s.Changes) != 1 {
			continue
		}
		e := s.Changes[0]
		if e.From != at || e.To != at+len(probe) || e.Insert == probe {
			continue
		}
		out = append(out, suggestion{Title: e.Insert, Changes: []draftChange{{from, to, prefix + e.Insert}}})
	}
	return out, nil
}
