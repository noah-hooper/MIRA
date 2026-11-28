package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	pty "github.com/aymanbagabas/go-pty"
)

const terminalHistory = 1 << 20

type terminalSession struct {
	id, root, shell     string
	ownerKey, ownerName string
	tty                 pty.Pty
	cmd                 *pty.Cmd
	closeTTY            sync.Once
	stopOnce            sync.Once
	mu                  sync.Mutex
	data                []byte
	base                int64
	ended               bool
	changed             chan struct{}
	finished            chan struct{}
}

func terminalEnv(root string) []string {
	cmd, err := toolCommand(context.Background(), root, "lake")
	if err != nil {
		return leanEnvironment()
	}
	env := cmd.Env
	if len(cmd.Args) > 3 && cmd.Args[1] == "run" {
		return append(env, "MIRA_TERMINAL_ELAN="+cmd.Path, "MIRA_TERMINAL_PIN="+cmd.Args[3])
	}
	for i, v := range env {
		key, value, ok := strings.Cut(v, "=")
		if ok && strings.EqualFold(key, "PATH") {
			env[i] = key + "=" + filepath.Dir(cmd.Path) + string(filepath.ListSeparator) + value
			break
		}
	}
	return env
}

func startTerminal(root string, cols, rows int) (*terminalSession, error) {
	shell, args := terminalShell()
	path, err := exec.LookPath(shell)
	if err != nil {
		return nil, err
	}
	tty, err := pty.New()
	if err != nil {
		return nil, fmt.Errorf("Could not open a terminal: %w", err)
	}
	if err = tty.Resize(cols, rows); err != nil {
		tty.Close()
		return nil, err
	}
	cmd := tty.Command(path, args...)
	cmd.Dir = root
	cmd.Env = terminalEnv(root)
	if runtime.GOOS != "windows" {
		cmd.Env = append(cmd.Env, "TERM=xterm-256color")
	}
	if err = cmd.Start(); err != nil {
		tty.Close()
		return nil, err
	}
	t := &terminalSession{id: randomID(), root: root, shell: filepath.Base(shell), tty: tty, cmd: cmd, changed: make(chan struct{}), finished: make(chan struct{})}
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		buf := make([]byte, 16384)
		for {
			n, e := tty.Read(buf)
			if n > 0 {
				t.append(buf[:n])
			}
			if e != nil {
				return
			}
		}
	}()
	go func() {
		cmd.Wait()
		t.closeTTY.Do(func() { tty.Close() })
		<-readDone
		t.mu.Lock()
		t.ended = true
		t.signal()
		t.mu.Unlock()
		close(t.finished)
	}()
	return t, nil
}

func (t *terminalSession) signal() { close(t.changed); t.changed = make(chan struct{}) }
func (t *terminalSession) append(b []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.data = append(t.data, b...)
	if len(t.data) > terminalHistory {
		trim := len(t.data) - terminalHistory
		t.data = t.data[trim:]
		t.base += int64(trim)
	}
	t.signal()
}
func (t *terminalSession) stop() {
	if t == nil {
		return
	}
	t.stopOnce.Do(func() { t.cmd.Process.Kill(); go t.closeTTY.Do(func() { t.tty.Close() }) })
}

func (t *terminalSession) read(ctx context.Context, offset int64) (any, error) {
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()
	for {
		t.mu.Lock()
		end := t.base + int64(len(t.data))
		lost := offset < t.base || offset > end
		if lost {
			offset = t.base
		}
		if offset < end || t.ended {
			through := min(end, offset+64*1024)
			data := append([]byte{}, t.data[offset-t.base:through-t.base]...)
			result := map[string]any{"data": data, "offset": through, "reset": lost, "ended": t.ended && through == end}
			t.mu.Unlock()
			return result, nil
		}
		changed := t.changed
		t.mu.Unlock()
		select {
		case <-changed:
		case <-timeout.C:
			return map[string]any{"offset": offset}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (a *app) terminalRequest(r *http.Request) (any, error) {
	var p struct {
		Doc, Action, ID, Input string
		Offset                 int64
		Cols, Rows             int
	}
	if e := decode(r, &p); e != nil {
		return nil, e
	}
	a.mu.Lock()
	root := a.projectRoot
	t := a.terminal
	if p.Action == "open" || p.Action == "inspect" {
		defer a.mu.Unlock()
		if a.doc == nil || p.Doc != a.doc.id {
			return nil, errors.New("The current file changed.")
		}
		if p.Action == "open" && t == nil {
			if root == "" {
				return nil, errors.New("Open a local project to start a terminal.")
			}
			var err error
			t, err = startTerminal(root, max(2, min(p.Cols, 500)), max(2, min(p.Rows, 200)))
			if err != nil {
				return nil, err
			}
			t.ownerKey, t.ownerName = a.doc.tabKey, a.doc.name
			a.terminal = t
		}
		if t == nil {
			return nil, nil
		}
		return map[string]string{"id": t.id, "shell": t.shell, "project": filepath.Base(t.root), "file": t.ownerName}, nil
	}
	if t == nil || t.id != p.ID {
		a.mu.Unlock()
		return nil, errors.New("This terminal session has closed.")
	}
	if p.Action == "end" {
		a.terminal = nil
	}
	a.mu.Unlock()
	switch p.Action {
	case "output":
		return t.read(r.Context(), p.Offset)
	case "input":
		if len(p.Input) > 64*1024 {
			return nil, errors.New("Terminal input is too large.")
		}
		_, err := t.tty.Write([]byte(p.Input))
		return nil, err
	case "resize":
		return nil, t.tty.Resize(max(2, min(p.Cols, 500)), max(2, min(p.Rows, 200)))
	case "end":
		t.stop()
		return nil, nil
	}
	return nil, errors.New("Unknown terminal action.")
}
