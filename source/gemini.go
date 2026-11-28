package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The editor talks only to Google's public editor protocol. The official CLI
// owns authentication. Its workspace contains one tool-free primary agent.
const geminiProfile = `---
name: mira-proof
description: Collaborate on mathematics and Lean, including writing new code in the active editor.
mainAgent: true
subagent: false
model: inherit
tools: []
skills: []
plugins: []
mcpServers: []
commandExecutionPolicy: "off"
---
`

type acpPeer struct {
	cmd      *exec.Cmd
	cancel   context.CancelFunc
	dir      string
	stdin    io.WriteCloser
	lines    *bufio.Scanner
	next     int
	canClose bool
}

func startGemini(parent context.Context) (*acpPeer, error) {
	path, err := exec.LookPath("agy")
	if err != nil {
		return nil, errors.New("Install Google Antigravity CLI, reopen MIRA, and connect with Google.")
	}
	dir, err := os.MkdirTemp("", "mira-gemini-")
	if err != nil {
		return nil, err
	}
	agentDir := filepath.Join(dir, ".agents", "agents")
	if err = os.MkdirAll(agentDir, 0700); err == nil {
		err = os.WriteFile(filepath.Join(agentDir, "mira-proof.md"), []byte(geminiProfile+collaborator+"\n"), 0600)
	}
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	cmd := exec.CommandContext(ctx, path, "acp", "--agent", "mira-proof", "--sandbox")
	cmd.Dir = dir
	// Select the provider's personal-account flow without inheriting API billing settings.
	cmd.Env = slices.DeleteFunc(leanEnvironment(), func(entry string) bool {
		key, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(key) {
		case "GOOGLE_APPLICATION_CREDENTIALS", "GOOGLE_GENAI_USE_VERTEXAI", "GOOGLE_GENAI_USE_GCA", "GOOGLE_CLOUD_PROJECT", "GOOGLE_CLOUD_LOCATION":
			return true
		}
		return false
	})
	cmd.WaitDelay = 2 * time.Second
	quietChild(cmd)
	configureBuildCancel(cmd)
	in, err := cmd.StdinPipe()
	var out io.ReadCloser
	if err == nil {
		out, err = cmd.StdoutPipe()
	}
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		cancel()
		if in != nil {
			in.Close()
		}
		if out != nil {
			out.Close()
		}
		os.RemoveAll(dir)
		return nil, errors.New("Antigravity CLI could not start. Check its installation in Settings.")
	}
	lines := bufio.NewScanner(out)
	lines.Buffer(make([]byte, 32768), 4<<20)
	return &acpPeer{cmd: cmd, cancel: cancel, dir: dir, stdin: in, lines: lines}, nil
}

func (p *acpPeer) close() {
	p.cancel()
	p.stdin.Close()
	_ = p.cmd.Wait()
	_ = os.RemoveAll(p.dir)
}

type acpPacket struct {
	ID             json.RawMessage
	Method         string
	Params, Result json.RawMessage
	Error          *struct{ Code int }
}

func (p *acpPeer) request(ctx context.Context, method string, params any, out any, update func(json.RawMessage) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, p.cancel)
	defer stop()
	write := json.NewEncoder(p.stdin)
	p.next++
	id := p.next
	if err := write.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return errors.New("The Antigravity CLI connection ended.")
	}
	for p.lines.Scan() {
		var msg acpPacket
		if err := json.Unmarshal(p.lines.Bytes(), &msg); err != nil {
			return errors.New("Antigravity CLI returned an unreadable ACP message.")
		}
		if msg.Method != "" {
			if len(msg.ID) > 0 && string(msg.ID) != "null" {
				response := map[string]any{"jsonrpc": "2.0", "id": msg.ID}
				if msg.Method == "session/request_permission" {
					response["result"] = map[string]any{"outcome": map[string]string{"outcome": "cancelled"}}
				} else {
					response["error"] = map[string]any{"code": -32601, "message": "MIRA does not provide this capability"}
				}
				if err := write.Encode(response); err != nil {
					return err
				}
			} else if msg.Method == "session/update" && update != nil {
				if err := update(msg.Params); err != nil {
					return err
				}
			}
			continue
		}
		if string(msg.ID) != strconv.Itoa(id) {
			continue
		}
		if msg.Error != nil {
			if msg.Error.Code == -32000 {
				return errors.New("Connect with Google in Assistant settings to use Gemini.")
			}
			return fmt.Errorf("Antigravity could not complete %s (ACP %d).", method, msg.Error.Code)
		}
		if out == nil {
			return nil
		}
		if err := json.Unmarshal(msg.Result, out); err != nil {
			return errors.New("Antigravity returned an incomplete ACP response.")
		}
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return errors.New("Antigravity CLI stopped. Reconnect in Assistant settings.")
}

