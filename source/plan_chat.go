package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
)

type planModel struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Efforts []string `json:"efforts"`
	Default string   `json:"default"`
	Context int      `json:"context,omitempty"`
}
type usage struct {
	Input      int    `json:"input_tokens"`
	Output     int    `json:"output_tokens"`
	Replies    int    `json:"replies"`
	LastInput  int    `json:"lastInput"`
	LastWindow int    `json:"lastWindow"`
	LastModel  string `json:"lastModel"`
}
type connection struct {
	HistoryKey  string       `json:"historyKey,omitempty"`
	NeedsCLI    bool         `json:"needsCLI,omitempty"`
	Preference  *modelChoice `json:"preference,omitempty"`
	Signed      bool         `json:"signed"`
	Sharing     bool         `json:"sharing"`
	Email       string       `json:"email,omitempty"`
	SessionOnly bool         `json:"sessionOnly,omitempty"`
	Models      []planModel  `json:"models"`
	Usage       usage        `json:"usage"`
	Limited     bool         `json:"limited"`
	Detail      string       `json:"detail,omitempty"`
}

func planError(code string, status int) error {
	switch code {
	case "subscription_sharing_usage_limit_exceeded":
		return errors.New("ChatGPT reports a usage limit for this app or plan. Open Manage usage to review it.")
	case "subscription_sharing_usage_unavailable":
		return errors.New("ChatGPT could not confirm plan usage. Try again later.")
	case "subscription_sharing_user_not_eligible":
		return errors.New("This account or workspace is ineligible for ChatGPT plan sharing.")
	}
	switch status {
	case 401, 403:
		return errors.New("This ChatGPT connection lacks permission. Check your plan or sign in again.")
	case 429:
		return errors.New("ChatGPT is limiting requests. Review usage or try again later.")
	case 400, 404:
		return errors.New("ChatGPT could not use this selection. Refresh the model list and try again.")
	}
	return errors.New("ChatGPT could not complete the request. Check your connection and try again.")
}
func (p *planClient) request(ctx context.Context, method, path, token string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, resource+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
	}
	r, err := p.http.Do(req)
	if err != nil {
		return nil, errors.New("Could not reach ChatGPT.")
	}
	if r.StatusCode != 200 {
		defer r.Body.Close()
		var out struct{ Error struct{ Code string } }
		_ = json.NewDecoder(io.LimitReader(r.Body, 65536)).Decode(&out)
		if out.Error.Code == "subscription_sharing_usage_limit_exceeded" {
			p.limit = true
		}
		return nil, planError(out.Error.Code, r.StatusCode)
	}
	return r, nil
}
func readModels(r io.Reader) ([]planModel, error) {
	var payload struct {
		Models []struct {
			Slug       string
			Name       string `json:"display_name"`
			Visibility string
			Window     int                       `json:"context_window"`
			Default    string                    `json:"default_reasoning_level"`
			Levels     []struct{ Effort string } `json:"supported_reasoning_levels"`
		}
	}
	if err := json.NewDecoder(io.LimitReader(r, 6<<20)).Decode(&payload); err != nil {
		return nil, errors.New("The ChatGPT model list could not be read.")
	}
	var models []planModel
	for _, m := range payload.Models {
		if m.Visibility != "list" || m.Slug == "" || len(m.Slug) > 180 {
			continue
		}
		v := planModel{ID: m.Slug, Name: m.Name, Context: m.Window, Default: m.Default}
		if v.Name == "" {
			v.Name = v.ID
		}
		for _, l := range m.Levels {
			if l.Effort != "" && len(l.Effort) <= 32 && !slices.Contains(v.Efforts, l.Effort) {
				v.Efforts = append(v.Efforts, l.Effort)
			}
		}
		if !slices.Contains(v.Efforts, v.Default) {
			v.Default = ""
		}
		models = append(models, v)
	}
	if len(models) == 0 {
		return nil, errors.New("ChatGPT returned no available models for this connection.")
	}
	return models, nil
}
func (p *planClient) catalogLocked(ctx context.Context, token string) error {
	p.models = nil
	r, err := p.request(ctx, "GET", "/models", token, nil)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	p.models, err = readModels(r.Body)
	return err
}
func (p *planClient) status(ctx context.Context, refresh bool) (connection, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.initLocked(); err != nil {
		return connection{}, err
	}
	var detail string
	if p.account.canUsePlan() && (refresh || len(p.models) == 0) {
		t, err := p.accessLocked(ctx)
		if err == nil {
			err = p.catalogLocked(ctx, t)
		}
		if err != nil {
			detail = err.Error()
		}
	}
	ac := p.account
	return connection{HistoryKey: planHistoryKey(ac), Signed: ac.Tokens.Access != "", Sharing: ac.canUsePlan(), Email: ac.Email, SessionOnly: p.transient, Models: p.models, Usage: p.meters, Limited: p.limit, Detail: detail}, nil
}

