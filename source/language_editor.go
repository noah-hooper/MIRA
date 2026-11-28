package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Prefer a user's local tools. A packaged Elan can install a project's toolchain
// on demand, using the regular per-user cache without changing PATH or defaults.
func toolCommand(ctx context.Context, root, name string, args ...string) (*exec.Cmd, error) {
	bin, err := leanTool(name)
	if err != nil {
		executable, e := os.Executable()
		if e != nil {
			return nil, err
		}
		sub := "tools/elan"
		if runtime.GOOS == "windows" {
			sub = "tools/elan.exe"
		}
		if runtime.GOOS == "darwin" {
			bundle := filepath.Join("..", "Resources", runtime.GOARCH, "elan")
			if info, statErr := os.Stat(filepath.Join(filepath.Dir(executable), bundle)); statErr == nil && info.Mode().IsRegular() {
				sub = bundle
			}
		}
		bin = filepath.Join(filepath.Dir(executable), filepath.FromSlash(sub))
		if st, e := os.Stat(bin); e != nil || !st.Mode().IsRegular() {
			return nil, err
		}
		pin := toolchainFor(root)
		if pin == "" {
			pin = "leanprover/lean4:stable"
		}
		if strings.HasPrefix(pin, "-") || strings.ContainsAny(pin, " \r\n\t") {
			return nil, errors.New("Invalid lean-toolchain entry in this project.")
		}
		args = append([]string{"run", "--install", pin, name}, args...)
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = root
	cmd.Env = leanEnvironment()
	if name == "lake" {
		// Lake validates build inputs and restores compatible artifacts to the
		// usual project directories. Older Lake versions ignore these options.
		for _, key := range []string{"LAKE_ARTIFACT_CACHE", "LAKE_RESTORE_ARTIFACTS"} {
			if _, set := os.LookupEnv(key); !set {
				cmd.Env = append(cmd.Env, key+"=true")
			}
		}
		if _, set := os.LookupEnv("LAKE_CACHE_DIR"); !set {
			if config, err := os.UserConfigDir(); err == nil {
				cmd.Env = append(cmd.Env, "LAKE_CACHE_DIR="+sharedBuildDirectory(miraProfile(config), root))
			}
		}
	}
	quietChild(cmd)
	return cmd, nil
}

// Send just the changed range so Lean can reuse elaboration preceding the edit.
func incrementalChange(prev *document, next string) map[string]any {
	old := prev.text
	start := 0
	for start < len(old) && start < len(next) && old[start] == next[start] {
		start++
	}
	for start > 0 && start < len(old) && !utf8.RuneStart(old[start]) {
		start--
	}
	last, end := len(old), len(next)
	for last > start && end > start && old[last-1] == next[end-1] {
		last--
		end--
	}
	for last < len(old) && !utf8.RuneStart(old[last]) {
		last++
		end++
	}
	point := func(at int) position {
		line := sort.Search(len(prev.starts), func(i int) bool { return prev.offsets[prev.starts[i]] > at }) - 1
		return position{line, utf16Length(old[prev.offsets[prev.starts[line]]:at])}
	}
	return map[string]any{"range": span{point(start), point(last)}, "text": next[start:end]}
}

func (a *app) syncDraft(ctx context.Context, id, source string, trust bool, rev int64) (*document, checkResult, error) {
	if len(source) > 4<<20 {
		return nil, checkResult{}, errors.New("The working copy exceeds 4 MiB.")
	}
	a.editMu.Lock()
	defer a.editMu.Unlock()
	a.mu.Lock()
	base := a.doc
	if base == nil || base.id != id || (rev > 0 && (rev < a.syncedRevision || rev <= a.stoppedThrough)) {
		a.mu.Unlock()
		return nil, checkResult{}, errors.New("This draft was superseded.")
	}
	if a.trustedID != id && (a.projectRoot == "" || a.trustedRoot != a.projectRoot) && !trust {
		a.mu.Unlock()
		return nil, checkResult{Status: "trust"}, nil
	}
	contextDoc := base
	if v := base.variation; v != nil {
		contextDoc = &document{id: base.id, path: v.Path, workspace: base.workspace, originalSample: v.Sample}
	}
	path := contextDoc.path
	if contextDoc.originalSample {
		if a.mathlib == "" {
			a.mu.Unlock()
			return nil, checkResult{Status: "project"}, nil
		}
		path = filepath.Join(a.mathlib, "MIRAScratch_"+base.id+".lean")
		source = workedProof.Prefix + source + workedProof.Suffix
	}
	a.trustedID = id
	if trust && a.projectRoot != "" {
		a.trustedRoot = a.projectRoot
	}
	if rev > 0 {
		a.syncedRevision = rev
	}
	var guarded bool
	if !contextDoc.originalSample {
		root, lake := projectDir(contextDoc.path)
		var plan *importPlan
		if lake {
			plan = inspectImports(root, source, false)
		}
		if plan != nil {
			guarded = true
			if res := plan.notice(); res.Status != "" {
				a.mu.Unlock()
				return nil, res, nil
			}
		}
	}
	if !contextDoc.originalSample && !guarded {
		resolved, job, setupErr := a.mathlibFor(contextDoc, source, false)
		if setupErr != nil {
			a.mu.Unlock()
			if errors.Is(setupErr, errUndeclaredMathlib) {
				return nil, checkResult{Status: "addMathlib", Detail: toolchainFor(base.workspace)}, nil
			}
			return nil, checkResult{}, setupErr
		}
		if job != nil {
			a.mu.Unlock()
			return nil, checkResult{Status: "mathlib"}, nil
		}
		path = resolved
	}
	prev := a.preview
	a.mu.Unlock()
	if prev != nil {
		select {
		case <-prev.lean.done:
			prev = nil
		default:
		}
	}
	if prev != nil && (prev.path != path || prev.lean.cachedImportsOnly != guarded) {
		prev.close()
		prev = nil
	}
	if prev != nil && prev.text == source {
		return prev, checkResult{}, nil
	}
	d := newDocument(path, source, base.original, false)
	d.configStamp = projectStamp(base.workspace)
	d.cachedImportsOnly = guarded
	if prev == nil {
		d.start()
		if d.lean == nil {
			return nil, checkResult{Status: "unavailable", Detail: d.problem}, nil
		}
	} else {
		// A first-time toolchain download can take minutes. Let users switch
		// files or supersede this revision while the language server starts.
		a.editMu.Unlock()
		err := prev.lean.wait(ctx)
		a.editMu.Lock()
		a.mu.RLock()
		current := a.doc == base && a.preview == prev && (rev == 0 || (rev >= a.syncedRevision && rev > a.stoppedThrough))
		a.mu.RUnlock()
		if !current {
			return nil, checkResult{}, errors.New("This draft was superseded.")
		}
		if err != nil {
			return nil, checkResult{Status: "unavailable", Detail: err.Error()}, nil
		}
		d.lean = prev.lean
		d.version = prev.version + 1
		d.lean.mu.Lock()
		d.lean.version = d.version
		d.lean.diagnostics = nil
		d.lean.processing = nil
		d.lean.progressSeen = false
		d.lean.mu.Unlock()
		if err := d.lean.notify("textDocument/didChange", map[string]any{"textDocument": map[string]any{"uri": d.lean.uri, "version": d.version}, "contentChanges": []map[string]any{incrementalChange(prev, source)}}); err != nil {
			d.close()
			return nil, checkResult{Status: "unavailable", Detail: err.Error()}, nil
		}
	}
	a.mu.Lock()
	a.preview = d
	a.mu.Unlock()
	return d, checkResult{}, nil
}

func (a *app) diagnostics(ctx context.Context, d *document) (checkResult, error) {
	r, err := d.checkFile(ctx)
	if err != nil {
		if ctx.Err() == nil {
			a.editMu.Lock()
			a.mu.Lock()
			if a.preview == d {
				a.preview = nil
				d.close()
			}
			a.mu.Unlock()
			a.editMu.Unlock()
		}
		return checkResult{Status: "unavailable", Detail: clip(err.Error(), 1000)}, nil
	}
	if _, err = a.checked(d.id); err != nil {
		return checkResult{}, err
	}
	if d.cachedImportsOnly {
		for _, dg := range r.Diagnostics {
			msg := strings.ToLower(dg.Message)
			if strings.Contains(msg, "imports are out of date") || strings.Contains(msg, "must be rebuilt") {
				return checkResult{Status: "imports", Action: "build", Detail: "Lake reports that this file’s imports need rebuilding. A source build can take a long time.", Output: dg.Message}, nil
			}
			if strings.Contains(msg, "setup-file") && (strings.Contains(msg, "failed") || strings.Contains(msg, "could not resolve")) {
				action := ""
				if strings.Contains(msg, "could not resolve") && strings.Contains(msg, "head") {
					action = "repair"
				}
				return checkResult{Status: "imports", Action: action, Detail: "Lake could not configure this project’s dependencies.", Output: dg.Message}, nil
			}
		}
	}
	r.Preview = d.id
	return r, nil
}

func fileFromURI(raw string) string {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "file" {
		return ""
	}
	p := u.Path
	if u.Host != "" && u.Host != "localhost" {
		p = "//" + u.Host + p
	}
	if runtime.GOOS == "windows" && len(p) > 2 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	return filepath.FromSlash(p)
}
func sameFileURI(a, b string) bool {
	if a == b {
		return true
	}
	left, right := fileFromURI(a), fileFromURI(b)
	if left == "" || right == "" {
		return false
	}
	left, right = filepath.Clean(left), filepath.Clean(right)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(left, right)
	}
	return left == right
}
func relativeTo(root, path string) (string, bool) {
	if root == "" || path == "" {
		return "", false
	}
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(root, target)
	if err != nil || !filepath.IsLocal(rel) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

func (a *app) editorRequest(r *http.Request) (any, error) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Minute)
	defer cancel()
	var p struct {
		Doc, Source, Resolve, Prefix string
		End                          int
		Item                         completion
		Offset                       int
		Revision                     int64
		Since                        int
		Trust                        bool
	}
	if err := decode(r, &p); err != nil {
		return nil, err
	}
	switch r.URL.Path {
	case "/api/editor/sync":
		d, res, err := a.syncDraft(ctx, p.Doc, p.Source, p.Trust, p.Revision)
		if err != nil || d == nil {
			return res, err
		}
		return checkResult{Status: "synced", Preview: d.id}, nil
	case "/api/editor/save":
		return a.saveWorkingFile(p.Doc, p.Source)
	}
	d, err := a.checked(p.Doc)
	if err != nil {
		return nil, err
	}
	if r.URL.Path == "/api/editor/progress" {
		d.lean.mu.Lock()
		defer d.lean.mu.Unlock()
		if d.version != d.lean.version {
			return nil, errors.New("The draft changed.")
		}
		select {
		case <-d.lean.ready:
		default:
			return map[string]any{"phase": "Starting Lean", "output": d.lean.stderr.String()}, nil
		}
		out := map[string]any{"phase": "Checking file", "seen": d.lean.progressSeen, "ranges": d.lean.processing, "sequence": d.lean.diagnosticRevision}
		if p.Since != d.lean.diagnosticRevision {
			out["messages"] = summarizeDiagnostics(append([]diagnostic(nil), d.lean.diagnostics...))
		}
		return out, nil
	}
	if r.URL.Path == "/api/editor/diagnostics" {
		return a.diagnostics(ctx, d)
	}
	if p.Offset < 0 || p.Offset >= len(d.offsets) || d.offsets[p.Offset] < 0 {
		return nil, errors.New("Position outside the current file.")
	}
	if err = d.lean.wait(ctx); err != nil {
		return nil, err
	}
	pos := d.pos(p.Offset)
	params := map[string]any{"textDocument": map[string]string{"uri": d.lean.uri}, "position": pos}
	switch r.URL.Path {
	case "/api/editor/actions", "/api/editor/suggest":
		var choices []suggestion
		var e error
		if r.URL.Path == "/api/editor/suggest" {
			choices, e = d.suggestStep(ctx, p.Offset, p.End, p.Prefix)
		} else {
			choices, e = d.codeActions(ctx, pos, p.Resolve)
		}
		if e != nil {
			return nil, e
		}
		if _, e = a.checked(d.id); e != nil {
			return nil, e
		}
		return choices, nil
	case "/api/editor/statements":
		return a.statements(ctx, d)
	case "/api/editor/dependencies":
		return a.proofDependencies(ctx, d)
	case "/api/editor/signature":
		params["context"] = map[string]any{"triggerKind": 1, "isRetrigger": false}
		return d.lean.request(ctx, "textDocument/signatureHelp", params)
	case "/api/editor/resolve":
		if len(p.Item.Data) == 0 || len(p.Item.Data) > 16000 {
			return nil, nil
		}
		var parts []json.RawMessage
		var uri string
		if json.Unmarshal(p.Item.Data, &parts) != nil || len(parts) < 3 || json.Unmarshal(parts[0], &uri) != nil || uri != d.lean.uri {
			return nil, nil
		}
		data, e := d.lean.request(ctx, "completionItem/resolve", p.Item)
		if e != nil {
			return nil, e
		}
		var item struct {
			Detail        string
			Documentation json.RawMessage
		}
		if json.Unmarshal(data, &item) != nil {
			return nil, nil
		}
		var doc struct{ Value string }
		if json.Unmarshal(item.Documentation, &doc) != nil {
			_ = json.Unmarshal(item.Documentation, &doc.Value)
		}
		return map[string]string{"detail": clip(item.Detail, 1500), "documentation": clip(doc.Value, 1800)}, nil
	case "/api/editor/hover":
		data, e := d.lean.request(ctx, "textDocument/hover", params)
		if e != nil {
			return nil, e
		}
		var h struct {
			Contents struct{ Value string }
			Range    *span `json:"range"`
		}
		_ = json.Unmarshal(data, &h)
		sig, docs := hoverParts(h.Contents.Value)
		_, resultType := signatureParts(sig)
		label, _ := wordAt(d.lines[pos.Line], d.offsets[p.Offset]-d.offsets[d.starts[pos.Line]])
		return map[string]any{"label": label, "signature": sig, "documentation": docs, "resultType": resultType, "range": h.Range, "text": clip(h.Contents.Value, 3200)}, nil
	case "/api/editor/complete":
		data, e := d.lean.request(ctx, "textDocument/completion", params)
		if e != nil {
			return nil, e
		}
		line := d.lines[pos.Line]
		byteAt := d.offsets[p.Offset] - d.offsets[d.starts[pos.Line]]
		typed := line[:byteAt]
		if n := strings.LastIndexFunc(typed, func(r rune) bool { return !leanNameRune(r) }); n >= 0 {
			typed = strings.TrimLeftFunc(typed[n:], func(r rune) bool { return !leanNameRune(r) })
		}
		return completionItems(data, typed), nil
	case "/api/editor/goal":
		return d.lean.goalAt(ctx, pos)
	case "/api/editor/definition":
		data, e := d.lean.request(ctx, "textDocument/definition", params)
		if e != nil {
			return nil, e
		}
		loc := definition(data)
		dest := fileFromURI(loc.URI)
		if dest != "" && filepath.Clean(dest) == filepath.Clean(d.path) {
			return map[string]any{"same": true, "pos": loc.Range.Start}, nil
		}
		a.mu.RLock()
		root := a.projectRoot
		a.mu.RUnlock()
		rel, ok := relativeTo(root, dest)
		if !ok {
			return nil, errors.New("This definition is outside the open project. Its signature is available in the inspector.")
		}
		return map[string]any{"path": rel, "pos": loc.Range.Start}, nil
	}
	return nil, errors.New("Unknown editor action.")
}

