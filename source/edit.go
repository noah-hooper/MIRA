package main

import (
	"context"
	"errors"
	"sort"
	"strings"
)

type checkResult struct {
	Action       string       `json:"action,omitempty"`
	Output       string       `json:"output,omitempty"`
	Status       string       `json:"status"`
	Preview      string       `json:"preview,omitempty"`
	Detail       string       `json:"detail,omitempty"`
	Diagnostics  []diagnostic `json:"diagnostics,omitempty"`
	Messages     []diagnostic `json:"messages,omitempty"`
	MessageTotal int          `json:"messageTotal,omitempty"`
	Total        int          `json:"total"`
}

func (d *document) checkFile(ctx context.Context) (checkResult, error) {
	if d.lean == nil {
		return checkResult{}, errors.New(d.problem)
	}
	s := d.lean
	if err := s.wait(ctx); err != nil {
		return checkResult{}, err
	}
	// Lean sends the completed snapshot's diagnostics before replying to this request.
	if _, err := s.request(ctx, "textDocument/waitForDiagnostics", map[string]any{"uri": s.uri, "version": d.version}); err != nil {
		return checkResult{}, err
	}
	s.mu.Lock()
	if s.version != d.version {
		s.mu.Unlock()
		return checkResult{}, errors.New("The draft changed.")
	}
	messages := append([]diagnostic(nil), s.diagnostics...)
	s.mu.Unlock()
	return summarizeDiagnostics(messages), nil
}

func summarizeDiagnostics(messages []diagnostic) checkResult {
	sort.SliceStable(messages, func(i, j int) bool {
		if messages[i].Severity != messages[j].Severity {
			return messages[i].Severity < messages[j].Severity
		}
		return messages[i].Range.Start.Line < messages[j].Range.Start.Line
	})
	result := checkResult{Status: "accepted"}
	for _, dg := range messages {
		if dg.Severity == 3 || dg.Severity == 4 {
			result.MessageTotal++
			if len(result.Messages) < 200 {
				dg.Message = clip(dg.Message, 6000)
				result.Messages = append(result.Messages, dg)
			}
		}
		if dg.Severity != 1 && dg.Severity != 2 {
			continue
		}
		if dg.Severity == 1 {
			result.Status = "errors"
		} else if result.Status == "accepted" && strings.Contains(dg.Message, "declaration uses") && strings.Contains(dg.Message, "sorry") {
			result.Status = "incomplete"
		}
		result.Total++
		if len(result.Diagnostics) < 200 {
			dg.Message = clip(dg.Message, 3200)
			result.Diagnostics = append(result.Diagnostics, dg)
		}
	}
	return result
}