type turn struct {
	Role  string `json:"role"`
	Text  string `json:"text"`
	Range string `json:"range,omitempty"`
}
type excerpt struct {
	Scope       string `json:"scope,omitempty"`
	Workspace   string `json:"workspace,omitempty"`
	File        string `json:"file"`
	Range       string `json:"range"`
	Selection   string `json:"selection"`
	Nearby      string `json:"nearby"`
	Symbol      string `json:"symbol,omitempty"`
	Note        string `json:"note,omitempty"`
	Before      string `json:"before,omitempty"`
	After       string `json:"after,omitempty"`
	Diagnostic  string `json:"diagnostic,omitempty"`
	Catalog     string `json:"catalog,omitempty"`
	Readings    string `json:"readings,omitempty"`
	LookupFinal bool   `json:"lookupFinal,omitempty"`
}
type editDestination struct {
	Kind   string `json:"kind"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}
type askRequest struct {
	Doc, Question, Model, Effort string
	Intent, EditTarget           string
	Destination                  *editDestination
	Writeup                      bool
	Context                      excerpt
	History                      []turn
}

// Prefer recent turns and preserve the conclusion of a long mathematical reply.
func recentTurns(turns []turn) []turn {
	var history []turn
	budget := 18000
	for i := len(turns) - 1; i >= max(0, len(turns)-12) && budget >= 100; i-- {
		t := turns[i]
		if t.Role != "user" && t.Role != "assistant" {
			continue
		}
		text := []rune(t.Text)
		limit := min(budget, 6000)
		if len(text) > limit {
			half := (limit - 5) / 2
			t.Text = string(text[:half]) + "\n[…]\n" + string(text[len(text)-half:])
		}
		budget -= min(len(text), limit)
		t.Range = clip(t.Range, 100)
		history = append(history, t)
	}
	slices.Reverse(history)
	return history
}

func assistantInput(q askRequest) (string, error) {
	q.Question = strings.TrimSpace(q.Question)
	if q.Question == "" || len([]rune(q.Question)) > 3000 {
		return "", errors.New("Enter a question of up to 3,000 characters.")
	}
	if q.Intent != "" && q.Intent != "ask" && q.Intent != "edit" && q.Intent != "write" && q.Intent != "auto" && q.Intent != "document" {
		return "", errors.New("Unknown chat action.")
	}
	if len(q.EditTarget) > 64<<10 {
		return "", errors.New("Select a smaller passage for this edit.")
	}
	c := q.Context
	c.File = clip(c.File, 200)
	c.Workspace = clip(c.Workspace, 110000)
	c.Range = clip(c.Range, 60)
	c.Selection = clip(c.Selection, 4000)
	c.Nearby = clip(c.Nearby, 4000)
	c.Symbol = clip(c.Symbol, 200)
	c.Note = clip(c.Note, 1200)
	c.Before = clip(c.Before, 2000)
	c.After = clip(c.After, 2000)
	c.Diagnostic = clip(c.Diagnostic, 2500)
	c.Catalog = clip(c.Catalog, 14000)
	c.Readings = clip(c.Readings, 32000)
	var target *string
	var destination *editDestination
	if !q.Writeup && (q.Intent == "write" || q.Intent == "edit" || q.Intent == "auto" || q.Intent == "document") {
		// A pointer preserves the distinction between an empty editable target and a read-only question.
		target = &q.EditTarget
		if q.Destination != nil {
			dest := *q.Destination
			if (dest.Kind != "file" && dest.Kind != "cursor" && dest.Kind != "selection") || dest.Line < 1 || dest.Column < 1 {
				return "", errors.New("Select a valid editor position and try again.")
			}
			dest.Before, dest.After = clip(dest.Before, 500), clip(dest.After, 500)
			destination = &dest
		}
	}
	data, err := json.Marshal(struct {
		Passage      excerpt          `json:"passage"`
		Conversation []turn           `json:"conversation"`
		Question     string           `json:"question"`
		EditTarget   *string          `json:"editTarget,omitempty"`
		Destination  *editDestination `json:"destination,omitempty"`
		Intent       string           `json:"intent,omitempty"`
	}{c, recentTurns(q.History), q.Question, target, destination, q.Intent})
	return string(data), err
}

type streamEvent struct {
	Type, Delta string
	Error       struct{ Code string }
	Response    struct {
		Status string
		Usage  *usage
		Error  struct{ Code string }
		Output []struct {
			Type    string
			Content []struct{ Type, Text, Refusal string }
		}
	}
}

func readAnswer(r io.Reader) (string, *usage, string, error) {
	scan := bufio.NewScanner(io.LimitReader(r, 12<<20))
	scan.Buffer(make([]byte, 4096), 6<<20)
	var delta strings.Builder
	for scan.Scan() {
		line := scan.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		raw := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if raw == "[DONE]" {
			break
		}
		var ev streamEvent
		if json.Unmarshal([]byte(raw), &ev) != nil {
			continue
		}
		switch ev.Type {
		case "response.output_text.delta", "response.refusal.delta":
			if delta.Len()+len(ev.Delta) > 2<<20 {
				return "", nil, "", errors.New("The reply exceeded the display limit.")
			}
			delta.WriteString(ev.Delta)
		case "error", "response.failed", "response.incomplete":
			code := ev.Error.Code
			if code == "" {
				code = ev.Response.Error.Code
			}
			return "", nil, code, planError(code, 0)
		case "response.completed":
			if ev.Response.Status != "completed" {
				return "", nil, "", errors.New("ChatGPT did not finish the reply.")
			}
			var final []string
			for _, item := range ev.Response.Output {
				if item.Type == "message" {
					for _, c := range item.Content {
						switch c.Type {
						case "output_text":
							final = append(final, c.Text)
						case "refusal":
							final = append(final, c.Refusal)
						}
					}
				}
			}
			answer := strings.TrimSpace(strings.Join(final, "\n\n"))
			if answer == "" {
				answer = strings.TrimSpace(delta.String())
			}
			if answer == "" {
				return "", nil, "", errors.New("ChatGPT returned an empty reply.")
			}
			return answer, ev.Response.Usage, "", nil
		}
	}
	return "", nil, "", errors.New("The connection ended before ChatGPT finished. You can retry your question.")
}
func (p *planClient) answer(ctx context.Context, q askRequest) (any, error) {
	input, err := assistantInput(q)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	token, err := p.accessLocked(ctx)
	if err != nil {
		return nil, err
	}
	if p.limit {
		return nil, planError("subscription_sharing_usage_limit_exceeded", 429)
	}
	if err = p.catalogLocked(ctx, token); err != nil {
		return nil, err
	}
	var choice *planModel
	for i := range p.models {
		if p.models[i].ID == q.Model {
			choice = &p.models[i]
			break
		}
	}
	if choice == nil || (q.Effort != "" && !slices.Contains(choice.Efforts, q.Effort)) {
		return nil, errors.New("This model or reasoning effort is unavailable. Refresh your choices.")
	}
	payload := map[string]any{"model": choice.ID, "instructions": instructions(q), "input": []any{map[string]string{"role": "user", "content": input}}, "store": false, "stream": true}
	if q.Effort != "" {
		payload["reasoning"] = map[string]string{"effort": q.Effort}
	}
	b, _ := json.Marshal(payload)
	resp, err := p.request(ctx, "POST", "/responses", token, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	answer, u, code, err := readAnswer(resp.Body)
	if err != nil {
		if code == "subscription_sharing_usage_limit_exceeded" {
			p.limit = true
		}
		return nil, err
	}
	p.meters.Replies++
	if u != nil {
		p.meters.Input += u.Input
		p.meters.Output += u.Output
		p.meters.LastInput = u.Input
		p.meters.LastWindow = choice.Context
		p.meters.LastModel = choice.Name
	}
	return replyEnvelope(q, answer, choice.Name, p.meters)
}

func (a *app) assistantRequest(r *http.Request) (any, error) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	p := a.plan
	switch r.URL.Path {
	case "/api/login", "/api/logout":
		if !a.loginMu.TryLock() {
			return nil, errors.New("A sign-in change is already in progress.")
		}
		defer a.loginMu.Unlock()
		var err error
		if r.URL.Path == "/api/login" {
			var args struct{ Fresh bool }
			if e := decode(r, &args); e != nil {
				return nil, e
			}
			err = p.login(ctx, args.Fresh)
		} else {
			err = p.logout(ctx)
		}
		if err != nil {
			return nil, err
		}
		return p.status(ctx, true)
	case "/api/connection":
		var request struct{ Refresh, Resume bool }
		if err := decode(r, &request); err != nil {
			return nil, err
		}
		// A user can retry after changing an app limit in their ChatGPT settings.
		if request.Resume {
			p.mu.Lock()
			p.limit = false
			p.mu.Unlock()
		}
		return p.status(ctx, request.Refresh)
	default:
		if !a.askMu.TryLock() {
			return nil, errors.New("Another reply is in progress.")
		}
		defer a.askMu.Unlock()
		var q askRequest
		if err := decode(r, &q); err != nil {
			return nil, err
		}
		if _, err := a.document(q.Doc); err != nil {
			return nil, err
		}
		return p.answer(ctx, q)
	}
}