type completion struct {
	Data             json.RawMessage `json:"data,omitempty"`
	Kind             int             `json:"kind,omitempty"`
	Label            string          `json:"label"`
	Detail           string          `json:"detail,omitempty"`
	InsertText       string          `json:"insertText,omitempty"`
	InsertTextFormat int             `json:"insertTextFormat,omitempty"`
	SortText         string          `json:"sortText,omitempty"`
	FilterText       string          `json:"filterText,omitempty"`
	TextEdit         *struct {
		Range   *span  `json:"range,omitempty"`
		Replace *span  `json:"replace,omitempty"`
		NewText string `json:"newText"`
	} `json:"textEdit,omitempty"`
}

func completionItems(raw json.RawMessage, typed string) []completion {
	var list struct{ Items []completion }
	if json.Unmarshal(raw, &list) != nil {
		_ = json.Unmarshal(raw, &list.Items)
	}
	if typed != "" {
		rank := func(c completion) int {
			name := c.FilterText
			if name == "" {
				name = c.Label
			}
			if name == typed {
				return 0
			}
			if strings.HasPrefix(name, typed) {
				return 1
			}
			return 2
		}
		sort.SliceStable(list.Items, func(i, j int) bool {
			a, b := list.Items[i], list.Items[j]
			ra, rb := rank(a), rank(b)
			if ra != rb {
				return ra < rb
			}
			if a.SortText != b.SortText {
				return a.SortText < b.SortText
			}
			return len(a.Label) < len(b.Label)
		})
	}
	if len(list.Items) > 400 {
		list.Items = list.Items[:400]
	}
	if list.Items == nil {
		return []completion{}
	}
	return list.Items
}

