package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode"
)

// Lean attaches references to the subexpressions of a pretty-printed goal.
// Acquire them only when a reader taps, resolve the hit on the server, and
// release them before returning. No expiring Lean reference is kept in the UI.
type goalLookup struct {
	server   *leanServer
	position position
	session  json.RawMessage
	refs     []any
}

func collectRefs(v any, refs *[]any) {
	switch v := v.(type) {
	case map[string]any:
		if len(v) == 1 && (v["p"] != nil || v["$ref"] != nil) {
			*refs = append(*refs, v)
			return
		}
		for _, child := range v {
			collectRefs(child, refs)
		}
	case []any:
		for _, child := range v {
			collectRefs(child, refs)
		}
	}
}

func (g *goalLookup) call(ctx context.Context, method string, params any) (any, error) {
	raw, err := g.server.request(ctx, "$/lean/rpc/call", map[string]any{
		"textDocument": map[string]string{"uri": g.server.uri}, "position": g.position,
		"sessionId": g.session, "method": "Lean.Widget." + method, "params": params,
	})
	if err != nil {
		return nil, err
	}
	var data any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err = dec.Decode(&data); err != nil {
		return nil, err
	}
	collectRefs(data, &g.refs)
	return data, nil
}

func (g *goalLookup) release() {
	if len(g.refs) > 0 {
		_ = g.server.notify("$/lean/rpc/release", map[string]any{"uri": g.server.uri, "sessionId": g.session, "refs": g.refs})
	}
}

type taggedHit struct {
	ref  any
	text string
}

// Offset is in non-whitespace code points. Lean's plain and tagged renderers may
// wrap the same goal differently. Verify their complete text before using a hit.
func matchTagged(v any, at int) (string, taggedHit) {
	var b strings.Builder
	cursor := 0
	var best taggedHit
	var walk func(any)
	walk = func(v any) {
		m, _ := v.(map[string]any)
		if s, ok := m["text"].(string); ok {
			b.WriteString(s)
			for _, r := range s {
				if !unicode.IsSpace(r) {
					cursor++
				}
			}
			return
		}
		if pair, ok := m["tag"].([]any); ok && len(pair) == 2 {
			start, byteStart := cursor, b.Len()
			walk(pair[1])
			if best.ref == nil && start <= at && at < cursor {
				meta, _ := pair[0].(map[string]any)
				if ref := meta["info"]; ref != nil {
					best = taggedHit{ref, b.String()[byteStart:b.Len()]}
				}
			}
			return
		}
		children, _ := m["append"].([]any)
		for _, child := range children {
			walk(child)
		}
	}
	walk(v)
	return b.String(), best
}

func (s *leanServer) inspectGoal(ctx context.Context, pos position, hit goalHit, c *symbolCard) (defLocation, error) {
	var none defLocation
	expected, offset, ok := nonspaceIndex(hit.Text, hit.Offset)
	if !ok {
		return none, errors.New("Choose a symbol inside the displayed goal.")
	}
	raw, err := s.request(ctx, "$/lean/rpc/connect", map[string]string{"uri": s.uri})
	if err != nil {
		return none, err
	}
	var conn struct {
		ID json.RawMessage `json:"sessionId"`
	}
	if err = json.Unmarshal(raw, &conn); err != nil || len(conn.ID) == 0 {
		return none, errors.New("Lean could not open the goal for inspection.")
	}
	g := goalLookup{server: s, session: conn.ID, position: pos}
	defer g.release()
	method := "getInteractiveGoals"
	if hit.Kind == "term" {
		method = "getInteractiveTermGoal"
	}
	data, err := g.call(ctx, method, map[string]any{"textDocument": map[string]string{"uri": s.uri}, "position": pos})
	if err != nil {
		return none, err
	}
	obj, _ := data.(map[string]any)
	if hit.Kind == "tactic" {
		goals, _ := obj["goals"].([]any)
		if hit.Index >= len(goals) {
			return none, nil
		}
		obj, _ = goals[hit.Index].(map[string]any)
	}
	txt, chosen := matchTagged(obj["type"], offset)
	canonical, _, _ := nonspaceIndex(txt, -1)
	if canonical != expected || chosen.ref == nil {
		return none, nil
	}
	c.Label = clip(strings.TrimSpace(chosen.text), 380)
	data, err = g.call(ctx, "InteractiveDiagnostics.infoToInteractive", chosen.ref)
	if err != nil {
		return none, err
	}
	popup, _ := data.(map[string]any)
	typeText, _ := matchTagged(popup["type"], -1)
	c.expanded, _ = matchTagged(popup["exprExplicit"], -1)
	c.TypeAtPoint = clip(typeText, 3000)
	c.Docs, _ = popup["doc"].(string)
	c.Docs = clip(c.Docs, 6500)
	c.Signature = c.Label + " : " + clip(typeText, 3000)
	c.Mode = "live"

	data, err = g.call(ctx, "getGoToLocation", map[string]any{"kind": "definition", "info": chosen.ref})
	if err != nil {
		return none, nil
	}
	raw, err = json.Marshal(data)
	if err != nil {
		return none, err
	}
	loc := definition(raw)
	if loc.URI == s.uri {
		// For an application Lean may return only its instantiated type. Hovering
		// its definition also supplies the declaration's documentation.
		var decl symbolCard
		if _, e := s.inspectSource(ctx, loc.Range.Start, &decl); e == nil && decl.Mode == "live" {
			if decl.Docs != "" {
				c.Docs = decl.Docs
			}
			if decl.Signature != "" {
				c.Signature = decl.Signature
			}
		}
	}
	return loc, nil
}