type acpChoice struct {
	Value, Name string
	Options     []acpChoice
}
type acpOption struct {
	ID, Category, Type string
	CurrentValue       json.RawMessage
	Options            []acpChoice
}
type acpSession struct {
	SessionID     string
	ConfigOptions []acpOption
	Models        struct {
		CurrentModelID  string
		AvailableModels []struct{ ModelID, Name string }
	}
}

func (s acpSession) option(category string) *acpOption {
	for i := range s.ConfigOptions {
		o := &s.ConfigOptions[i]
		if o.Type == "select" && (o.Category == category || o.ID == category) {
			return o
		}
	}
	return nil
}
func (o *acpOption) choices() []acpChoice {
	if o == nil {
		return nil
	}
	var all []acpChoice
	for _, c := range o.Options {
		if c.Value != "" {
			all = append(all, c)
		} else {
			all = append(all, c.Options...)
		}
	}
	return all
}
func (o *acpOption) current() string {
	var value string
	if o != nil {
		_ = json.Unmarshal(o.CurrentValue, &value)
	}
	return value
}
func (s acpSession) models() []planModel {
	options := s.option("model")
	choices := options.choices()
	current := options.current()
	if len(choices) == 0 && len(s.Models.AvailableModels) > 0 {
		for _, m := range s.Models.AvailableModels {
			choices = append(choices, acpChoice{Value: m.ModelID, Name: m.Name})
		}
		current = s.Models.CurrentModelID
	}
	if len(choices) == 0 {
		choices = []acpChoice{{Value: "agent-default", Name: "Antigravity default"}}
	}
	effort := s.option("thought_level")
	var levels []string
	for _, v := range effort.choices() {
		levels = append(levels, v.Value)
	}
	var models []planModel
	for _, v := range choices {
		if v.Value == "" {
			continue
		}
		name := v.Name
		if name == "" {
			name = v.Value
		}
		m := planModel{ID: v.Value, Name: name, Efforts: levels, Default: effort.current()}
		if m.ID == current {
			models = append([]planModel{m}, models...)
		} else {
			models = append(models, m)
		}
	}
	return models
}

func (p *acpPeer) newSession(ctx context.Context) (acpSession, error) {
	var s acpSession
	err := p.request(ctx, "session/new", map[string]any{"cwd": p.dir, "mcpServers": []any{}}, &s, nil)
	if err == nil && s.SessionID == "" {
		err = errors.New("Antigravity did not open a session.")
	}
	return s, err
}
func (p *acpPeer) signIn(ctx context.Context) (acpSession, error) {
	var init struct {
		ProtocolVersion   int
		AuthMethods       []struct{ ID string }
		AgentCapabilities struct {
			SessionCapabilities struct{ Close json.RawMessage }
		}
	}
	err := p.request(ctx, "initialize", map[string]any{"protocolVersion": 1, "clientInfo": map[string]string{"name": "MIRA", "version": "0.19.0"}, "clientCapabilities": map[string]any{"fs": map[string]bool{"readTextFile": false, "writeTextFile": false}, "terminal": false}}, &init, nil)
	if err != nil {
		return acpSession{}, err
	}
	if init.ProtocolVersion != 1 || !slices.ContainsFunc(init.AuthMethods, func(m struct{ ID string }) bool { return m.ID == "oauth-personal" }) {
		return acpSession{}, errors.New("This Antigravity CLI does not offer personal Google sign-in over ACP. Update the CLI and reconnect.")
	}
	p.canClose = len(init.AgentCapabilities.SessionCapabilities.Close) > 0 && string(init.AgentCapabilities.SessionCapabilities.Close) != "null"
	err = p.request(ctx, "authenticate", map[string]string{"methodId": "oauth-personal"}, nil, nil)
	if err != nil {
		return acpSession{}, err
	}
	return p.newSession(ctx)
}

func (p *acpPeer) setOption(ctx context.Context, s *acpSession, opt *acpOption, value string) error {
	if opt == nil || !slices.ContainsFunc(opt.choices(), func(c acpChoice) bool { return c.Value == value }) {
		return errors.New("Choose an option supported by this Gemini model.")
	}
	if opt.current() == value {
		return nil
	}
	var reply struct{ ConfigOptions []acpOption }
	if err := p.request(ctx, "session/set_config_option", map[string]string{"sessionId": s.SessionID, "configId": opt.ID, "value": value}, &reply, nil); err != nil {
		return err
	}
	if reply.ConfigOptions != nil {
		s.ConfigOptions = reply.ConfigOptions
	}
	return nil
}
func (p *acpPeer) configure(ctx context.Context, s *acpSession, model, effort string) error {
	if !slices.ContainsFunc(s.models(), func(m planModel) bool { return m.ID == model }) {
		return errors.New("Refresh the Gemini model list in Settings.")
	}
	if opt := s.option("model"); opt != nil {
		if err := p.setOption(ctx, s, opt, model); err != nil {
			return err
		}
	} else if model != "agent-default" && model != s.Models.CurrentModelID {
		if err := p.request(ctx, "session/set_model", map[string]string{"sessionId": s.SessionID, "modelId": model}, nil, nil); err != nil {
			return err
		}
	}
	if effort != "" {
		return p.setOption(ctx, s, s.option("thought_level"), effort)
	}
	return nil
}

