package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"time"
)

type proofSymbol struct {
	Name                  string
	Kind                  int
	Range, SelectionRange span
	Children              []proofSymbol
}
type proofDependency struct {
	Name   string `json:"name"`
	Line   int    `json:"line"`
	End    int    `json:"end"`
	State  string `json:"state"`
	Origin string `json:"origin,omitempty"`
}

var simpleLeanName = regexp.MustCompile(`^(?:[\pL_][\pL\pM\pN_'!?]*\.)*[\pL_][\pL\pM\pN_'!?]*$`)
var theoremHead = regexp.MustCompile(`\b(theorem|lemma)\s+$`)
var sorryAxiom = regexp.MustCompile(`(?:^|[\[ ,\n])sorryAx(?:[] ,\n]|$)`)

func proofNames(d *document, entries []proofSymbol) []proofDependency {
	found := []proofDependency{}
	var visit func([]proofSymbol, string)
	visit = func(entries []proofSymbol, ns string) {
		for _, e := range entries {
			line := e.SelectionRange.Start.Line
			if line < 0 || line >= len(d.lines) {
				continue
			}
			if e.Kind == 3 {
				scope := ns
				if strings.HasPrefix(strings.TrimSpace(d.lines[line]), "namespace ") && simpleLeanName.MatchString(e.Name) {
					scope += e.Name + "."
				}
				visit(e.Children, scope)
				continue
			}
			at := d.starts[line] + e.SelectionRange.Start.Character
			if at < d.starts[line] || at >= len(d.offsets) || d.offsets[at] < 0 {
				continue
			}
			before := d.text[d.offsets[d.starts[line]]:d.offsets[at]]
			if !theoremHead.MatchString(before) {
				continue
			}
			name := ns + e.Name
			if strings.HasPrefix(e.Name, "_root_.") {
				name = strings.TrimPrefix(e.Name, "_root_.")
			}
			state := "unknown"
			found = append(found, proofDependency{Name: name, Line: line + 1, End: e.Range.End.Line + 1, State: state})
		}
	}
	visit(entries, "")
	return found
}

// Ask the same project toolchain for its kernel axiom report on the checked draft.
// Appended commands live only on stdin. Match their diagnostic positions, never source comments.
func (a *app) proofDependencies(ctx context.Context, d *document) (any, error) {
	data, e := d.lean.request(ctx, "textDocument/documentSymbol", map[string]any{"textDocument": map[string]string{"uri": d.lean.uri}})
	if e != nil {
		return nil, e
	}
	var entries []proofSymbol
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, err
	}
	rows := proofNames(d, entries)
	// Reuse the same elaboration as the statement inspector. The name and source
	// line identify a particular declaration even in the presence of namespaces.
	if len(rows) > 0 {
		if checked, err := a.statements(ctx, d); err == nil {
			byLine := make(map[int]checkedStatement, len(checked))
			for _, s := range checked {
				byLine[s.NameSpan.Start.Line+1] = s
			}
			for i, r := range rows {
				if match, ok := byLine[r.Line]; ok && match.Name == r.Name && (match.ProofState == "checked" || match.ProofState == "unfinished") {
					rows[i].State = match.ProofState
					rows[i].Origin = match.ProofOrigin
				}
			}
		}
	}
	var commands strings.Builder
	lines := map[int]int{}
	line := strings.Count(d.text, "\n") + 2
	for i, row := range rows {
		if row.State != "unknown" || !simpleLeanName.MatchString(row.Name) {
			continue
		}
		lines[line] = i
		commands.WriteString("#print axioms _root_.")
		commands.WriteString(row.Name)
		commands.WriteByte('\n')
		line++
	}
	if len(lines) == 0 {
		return rows, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	root, lake := projectDir(d.path)
	name := "lean"
	args := []string{"--stdin", "--json", d.path}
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
	cmd.Stdin = io.MultiReader(strings.NewReader(d.text), strings.NewReader("\n"), strings.NewReader(commands.String()))
	stdout, e := cmd.StdoutPipe()
	if e != nil {
		return nil, e
	}
	if e = cmd.Start(); e != nil {
		return nil, e
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 16384), 8<<20)
	seen := 0
	for scanner.Scan() {
		var msg struct {
			Severity, Data string
			Pos            struct{ Line int }
		}
		if json.Unmarshal(scanner.Bytes(), &msg) != nil || msg.Severity != "information" {
			continue
		}
		i, ok := lines[msg.Pos.Line]
		if !ok {
			continue
		}
		_, report, has := strings.Cut(msg.Data, "' depends on axioms:")
		if has {
			rows[i].State = "checked"
			if sorryAxiom.MatchString(report) {
				rows[i].State = "unfinished"
			}
			seen++
		} else if strings.HasSuffix(msg.Data, "' does not depend on any axioms") {
			rows[i].State = "checked"
			seen++
		}
	}
	if e = scanner.Err(); e != nil {
		cancel()
	}
	waitErr := cmd.Wait()
	if e != nil {
		return nil, e
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if waitErr != nil && seen == 0 {
		return nil, errors.New("Lean could not inspect the named theorems in this draft.")
	}
	d.lean.mu.Lock()
	sameVersion := d.lean.version == d.version
	d.lean.mu.Unlock()
	if !sameVersion {
		return nil, errors.New("The draft changed.")
	}
	return rows, nil
}
