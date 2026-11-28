package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

// The embedded view can inspect the active preview through the same Lean process as the editor.
func (a *app) widgetRequest(r *http.Request) (any, error) {
	var p struct {
		Doc, Action, Method string
		Params              json.RawMessage
		Revision            int
	}
	if err := decode(r, &p); err != nil {
		return nil, err
	}
	d, err := a.checked(p.Doc)
	if err != nil {
		return nil, err
	}
	s := d.lean
	if s == nil {
		return nil, errors.New("Check this file with Lean first.")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	if err = s.wait(ctx); err != nil {
		return nil, err
	}
	if p.Action == "state" {
		s.mu.Lock()
		defer s.mu.Unlock()
		state := map[string]any{"uri": s.uri, "revision": s.widgetRevision, "version": s.version}
		if p.Revision < 0 {
			state["initialize"] = s.widgetInit
		}
		if p.Revision != s.widgetRevision {
			state["progress"] = s.widgetProgress
			state["diagnostics"] = s.widgetDiagnostics
		}
		return state, nil
	}
	if len(p.Params) > 2<<20 {
		return nil, errors.New("Infoview request is too large.")
	}
	var target struct {
		URI          string
		TextDocument struct{ URI string }
	}
	if json.Unmarshal(p.Params, &target) != nil {
		return nil, errors.New("Invalid Infoview request.")
	}
	for _, uri := range []string{target.URI, target.TextDocument.URI} {
		if uri != "" && !sameFileURI(uri, s.uri) {
			return nil, errors.New("Select a position in the current file.")
		}
	}
	switch p.Method {
	case "$/lean/rpc/connect", "$/lean/rpc/call", "$/lean/plainGoal", "$/lean/plainTermGoal", "textDocument/definition":
		if p.Action != "request" {
			return nil, errors.New("Expected an Infoview request.")
		}
		result, err := s.request(ctx, p.Method, p.Params)
		var rpc *rpcError
		if errors.As(err, &rpc) {
			return map[string]any{"error": rpc}, nil
		}
		if err != nil {
			return nil, err
		}
		return map[string]any{"result": result}, nil
	case "$/lean/rpc/release", "$/lean/rpc/keepAlive":
		if p.Action == "notify" {
			return nil, s.notify(p.Method, p.Params)
		}
	}
	return nil, errors.New("Unsupported Infoview action.")
}