type geminiClient struct {
	mu      sync.Mutex
	life    context.Context
	peer    *acpPeer
	first   *acpSession
	catalog []planModel
	meters  usage
}

func (g *geminiClient) disconnect() {
	if g.peer != nil {
		g.peer.close()
	}
	g.peer = nil
	g.first = nil
	g.catalog = nil
	g.meters = usage{}
}
func (g *geminiClient) close() { g.mu.Lock(); defer g.mu.Unlock(); g.disconnect() }
func (g *geminiClient) status() connection {
	c := connection{Signed: g.peer != nil, Sharing: g.peer != nil, Models: g.catalog, Usage: g.meters}
	if !c.Signed {
		if _, err := exec.LookPath("agy"); err != nil {
			c.NeedsCLI = true
			c.Detail = "Install Google Antigravity CLI, then reopen MIRA."
		} else {
			c.Detail = "Connect with your personal Google account through Antigravity."
		}
	}
	return c
}
func (a *app) geminiRequest(r *http.Request) (any, error) {
	g := &a.gemini
	if !g.mu.TryLock() {
		return nil, errors.New("A Gemini request is already in progress.")
	}
	defer g.mu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Minute)
	defer cancel()
	switch r.URL.Path {
	case "/api/gemini/status":
		return g.status(), nil
	case "/api/gemini/disconnect":
		g.disconnect()
		return g.status(), nil
	case "/api/gemini/connect":
		g.disconnect()
		life := g.life
		if life == nil {
			life = context.Background()
		}
		p, err := startGemini(life)
		if err != nil {
			return nil, err
		}
		s, err := p.signIn(ctx)
		if err != nil {
			p.close()
			return nil, err
		}
		g.peer, g.first, g.catalog = p, &s, s.models()
		return g.status(), nil
	}
	var q askRequest
	if err := decode(r, &q); err != nil {
		return nil, err
	}
	if _, err := a.document(q.Doc); err != nil {
		return nil, err
	}
	input, err := assistantInput(q)
	if err != nil {
		return nil, err
	}
	if g.peer == nil {
		return nil, errors.New("Connect with Google in Assistant settings to use Gemini.")
	}
	if !a.askMu.TryLock() {
		return nil, errors.New("Another reply is in progress.")
	}
	defer a.askMu.Unlock()
	// Each turn gets its own session so changing files never carries provider-side context.
	s := g.first
	g.first = nil
	if s == nil {
		session, e := g.peer.newSession(ctx)
		if e != nil {
			g.disconnect()
			return nil, e
		}
		s = &session
	}
	if err = g.peer.configure(ctx, s, q.Model, q.Effort); err != nil {
		g.disconnect()
		return nil, err
	}
	var answer strings.Builder
	var result struct {
		StopReason string
		Usage      struct{ InputTokens, OutputTokens int }
	}
	var used, size int
	onUpdate := func(raw json.RawMessage) error {
		var event struct {
			SessionID string
			Update    struct {
				SessionUpdate string
				Content       struct{ Type, Text string }
				Used, Size    int
			}
		}
		if err := json.Unmarshal(raw, &event); err != nil {
			return err
		}
		if event.SessionID != s.SessionID {
			return nil
		}
		u := event.Update
		switch u.SessionUpdate {
		case "agent_message_chunk":
			if u.Content.Type == "text" {
				if answer.Len()+len(u.Content.Text) > 2<<20 {
					return errors.New("The Gemini reply exceeded the display limit.")
				}
				answer.WriteString(u.Content.Text)
			}
		case "usage_update":
			if u.Size > 0 && u.Used >= 0 {
				used, size = u.Used, u.Size
			}
		case "tool_call":
			return errors.New("The Gemini agent requested a tool outside this proof discussion.")
		}
		return nil
	}
	err = g.peer.request(ctx, "session/prompt", map[string]any{"sessionId": s.SessionID, "prompt": []map[string]string{{"type": "text", "text": instructions(q) + "\n\n" + input}}}, &result, onUpdate)
	if err != nil {
		g.disconnect()
		return nil, err
	}
	if g.peer.canClose {
		if err = g.peer.request(ctx, "session/close", map[string]string{"sessionId": s.SessionID}, nil, nil); err != nil {
			g.disconnect()
		}
	}
	if result.StopReason != "end_turn" || strings.TrimSpace(answer.String()) == "" {
		return nil, errors.New("Gemini did not finish its answer.")
	}
	g.meters.Replies++
	g.meters.LastWindow = size
	g.meters.LastInput = used
	g.meters.LastModel = q.Model
	g.meters.Input += max(0, result.Usage.InputTokens)
	g.meters.Output += max(0, result.Usage.OutputTokens)
	return replyEnvelope(q, strings.TrimSpace(answer.String()), q.Model, g.meters)
}
