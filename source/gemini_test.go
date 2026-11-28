package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	if os.Getenv("MIRA_TEST_ACP") == "1" && len(os.Args) > 1 && os.Args[1] == "acp" {
		os.Exit(mockACP())
	}
	os.Exit(m.Run())
}

// The fixture runs as a separate executable so framing, authentication, request
// cancellation, provider selection, and refusal of file and shell access are exercised.
func mockACP() int {
	if strings.Join(os.Args[1:], " ") != "acp --agent mira-proof --sandbox" || os.Getenv("GEMINI_API_KEY") != "" {
		return 10
	}
	agent, err := os.ReadFile(filepath.Join(".agents", "agents", "mira-proof.md"))
	if err != nil || !strings.Contains(string(agent), "tools: []") {
		return 11
	}
	scan := bufio.NewScanner(os.Stdin)
	scan.Buffer(make([]byte, 8192), 2<<20)
	enc := json.NewEncoder(os.Stdout)
	sessions := 0
	loggedIn := false
	model, effort := "gemini-alpha", "low"
	options := func() []map[string]any {
		return []map[string]any{
			{"id": "model_choice", "category": "model", "type": "select", "currentValue": model, "options": []map[string]any{{"group": "personal", "name": "Google", "options": []map[string]string{{"value": "gemini-alpha", "name": "Gemini Alpha"}, {"value": "gemini-beta", "name": "Gemini Beta"}}}}},
			{"id": "thinking", "category": "thought_level", "type": "select", "currentValue": effort, "options": []map[string]string{{"value": "low", "name": "Low"}, {"value": "high", "name": "High"}}},
		}
	}
	for scan.Scan() {
		var msg struct {
			ID     json.RawMessage
			Method string
			Params map[string]json.RawMessage
		}
		if json.Unmarshal(scan.Bytes(), &msg) != nil {
			return 12
		}
		str := func(k string) string { var s string; _ = json.Unmarshal(msg.Params[k], &s); return s }
		var result any = map[string]any{}
		switch msg.Method {
		case "initialize":
			if !strings.Contains(string(msg.Params["clientCapabilities"]), `"writeTextFile":false`) {
				return 13
			}
			result = map[string]any{"protocolVersion": 1, "authMethods": []map[string]string{{"id": "oauth-personal"}}, "agentCapabilities": map[string]any{"sessionCapabilities": map[string]any{"close": map[string]any{}}}}
		case "authenticate":
			if str("methodId") != "oauth-personal" {
				return 14
			}
			loggedIn = true
		case "session/new":
			cwd, _ := os.Getwd()
			if !loggedIn || str("cwd") != cwd || string(msg.Params["mcpServers"]) != "[]" {
				return 15
			}
			sessions++
			model, effort = "gemini-alpha", "low"
			result = map[string]any{"sessionId": fmt.Sprint(sessions), "configOptions": options()}
		case "session/set_config_option":
			switch str("configId") {
			case "model_choice":
				model = str("value")
			case "thinking":
				effort = str("value")
			default:
				return 16
			}
			result = map[string]any{"configOptions": options()}
		case "session/prompt":
			session := str("sessionId")
			var prompt []struct{ Text string }
			if json.Unmarshal(msg.Params["prompt"], &prompt) != nil || len(prompt) != 1 {
				return 17
			}
			text := "A reply from " + model + " at " + effort + " effort."
			if strings.Contains(prompt[0].Text, `"intent":"edit"`) {
				text = `{"kind":"edit","message":"Changed the selected digit.","edits":[{"old":"4","new":"5"}]}`
			}
			for _, request := range []string{"session/request_permission", "fs/read_text_file", "terminal/create"} {
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": "provider-request", "method": request, "params": map[string]string{"sessionId": session}})
				if !scan.Scan() {
					return 18
				}
				required := `"code":-32601`
				if request == "session/request_permission" {
					required = `"outcome":"cancelled"`
				}
				if !strings.Contains(scan.Text(), required) {
					return 19
				}
			}
			event := func(update map[string]any) {
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": session, "update": update}})
			}
			event(map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]string{"type": "text", "text": "hidden trace"}})
			for _, s := range []string{text[:7], text[7:]} {
				event(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": s}})
			}
			event(map[string]any{"sessionUpdate": "usage_update", "used": 128, "size": 2048})
			result = map[string]any{"stopReason": "end_turn", "usage": map[string]int{"inputTokens": 105, "outputTokens": 23}}
		case "session/close":
		default:
			return 20
		}
		if enc.Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result}) != nil {
			return 21
		}
	}
	return 0
}

func TestGeminiACPAccountAndScopedEdits(t *testing.T) {
	file, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	name := "agy"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	bin, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, name), bin, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("MIRA_TEST_ACP", "1")
	t.Setenv("GEMINI_API_KEY", "must-not-reach-agent")
	doc := newDocument(filepath.Join(dir, "test.lean"), "4", "4", false)
	a := &app{doc: doc}
	a.gemini.life = context.Background()
	defer a.gemini.close()
	call := func(method, payload string) any {
		t.Helper()
		r := httptest.NewRequest("POST", "/api/gemini/"+method, strings.NewReader(payload))
		v, e := a.geminiRequest(r)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	if c := call("status", "{}").(connection); c.Signed {
		t.Fatal("unexpected automatic Google sign-in")
	}
	c := call("connect", "{}").(connection)
	if !c.Sharing || len(c.Models) != 2 || len(c.Models[0].Efforts) != 2 {
		t.Fatal(c)
	}
	workspace := a.gemini.peer.dir
	q := askRequest{Question: "Explain this digit", Doc: doc.id, Model: "gemini-beta", Effort: "high", Intent: "ask"}
	b, _ := json.Marshal(q)
	reply := call("ask", string(b)).(map[string]any)
	if reply["answer"] != "A reply from gemini-beta at high effort." || reply["usage"].(usage).LastWindow != 2048 {
		t.Fatal(reply)
	}
	q.Intent, q.Question, q.EditTarget = "edit", "Change 4 to 5", "4"
	b, _ = json.Marshal(q)
	reply = call("ask", string(b)).(map[string]any)
	if len(reply["edits"].([]textEdit)) != 1 || reply["usage"].(usage).Replies != 2 {
		t.Fatal(reply)
	}
	if c := call("disconnect", "{}").(connection); c.Sharing {
		t.Fatal("still connected")
	}
	if _, e := os.Stat(workspace); !os.IsNotExist(e) {
		t.Fatal("temporary workspace remained")
	}
}