func (a *app) saveWorkingFile(id, source string) (any, error) {
	if len(source) > 4<<20 {
		return nil, errors.New("The working copy exceeds 4 MiB.")
	}
	a.editMu.Lock()
	defer a.editMu.Unlock()
	d, err := a.document(id)
	if err != nil {
		return nil, err
	}
	if d.originalSample || d.virtual {
		return nil, errors.New("Choose a project source file to save.")
	}
	raw, err := os.ReadFile(d.path)
	if err != nil {
		return nil, err
	}
	normalized := strings.TrimPrefix(strings.ReplaceAll(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\r", "\n"), "\uFEFF")
	if normalized != d.diskText {
		return nil, errors.New("The file also changed on disk. Your MIRA draft is preserved. Reopen the file to review the disk version.")
	}
	output := source
	if strings.Contains(string(raw), "\r\n") {
		output = strings.ReplaceAll(output, "\n", "\r\n")
	}
	if strings.HasPrefix(string(raw), "\uFEFF") {
		output = "\uFEFF" + output
	}
	if err := replaceTextFile(d.path, raw, []byte(output)); err != nil {
		return nil, err
	}
	d.diskText = source
	a.mu.Lock()
	a.clearWarm()
	a.mu.Unlock()
	if a.draftDir != "" {
		b, _ := json.Marshal(baselineRecord{Original: d.original, Saved: fmt.Sprintf("%x", sha256.Sum256([]byte(source)))})
		if err := atomicPrivate(a.baselinePath(d), b); err != nil {
			return nil, fmt.Errorf("Saved the file, but could not store its edit baseline: %w", err)
		}
	}
	return map[string]bool{"saved": true}, nil
}
func replaceTextFile(path string, expected, content []byte) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("Choose the original regular file to save.")
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".mira-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err = f.Chmod(info.Mode().Perm()); err == nil {
		_, err = f.Write(content)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	before, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if string(before) != string(expected) {
		return fmt.Errorf("%s changed on disk; reopen it before saving", filepath.Base(path))
	}
	return os.Rename(tmp, path)
}

type baselineRecord struct{ Original, Saved string }

func (a *app) baselinePath(d *document) string {
	return filepath.Join(a.draftDir, fmt.Sprintf("%x-baseline.json", sha256.Sum256([]byte(d.path))))
}
func (a *app) restoreBaseline(d *document) {
	if d.originalSample || d.virtual || a.draftDir == "" {
		return
	}
	var backup baselineRecord
	if json.Unmarshal(readSmall(a.baselinePath(d), 26<<20), &backup) == nil && backup.Saved == fmt.Sprintf("%x", sha256.Sum256([]byte(d.text))) {
		d.original = backup.Original
	}
}
