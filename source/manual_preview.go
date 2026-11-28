package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

var errPreviewServer = errors.New("live Verso server unavailable")
var errStockPreview = errors.New("retry through Lake")

// A virtual Lean file keeps the project's imported environment and the compiler's
// incremental snapshots alive. Only the private HTML destination changes.
type manualSession struct {
	mu          sync.Mutex
	life        context.Context
	cancel      context.CancelFunc
	path        string
	doc         *document
	configID    string
	regularOnly bool
	stopClose   func() bool
}

func newManualSession(root string) *manualSession {
	ctx, cancel := context.WithCancel(context.Background())
	return &manualSession{path: filepath.Join(root, "MiraLive"+randomID()+".lean"), life: ctx, cancel: cancel}
}

func (m *manualSession) render(parent context.Context, source, output string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	err := m.renderPass(parent, source, output)
	if errors.Is(err, errStockPreview) && parent.Err() == nil {
		m.regularOnly = true
		return m.renderPass(parent, source, output)
	}
	return err
}
func (m *manualSession) renderPass(parent context.Context, source, output string) error {
	ctx, cancel := context.WithTimeout(parent, 4*time.Minute)
	stop := context.AfterFunc(m.life, cancel)
	defer func() { stop(); cancel() }()
	if m.life.Err() != nil {
		return m.life.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	pos := manualHeading.FindStringIndex(source)
	if pos == nil {
		return errors.New("Missing Verso manual declaration.")
	}
	start := pos[0] + strings.Index(source[pos[0]:pos[1]], "#doc")
	driver := "#eval (fun (d : Verso.Doc.VersoDoc Verso.Genre.Manual) => Verso.Genre.Manual.manualMain d.toPart (config := {features := {.KaTeX}}) (options := [\"--output\", " + strconv.Quote(filepath.ToSlash(output)) + ", \"--with-html-single\", \"--without-html-multi\", \"--without-tex\"])) <| "
	text := source[:start] + driver + source[start:]
	next := newDocument(m.path, text, "", false)
	root := filepath.Dir(m.path)
	baseConfig := starterConfig + mathlibRequirement + starterPackages + starterGuideTarget
	config := strings.ReplaceAll(string(readSmall(configFile(root), 65536)), "\r\n", "\n")
	pin := toolchainFor(root)
	key := digestSource(config, pin, string(readSmall(filepath.Join(root, "lake-manifest.json"), 2<<20)))
	imports := importNames(source)
	_, lakeErr := leanTool("lake")
	// Lean's worker obtains its module setup, native plugins and build options
	// from the project's Lake executable. Skip the duplicate Lake launcher
	// only for the known, single-import Windows starter document.
	next.previewStockConfig = runtime.GOOS == "windows" && lakeErr == nil && !m.regularOnly && (config == baseConfig || config == baseConfig+guideRenderOptions) && pin == "leanprover/lean4:v"+workedProof.Version && len(imports) == 1 && imports[0] == "VersoManual"
	if m.doc != nil && (m.configID != key || next.previewStockConfig != m.doc.previewStockConfig) {
		m.stopClose()
		m.doc.close()
		m.doc = nil
	}
	m.configID = key
	fail := func(err error) error {
		if m.doc != nil {
			m.stopClose()
			m.doc.close()
			m.doc = nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if next.previewStockConfig {
			return fmt.Errorf("%w: %v", errStockPreview, err)
		}
		return fmt.Errorf("%w: %v", errPreviewServer, err)
	}
	if m.doc == nil {
		next.cachedImportsOnly = true

		next.start()
		if next.lean == nil {
			return fail(errors.New(next.problem))
		}
		m.stopClose = context.AfterFunc(m.life, next.close)
		m.doc = next
	} else {
		prev := m.doc
		next.lean = prev.lean
		next.version = prev.version + 1
		if err := next.lean.wait(ctx); err != nil {
			return fail(err)
		}
		next.lean.mu.Lock()
		next.lean.version = next.version
		next.lean.diagnostics = nil
		next.lean.mu.Unlock()
		if err := next.lean.notify("textDocument/didChange", map[string]any{
			"textDocument":   map[string]any{"uri": next.lean.uri, "version": next.version},
			"contentChanges": []map[string]any{incrementalChange(prev, text)},
		}); err != nil {
			return fail(err)
		}
		m.doc = next
	}
	s := next.lean
	if err := s.wait(ctx); err != nil {
		return fail(err)
	}
	// A demand near EOF forces elaboration of the entire #doc. Lean may answer
	// waitForDiagnostics earlier if only the import/header snapshot is ready.
	last := strings.Count(strings.TrimRight(text, "\r\n"), "\n")
	if _, err := s.request(ctx, "textDocument/hover", map[string]any{"textDocument": map[string]string{"uri": s.uri}, "position": position{last, 0}}); err != nil {
		return fail(err)
	}
	report, err := next.checkFile(ctx)
	if err != nil {
		return fail(err)
	}
	for _, d := range report.Diagnostics {
		if d.Severity == 1 {
			return fmt.Errorf("Line %d: %s", d.Range.Start.Line+1, d.Message)
		}
	}
	if _, err = os.Stat(filepath.Join(output, "html-single", "index.html")); err != nil {
		return fmt.Errorf("%w: no completed HTML page", errPreviewServer)
	}
	return nil
}
