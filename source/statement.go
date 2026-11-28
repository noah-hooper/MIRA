package main

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

//go:embed semantic/Statement.lean
var statementReader []byte

type clauseExpr struct {
	Exact    string `json:"exact"`
	Kind     string `json:"kind,omitempty"`
	Left     string `json:"lhs,omitempty"`
	Right    string `json:"rhs,omitempty"`
	Variable string `json:"var,omitempty"`
	Domain   string `json:"domain,omitempty"`
}
type statementPart struct {
	Role     string     `json:"role"`
	Name     string     `json:"name,omitempty"`
	Implicit bool       `json:"implicit,omitempty"`
	Expr     clauseExpr `json:"expr"`
	Span     *span      `json:"span,omitempty"`
}
type checkedStatement struct {
	Name        string          `json:"name"`
	ProofState  string          `json:"proofState"`
	ProofOrigin string          `json:"proofOrigin,omitempty"`
	Full        string          `json:"full"`
	Span        span            `json:"span"`
	NameSpan    span            `json:"nameSpan"`
	Rows        []statementPart `json:"rows"`
	Application []statementPart `json:"application"`
}

func (a *app) statements(ctx context.Context, d *document) ([]checkedStatement, error) {
	d.statementMu.Lock()
	defer d.statementMu.Unlock()
	if d.statements != nil {
		return d.statements, nil
	}
	if _, e := a.checked(d.id); e != nil {
		return nil, e
	}
	rows, err := readStatements(ctx, d)
	if err != nil {
		return nil, err
	}
	if _, err = a.checked(d.id); err != nil {
		return nil, err
	}
	d.statements = rows
	return rows, nil
}

func readStatements(ctx context.Context, d *document) ([]checkedStatement, error) {
	dir, e := os.MkdirTemp("", "mira-statement-")
	if e != nil {
		return nil, e
	}
	defer os.RemoveAll(dir)
	helper := filepath.Join(dir, "Statement.lean")
	if e = os.WriteFile(helper, statementReader, 0600); e != nil {
		return nil, e
	}
	// Use the editor request's deadline. Importing a large project on a cold
	// cache can take as long here as it does in the language server.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	root, lake := projectDir(d.path)
	rel, e := filepath.Rel(root, d.path)
	if e != nil {
		return nil, e
	}
	mod := strings.ReplaceAll(strings.TrimSuffix(filepath.ToSlash(rel), ".lean"), "/", ".")
	marker := "MIRA_" + randomID()
	name := "lean"
	// This worker runs alongside the live editor's Lean server.
	args := []string{"-j2", "--run", helper, d.path, mod, marker}
	if lake {
		name = "lake"
		args = append([]string{"env", "lean"}, args...)
	}
	cmd, e := toolCommand(ctx, root, name, args...)
	if e != nil {
		return nil, e
	}
	configureBuildCancel(cmd)
	cmd.WaitDelay = 2 * time.Second
	cmd.Stdin = strings.NewReader(d.text)
	out, e := cmd.StdoutPipe()
	if e != nil {
		return nil, e
	}
	if e = cmd.Start(); e != nil {
		return nil, e
	}
	scan := bufio.NewScanner(out)
	scan.Buffer(make([]byte, 32768), 40<<20)
	var rows []checkedStatement
	for scan.Scan() {
		line := scan.Text()
		if payload, yes := strings.CutPrefix(line, marker); yes {
			var response []checkedStatement
			if json.Unmarshal([]byte(payload), &response) == nil {
				rows = response
			}
		}
	}
	if scan.Err() != nil {
		cancel()
	}
	wait := cmd.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if e = scan.Err(); e != nil {
		return nil, e
	}
	if wait != nil || rows == nil {
		return nil, errors.New("The statement reader could not obtain a checked type from this project toolchain. The original Lean source is available.")
	}
	return rows, nil
}
