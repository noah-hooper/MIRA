package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

type localModels struct {
	mu     sync.Mutex
	meters usage
	client *http.Client
}

func newLocalModels() *localModels {
	return &localModels{client: &http.Client{
		Timeout: 3 * time.Minute, Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}
func (l *localModels) call(ctx context.Context, method, path string, body any, out any) error {
	var data io.Reader
	if body != nil {
		b, e := json.Marshal(body)
		if e != nil {
			return e
		}
		data = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://127.0.0.1:11434/api/"+path, data)
	if err != nil {
		return err
	}
	if data != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	r, err := l.client.Do(req)
	if err != nil {
		return errors.New("Start Ollama on this computer and choose Refresh.")
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return errors.New("The local Ollama service could not complete this request.")
	}
	if json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(out) != nil {
		return errors.New("Ollama returned an unreadable response.")
	}
	return nil
}

type modelTag struct {
	Name        string
	RemoteModel string `json:"remote_model"`
	RemoteHost  string `json:"remote_host"`
	Size        int64
}

func (l *localModels) tags(ctx context.Context) ([]modelTag, error) {
	var out struct{ Models []modelTag }
	if err := l.call(ctx, "GET", "tags", nil, &out); err != nil {
		return nil, err
	}
	var valid []modelTag
	for _, m := range out.Models {
		name := strings.ToLower(m.Name)
		if m.Size <= 0 || name == "" || len(name) > 180 || strings.Contains(name, "cloud") || m.RemoteHost != "" || m.RemoteModel != "" {
			continue
		}
		valid = append(valid, m)
	}
	return valid, nil
}
func (l *localModels) model(ctx context.Context, tag modelTag) (planModel, error) {
	var show struct {
		Info        map[string]any `json:"model_info"`
		Caps        []string       `json:"capabilities"`
		RemoteModel string         `json:"remote_model"`
		RemoteHost  string         `json:"remote_host"`
		Thinking    struct {
			Values  []any
			Default any
		}
	}
	err := l.call(ctx, "POST", "show", map[string]string{"model": tag.Name}, &show)
	if err != nil {
		return planModel{}, err
	}
	// Require local weight metadata. Cloud-backed aliases also identify their remote in /api/show.
	arch, _ := show.Info["general.architecture"].(string)
	if arch == "" || show.RemoteHost != "" || show.RemoteModel != "" || !slices.Contains(show.Caps, "completion") {
		return planModel{}, errors.New("Choose a downloaded local chat model.")
	}
	m := planModel{ID: tag.Name, Name: tag.Name}
	asLevel := func(v any) string {
		switch t := v.(type) {
		case string:
			return t
		case bool:
			if t {
				return "on"
			}
			return "off"
		}
		return ""
	}
	for _, v := range show.Thinking.Values {
		if level := asLevel(v); level != "" {
			m.Efforts = append(m.Efforts, level)
		}
	}
	m.Default = asLevel(show.Thinking.Default)
	if len(m.Efforts) == 1 && m.Efforts[0] == "off" {
		m.Efforts = nil
		m.Default = ""
	}
	return m, nil
}
func (a *app) localRequest(r *http.Request) (any, error) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	l := a.local
	tags, err := l.tags(ctx)
	if err != nil {
		return nil, err
	}
	if r.URL.Path == "/api/local/models" {
		var out []planModel
		for _, tag := range tags {
			m, e := l.model(ctx, tag)
			if e == nil {
				out = append(out, m)
			}
		}
		l.mu.Lock()
		u := l.meters
		l.mu.Unlock()
		c := connection{Sharing: len(out) > 0, Models: out, Usage: u}
		if len(out) == 0 {
			c.Detail = "Download a chat model in Ollama, then choose Refresh."
		}
		return c, nil
	}
	if !a.askMu.TryLock() {
		return nil, errors.New("Another reply is in progress.")
	}
	defer a.askMu.Unlock()
	var q askRequest
	if e := decode(r, &q); e != nil {
		return nil, e
	}
	if _, e := a.document(q.Doc); e != nil {
		return nil, e
	}
	i := slices.IndexFunc(tags, func(t modelTag) bool { return t.Name == q.Model })
	if i < 0 {
		return nil, errors.New("Choose a downloaded local model.")
	}
	m, err := l.model(ctx, tags[i])
	if err != nil {
		return nil, err
	}
	input, err := assistantInput(q)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{"model": m.ID, "stream": false, "messages": []map[string]string{{"role": "system", "content": instructions(q)}, {"role": "user", "content": input}}}
	if q.Effort != "" {
		if !slices.Contains(m.Efforts, q.Effort) {
			return nil, errors.New("Choose an effort supported by this model.")
		}
		switch q.Effort {
		case "on":
			payload["think"] = true
		case "off":
			payload["think"] = false
		default:
			payload["think"] = q.Effort
		}
	}
	var reply struct {
		Done    bool
		Message struct{ Content string }
		Input   int `json:"prompt_eval_count"`
		Output  int `json:"eval_count"`
	}
	if err = l.call(ctx, "POST", "chat", payload, &reply); err != nil {
		return nil, err
	}
	if !reply.Done || strings.TrimSpace(reply.Message.Content) == "" {
		return nil, errors.New("The local model did not finish its answer.")
	}
	var active struct {
		Models []struct {
			Name    string
			Context int `json:"context_length"`
		}
	}
	window := 0
	if e := l.call(ctx, "GET", "ps", nil, &active); e == nil {
		for _, v := range active.Models {
			if v.Name == m.Name {
				window = v.Context
				break
			}
		}
	}
	l.mu.Lock()
	l.meters.Replies++
	l.meters.LastWindow = window
	l.meters.LastInput = reply.Input
	l.meters.LastModel = m.Name
	l.meters.Input += reply.Input
	l.meters.Output += reply.Output
	u := l.meters
	l.mu.Unlock()
	return replyEnvelope(q, reply.Message.Content, m.Name, u)
}
