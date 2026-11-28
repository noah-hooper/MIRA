package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

type position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}
type span struct {
	Start position `json:"start"`
	End   position `json:"end"`
}
type diagnostic struct {
	Range    span   `json:"range"`
	Severity int    `json:"severity"`
	Message  string `json:"message"`
}
type goal struct {
	Kind    string   `json:"kind"`
	Text    string   `json:"text,omitempty"`
	Targets []string `json:"targets,omitempty"`
}

// The prefix starts a new line after any local hypotheses in Lean's pretty printer.
func goalTarget(state string) string {
	for _, prefix := range []string{"⊢ ", "∣ "} {
		if strings.HasPrefix(state, prefix) {
			return state[len(prefix):]
		}
		if i := strings.LastIndex(state, "\n"+prefix); i >= 0 {
			return state[i+1+len(prefix):]
		}
	}
	return ""
}

type processingSpan struct {
	Range span `json:"range"`
	Kind  int  `json:"kind"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return e.Message }

type rpcMessage struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

type leanServer struct {
	widgetInit, widgetProgress, widgetDiagnostics json.RawMessage
	widgetRevision                                int
	cachedImportsOnly                             bool
	cmd                                           *exec.Cmd
	input                                         io.WriteCloser
	cancel                                        context.CancelFunc
	uri, root                                     string
	mu                                            sync.Mutex
	writeMu                                       sync.Mutex
	version                                       int
	next                                          int
	pending                                       map[int]chan rpcMessage
	diagnostics                                   []diagnostic
	processing                                    []processingSpan
	progressSeen                                  bool
	diagnosticRevision                            int
	declarations                                  map[span]bool
	ready, done                                   chan struct{}
	initErr, lastErr                              error
	stderr                                        tailBuffer
}

type tailBuffer struct {
	mu   sync.Mutex
	text string
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.text += string(p)
	if len(b.text) > 2000 {
		b.text = b.text[len(b.text)-2000:]
	}
	return len(p), nil
}
func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(b.text)
}

func fileURI(path string) string {
	p := filepath.ToSlash(path)
	if strings.HasPrefix(p, "//") {
		server, rest, _ := strings.Cut(p[2:], "/")
		return (&url.URL{Scheme: "file", Host: server, Path: "/" + rest}).String()
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}
func projectDir(path string) (string, bool) {
	dir := filepath.Dir(path)
	for p := dir; ; p = filepath.Dir(p) {
		for _, name := range []string{"lakefile.toml", "lakefile.lean"} {
			if st, err := os.Stat(filepath.Join(p, name)); err == nil && !st.IsDir() {
				return p, true
			}
		}
		if st, err := os.Stat(filepath.Join(p, "lean-toolchain")); err == nil && !st.IsDir() {
			return p, false
		}
		if filepath.Dir(p) == p {
			break
		}
	}
	return dir, false
}
func leanTool(name string) (string, error) {
	if p, e := exec.LookPath(name); e == nil {
		return p, nil
	}
	home, _ := os.UserHomeDir()
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	p := filepath.Join(home, ".elan", "bin", name)
	if st, e := os.Stat(p); e == nil && !st.IsDir() {
		return p, nil
	}
	return "", fmt.Errorf("%s is unavailable. Install Lean 4 with Elan on this computer to check proofs and see live goals.", strings.TrimSuffix(name, ".exe"))
}
func startLean(d *document) (*leanServer, error) {
	path := d.path
	root, usesLake := projectDir(path)
	name := "lean"
	args := []string{"--server"}
	if usesLake && !d.previewStockConfig {
		name = "lake"
		args = []string{"serve", "--"}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cmd, err := toolCommand(ctx, root, name, args...)
	if err != nil {
		cancel()
		return nil, err
	}
	if d.previewStockConfig {
		manifest := readDependencyManifest(filepath.Join(root, "lake-manifest.json"))
		paths := []string{filepath.Join(root, ".lake", "build", "lib", "lean")}
		bins := []string{}
		for _, p := range manifest.Packages {
			dir := filepath.Join(packagesDirectory(root, manifest), p.Name, p.SubDir)
			if p.Type == "path" {
				dir = rooted(root, p.Dir)
			}
			paths = append(paths, filepath.Join(dir, ".lake", "build", "lib", "lean"))
			binDir := filepath.Join(dir, ".lake", "build", "lib")
			bins = append(bins, binDir, filepath.Join(dir, ".lake", "build", "bin"))
		}
		lake, err := leanTool("lake")
		if err != nil {
			cancel()
			return nil, err
		}
		cmd.Env = append(cmd.Environ(), "LAKE="+lake, "LEAN_PATH="+strings.Join(paths, string(os.PathListSeparator)))
		if runtime.GOOS == "windows" {
			cmd.Env = append(cmd.Env, "PATH="+strings.Join(bins, string(os.PathListSeparator))+";"+os.Getenv("PATH"))
		}
	}
	configureBuildCancel(cmd)
	cmd.WaitDelay = 3 * time.Second
	s := &leanServer{cachedImportsOnly: d.cachedImportsOnly, cmd: cmd, version: 1, cancel: cancel, uri: fileURI(path), root: fileURI(root), pending: map[int]chan rpcMessage{}, ready: make(chan struct{}), done: make(chan struct{})}

	input, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	s.input = input
	output, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		input.Close()
		return nil, err
	}
	cmd.Stderr = &s.stderr
	go func() {
		if err := cmd.Start(); err != nil {
			s.mu.Lock()
			s.initErr, s.lastErr = err, err
			s.mu.Unlock()
			cancel()
			input.Close()
			output.Close()
			close(s.ready)
			close(s.done)
			return
		}
		go func() {
			err := s.initialize(ctx, d.text)
			s.mu.Lock()
			s.initErr = err
			s.mu.Unlock()
			close(s.ready)
		}()
		readErr := s.readLoop(bufio.NewReader(output))
		cancel()
		exitErr := cmd.Wait()
		if exitErr != nil {
			readErr = exitErr
		}
		s.mu.Lock()
		s.lastErr = fmt.Errorf("Lean stopped (%v). %s", readErr, s.stderr.String())
		s.mu.Unlock()
		close(s.done)
	}()
	return s, nil
}
func (s *leanServer) close() { s.cancel(); s.input.Close() }
func (s *leanServer) write(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err = fmt.Fprintf(s.input, "Content-Length: %d\r\n\r\n", len(b))
	if err == nil {
		_, err = s.input.Write(b)
	}
	return err
}
func (s *leanServer) notify(method string, params any) error {
	return s.write(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}
func (s *leanServer) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.next++
	id := s.next
	ch := make(chan rpcMessage, 1)
	s.pending[id] = ch
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.pending, id); s.mu.Unlock() }()
	if err := s.write(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	select {
	case m := <-ch:
		if m.Error != nil {
			return nil, m.Error
		}
		return m.Result, nil
	case <-ctx.Done():
		_ = s.notify("$/cancelRequest", map[string]int{"id": id})
		return nil, ctx.Err()
	case <-s.done:
		s.mu.Lock()
		defer s.mu.Unlock()
		return nil, s.lastErr
	}
}
func (s *leanServer) readLoop(r *bufio.Reader) error {
	for {
		size := -1
		for {
			line, e := r.ReadString('\n')
			if e != nil {
				return e
			}
			line = strings.TrimSpace(line)
			if line == "" {
				break
			}
			k, v, ok := strings.Cut(line, ":")
			if ok && strings.EqualFold(k, "Content-Length") {
				size, _ = strconv.Atoi(strings.TrimSpace(v))
			}
		}
		if size < 0 || size > 64<<20 {
			return errors.New("invalid message size")
		}
		body := make([]byte, size)
		if _, err := io.ReadFull(r, body); err != nil {
			return err
		}
		var m rpcMessage
		if err := json.Unmarshal(body, &m); err != nil {
			return err
		}
		if m.Method == "" {
			var id int
			if json.Unmarshal(m.ID, &id) == nil {
				s.mu.Lock()
				ch := s.pending[id]
				s.mu.Unlock()
				if ch != nil {
					select {
					case ch <- m:
					default:
					}
				}
			}
			continue
		}
		if len(m.ID) > 0 {
			var result any
			switch m.Method {
			case "workspace/configuration":
				var p struct {
					Items []json.RawMessage `json:"items"`
				}
				_ = json.Unmarshal(m.Params, &p)
				result = make([]any, len(p.Items))
			case "workspace/workspaceFolders":
				result = []map[string]string{{"uri": s.root, "name": "Lean project"}}
			}
			_ = s.write(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": result})
			continue
		}
		if m.Method == "$/lean/fileProgress" {
			var p struct {
				TextDocument struct {
					URI     string
					Version *int
				}
				Processing []processingSpan
			}
			if json.Unmarshal(m.Params, &p) == nil && sameFileURI(p.TextDocument.URI, s.uri) {
				s.mu.Lock()
				if p.TextDocument.Version == nil || *p.TextDocument.Version == s.version {
					s.widgetProgress = m.Params
					s.widgetRevision++
					s.processing = p.Processing
					s.progressSeen = true
				}
				s.mu.Unlock()
			}
		}
		if m.Method == "textDocument/publishDiagnostics" {
			var p struct {
				URI         string       `json:"uri"`
				Version     *int         `json:"version"`
				Diagnostics []diagnostic `json:"diagnostics"`
			}
			if json.Unmarshal(m.Params, &p) == nil && sameFileURI(p.URI, s.uri) {
				s.mu.Lock()
				if p.Version == nil || *p.Version == s.version {
					s.widgetDiagnostics = m.Params
					s.widgetRevision++
					s.diagnostics = p.Diagnostics
					s.diagnosticRevision++
				}
				s.mu.Unlock()
			}
		}
	}
}
func (s *leanServer) initialize(parent context.Context, source string) error {
	ctx, cancel := context.WithTimeout(parent, 15*time.Minute)
	defer cancel()
	initResult, err := s.request(ctx, "initialize", map[string]any{"processId": os.Getpid(), "rootUri": s.root, "clientInfo": map[string]string{"name": "MIRA", "version": "0.19.0"}, "capabilities": map[string]any{"general": map[string]any{"positionEncodings": []string{"utf-16"}}, "workspace": map[string]any{"workspaceEdit": map[string]bool{"documentChanges": true}}, "textDocument": map[string]any{"codeAction": map[string]any{"dataSupport": true, "resolveSupport": map[string]any{"properties": []string{"edit"}}, "codeActionLiteralSupport": map[string]any{"codeActionKind": map[string]any{"valueSet": []string{"quickfix", "refactor", "source"}}}}, "definition": map[string]bool{"linkSupport": true}, "publishDiagnostics": map[string]bool{"relatedInformation": true}}}, "workspaceFolders": []map[string]string{{"uri": s.root, "name": "Lean project"}}, "initializationOptions": map[string]bool{"hasWidgets": true}})
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.widgetInit = initResult
	s.mu.Unlock()
	if err = s.notify("initialized", map[string]any{}); err != nil {
		return err
	}
	params := map[string]any{"textDocument": map[string]any{"uri": s.uri, "languageId": "lean4", "version": 1, "text": source}}
	if s.cachedImportsOnly {
		params["dependencyBuildMode"] = "never"
	}
	return s.notify("textDocument/didOpen", params)
}
func (s *leanServer) wait(ctx context.Context) error {
	select {
	case <-s.ready:
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.initErr
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (s *leanServer) goalAt(ctx context.Context, p position) (goal, error) {
	params := map[string]any{"textDocument": map[string]string{"uri": s.uri}, "position": p}
	raw, err := s.request(ctx, "$/lean/plainGoal", params)
	if err != nil {
		return goal{}, err
	}
	var g *struct {
		Goals []string `json:"goals"`
	}
	if err = json.Unmarshal(raw, &g); err != nil {
		return goal{}, err
	}
	if g != nil {
		if len(g.Goals) == 0 {
			return goal{Kind: "closed", Text: "No open goals at this position."}, nil
		}
		targets := make([]string, len(g.Goals))
		for i, state := range g.Goals {
			targets[i] = goalTarget(state)
		}
		return goal{Kind: "tactic", Text: strings.Join(g.Goals, "\n\n"), Targets: targets}, nil
	}
	raw, err = s.request(ctx, "$/lean/plainTermGoal", params)
	if err != nil {
		return goal{Kind: "none", Text: "No tactic state reported at this position."}, nil
	}
	var t *struct {
		Goal string `json:"goal"`
	}
	if json.Unmarshal(raw, &t) == nil && t != nil && t.Goal != "" {
		g := goal{Kind: "term", Text: t.Goal}
		if target := goalTarget(t.Goal); target != "" {
			g.Targets = []string{target}
		}
		return g, nil
	}
	return goal{Kind: "none", Text: "No goal reported at this position."}, nil
}
