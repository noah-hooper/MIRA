package main

import (
	"context"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"

	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/ncruces/zenity"
)

//go:embed web examples
var assets embed.FS
var exitSignal = make(chan os.Signal, 1)

func waitForExit() { <-exitSignal }

type app struct {
	mathlibDocs     mathlibPreview
	readerMu        sync.Mutex
	reader          *projectReader
	mapSlot         chan struct{}
	mapOnce         sync.Once
	contentsMu      sync.Mutex
	useDoc          string
	useHits         map[string]useHit
	contentsRoot    string
	contentsCache   map[string]fileContents
	sourceLinks     map[string]sourceLink
	sourcePlaces    map[string]sourcePlace
	terminal        *terminalSession
	imports         *projectBuild
	verso           *projectBuild
	versoPage       *projectBuild
	manual          *manualSession
	manualUse       *projectBuild
	manualIdle      *time.Timer
	papers          paperDirectory
	repoIndex       repoLibrary
	stoppedThrough  int64
	mathlibBuild    *projectBuild
	mathlibBuildDoc string
	appearanceMu    sync.Mutex
	mu              sync.RWMutex
	doc             *document
	preview         *document
	warm            []warmFile
	editMu          sync.Mutex
	syncedRevision  int64
	projectRoot     string
	trustedRoot     string
	builds          map[string]*projectBuild
	tabs            map[string]openedSource
	samplePath      string
	starterPath     string

	draftDir, mathlib string
	plan              *planClient
	gemini            geminiClient
	local             *localModels
	trustedID         string
	saveMu            sync.Mutex
	savedSequences    map[string]int64
	askMu             sync.Mutex

	browserMode bool
	exitTimer   *time.Timer
	pageEpoch   uint64
	loginMu     sync.Mutex
}

func (a *app) open(path string, sample bool) (any, error) {
	d, err := loadDocument(path, sample)
	if err != nil {
		return nil, err
	}
	return a.replaceDocument(nil, d)
}

func (a *app) replaceDocument(expected, next *document) (any, error) {
	a.editMu.Lock()
	defer a.editMu.Unlock()
	return a.replaceDocumentLocked(expected, next)
}
func (a *app) replaceDocumentLocked(expected, next *document) (any, error) {
	a.mu.Lock()
	if expected != nil && a.doc != expected {
		a.mu.Unlock()
		next.close()
		return nil, errors.New("The open file changed. Select the line again.")
	}
	root := next.workspace
	if root == "" && !next.originalSample {
		if p, ok := projectDir(next.path); ok {
			root = p
		}
	}

	// Read-only copies can still be opened with their existing Verso settings.
	_ = a.configureStarterGuide(root)

	next.starter = next.path == a.starterPath && a.starterPath != ""
	a.restoreBaseline(next)
	old, preview := a.doc, a.preview
	if root != "" && root == a.trustedRoot {
		a.clearVersoPages()
	} else {
		a.closeVerso()
	}
	if a.imports != nil && a.imports.running() {
		a.imports.cancel()
	}
	a.stoppedThrough = 0
	a.doc, a.preview = next, nil
	a.syncedRevision = 0
	next.workspace = root
	if ed := a.workEdition(root); ed != nil {
		next.grhEdition = ed.directory
	}
	a.rememberTab(next)
	if root != "" && root == a.projectRoot && root == a.trustedRoot {
		if old != nil && preview != nil && preview.lean != nil && old.path == preview.path && !old.virtual {
			a.parkWarm(old, preview)
			preview = nil
		}
		a.preview = a.takeWarm(next.tabKey, root)
		a.trimWarm()
	} else {
		a.clearWarm()
	}
	if root != a.projectRoot {
		a.terminal.stop()
		a.terminal = nil
		a.trustedRoot = ""
	}
	a.projectRoot = root
	a.trustedID = ""
	a.mu.Unlock()
	a.rememberPackageProject(root)
	old.close()
	preview.close()
	return next.public(), nil
}
func (a *app) document(id string) (*document, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.doc == nil || id != a.doc.id {
		return nil, errors.New("The file changed. Select the passage in the current file.")
	}
	return a.doc, nil
}
func decode(r *http.Request, dst any) error {
	return json.NewDecoder(r.Body).Decode(dst)
}

// A browser tab can close or reload while the local process is running.
// A new page invalidates a pending exit before the grace period ends.
func (a *app) pageLifetime(leaving bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.browserMode {
		return
	}
	a.pageEpoch++
	epoch := a.pageEpoch
	if a.exitTimer != nil {
		a.exitTimer.Stop()
		a.exitTimer = nil
	}
	if leaving {
		a.exitTimer = time.AfterFunc(4*time.Second, func() {
			a.mu.RLock()
			defer a.mu.RUnlock()
			if epoch == a.pageEpoch {
				select {
				case exitSignal <- os.Interrupt:
				default:
				}
			}
		})
	}
}
func (a *app) handle(r *http.Request) (any, error) {
	switch r.URL.Path {
	case "/api/project/terminal":
		return a.terminalRequest(r)
	case "/api/editor/widget":
		return a.widgetRequest(r)
	case "/api/folder/file-tools":
		return a.projectFileAction(r)
	case "/api/reader":
		return a.readerRequest(r)
	case "/api/grh/file", "/api/grh/editor":
		return a.explorerRequest(r)
	case "/api/connections":
		return a.connections(r)
	case "/api/blueprint":
		return a.blueprintRequest(r)
	case "/api/chat/history":
		return a.chatHistory(r)
	case "/api/notebook":
		return a.notebookRequest(r)
	case "/api/catalog/repositories":
		return a.repoAction(r)
	case "/api/library/starter":
		return a.starterLibrary(r)
	case "/api/verso/options":
		return a.previewOptions(r)
	case "/api/verso/published":
		return a.publishedPage(r)
	case "/api/verso/trust", "/api/verso/start", "/api/verso/status", "/api/verso/stop":
		return a.versoRequest(r)
	case "/api/uses/examples", "/api/uses/open", "/api/uses/source", "/api/uses/project":
		return a.usesRequest(r)
	case "/api/folder/contents":
		return a.contentsRequest(r)
	case "/api/variation":
		return a.makeVariation(r)
	case "/api/citation":
		return a.citationRequest(r)
	case "/api/exports/save":
		return saveProofDownload(r)
	case "/api/leaving":
		a.pageLifetime(true)
		return map[string]bool{"ok": true}, nil
	case "/api/document":
		a.pageLifetime(false)
		a.mu.RLock()
		defer a.mu.RUnlock()
		return a.doc.public(), nil
	case "/api/storage/reading":
		return a.readingStorage(r)
	case "/api/bookmarks":
		return a.bookmarksRequest(r)
	case "/api/imports/start", "/api/imports/progress":
		return a.fileSetup(r)
	case "/api/editor/stop":
		return a.stopCheck(r)
	case "/api/editor/idle":
		return a.parkEditor(r)
	case "/api/tabs/open":
		return a.reopenTab(r)
	case "/api/tabs/closed":
		var q struct{ Key string }
		if err := decode(r, &q); err != nil {
			return nil, err
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		if t := a.terminal; t != nil && t.ownerKey == q.Key {
			a.terminal = nil
			t.stop()
		}
		a.takeWarm(q.Key, a.projectRoot).close()
		return true, nil
	case "/api/settings", "/api/settings/save":
		return a.appearance(r)
	case "/api/reference":
		var q struct{ Theme string }
		if err := decode(r, &q); err != nil {
			return nil, err
		}
		theme := "light"
		if q.Theme == "dark" {
			theme = "dark"
		}
		return launchReference("http://" + r.Host + "/reference.html?theme=" + theme)
	case "/api/mathlib/enable":
		return a.enableProjectMathlib(r)
	case "/api/mathlib/info":
		return map[string]any{"version": workedProof.Version, "path": a.libraryRoot()}, nil
	case "/api/storage/locations", "/api/storage/open":
		return a.storageRequest(r)
	case "/api/mathlib/progress", "/api/mathlib/cancel", "/api/mathlib/build":
		return a.mathlibRequest(r)
	case "/api/catalog/link":
		return openCatalogLink(r)
	case "/api/catalog/preview-source", "/api/catalog/code-links", "/api/catalog/download-source", "/api/catalog/open-source", "/api/catalog/read-source":
		return a.directoryRequest(r)
	case "/api/catalog/repo-proof", "/api/catalog/papers-refresh", "/api/catalog/search", "/api/catalog/read", "/api/catalog/source", "/api/catalog/complete", "/api/catalog/project", "/api/catalog/online", "/api/catalog/evidence":
		return a.catalogRequest(r)
	case "/api/chat/file":
		return a.chatFile(r)
	case "/api/chat/context":
		return a.chatContext(r)
	case "/api/example/prepare":
		return a.prepareWorked(r)
	case "/api/example":
		return a.open(a.samplePath, true)
	case "/api/variation/save", "/api/new/file", "/api/new/project":
		return a.createRequest(r)
	case "/api/open":
		p, err := zenity.SelectFile(zenity.Title("Open a Lean proof"), zenity.FileFilters{{Name: "Lean source", Patterns: []string{"*.lean"}}})
		if errors.Is(err, zenity.ErrCanceled) {
			return map[string]bool{"cancelled": true}, nil
		}
		if err != nil {
			return nil, fmt.Errorf("File picker could not open (%v). You can also launch MIRA with the .lean file as its argument", err)
		}
		return a.open(p, false)
	case "/api/check", "/api/read", "/api/symbol", "/api/project", "/api/draft/load", "/api/draft/save":
		return a.workspaceRequest(r)
	case "/api/editor/actions", "/api/editor/progress", "/api/editor/suggest", "/api/editor/sync", "/api/editor/statements", "/api/editor/diagnostics", "/api/editor/hover", "/api/editor/complete", "/api/editor/signature", "/api/editor/resolve", "/api/editor/dependencies", "/api/editor/goal", "/api/editor/definition", "/api/editor/save":
		return a.editorRequest(r)
	case "/api/folder/choose", "/api/folder/info", "/api/folder/list", "/api/folder/import", "/api/folder/open", "/api/folder/prepare", "/api/folder/build", "/api/folder/cancel", "/api/folder/add":
		return a.folderRequest(r)
	case "/api/preference":
		return a.saveChoice(r)
	case "/api/gemini/status", "/api/gemini/connect", "/api/gemini/disconnect", "/api/gemini/ask":
		out, err := a.geminiRequest(r)
		return a.withChoice("gemini", out, err)
	case "/api/local/models", "/api/local/ask":
		out, err := a.localRequest(r)
		return a.withChoice("local", out, err)
	case "/api/connection", "/api/login", "/api/logout", "/api/ask":
		out, err := a.assistantRequest(r)
		return a.withChoice("plan", out, err)
	case "/api/help":
		var p struct{ Topic string }
		if err := decode(r, &p); err != nil {
			return nil, err
		}
		links := map[string]string{"gemini": "https://antigravity.google/docs/install?tab=cli", "lean": "https://lean-lang.org/install/manual/", "addition": "https://github.com/leanprover/lean4/blob/v" + workedProof.Version + "/src/Init/Data/Nat/Basic.lean#L131-L133", "usage": "https://chatgpt.com/settings/usage", "source": "https://github.com/leanprover-community/mathlib4/blob/" + workedProof.Commit + "/" + workedProof.Path + fmt.Sprintf("#L%d", workedProof.FirstLine)}
		u, ok := links[p.Topic]
		if !ok {
			return nil, errors.New("Unknown help topic.")
		}
		if err := openBrowser(u); err != nil {
			return nil, err
		}
		return map[string]bool{"opened": true}, nil
	}
	return nil, errors.New("Unknown action.")
}
func openBrowser(u string) error {
	var c *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		c = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", u)
	case "darwin":
		c = exec.Command("open", u)
	default:
		c = exec.Command("xdg-open", u)
	}
	quietChild(c)
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}
func (a *app) handler(host, token string) http.Handler {
	dir, _ := fs.Sub(assets, "web")
	files := http.FileServer(http.FS(dir))
	mux := http.NewServeMux()
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		if r.Method != "POST" || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-MIRA-Session")), []byte(token)) != 1 {
			http.Error(w, "Access denied", http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 24<<20)
		v, e := a.handle(r)
		if e != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": e.Error()})
			return
		}
		_ = json.NewEncoder(w).Encode(v)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		files.ServeHTTP(w, r)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		widgetAsset := strings.HasPrefix(r.URL.Path, "/vendor/lean-infoview/") && (r.Method == "GET" || r.Method == "HEAD") && !strings.Contains(r.URL.Path, "..")
		origin := r.Header.Get("Origin")
		widgetOrigin := widgetAsset && origin == "null"
		if r.Host != host || (origin != "" && origin != "http://"+host && !widgetOrigin) {
			http.Error(w, "Local application only", http.StatusForbidden)
			return
		}
		if widgetAsset {
			w.Header().Add("Vary", "Origin")
			if widgetOrigin {
				w.Header().Set("Access-Control-Allow-Origin", "null")
			}
		}
		ancestors := "'none'"
		if r.URL.Path == "/reference.html" {
			ancestors = "'self'" // The read-only manual also opens inside the editor when a window is unavailable.
		}
		frameSources := "'self' http://127.0.0.1:*"
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			frameSources += " blob: " + publishedFrameSources
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; connect-src 'self'; frame-src "+frameSources+"; img-src 'self' data:; object-src 'none'; frame-ancestors "+ancestors+"; base-uri 'none'; form-action 'none'")
		if widgetAsset {
			origin := "http://" + host
			w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src "+origin+" blob: 'unsafe-inline' 'wasm-unsafe-eval'; connect-src "+origin+" blob:; style-src "+origin+" 'unsafe-inline'; font-src "+origin+" data:; img-src "+origin+" data: blob:; frame-src http://localhost:* http://127.0.0.1:*; frame-ancestors "+origin+"; base-uri 'none'; form-action 'none'")
		}
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		mux.ServeHTTP(w, r)
	})
}
func run() error {
	publish := flag.String("publish-index", "", "Directory for a shared static theorem index")
	source := flag.String("index-source", "", "Import a prepared checkout for offline publishing")
	repo := flag.String("index-repo", "", "Canonical source repository URL")
	rev := flag.String("index-revision", "", "Commit of the prepared checkout")
	reference := flag.String("reference", "", "Open the local Lean reference window")
	headless := flag.Bool("headless", false, "Print local session address and run without opening a window")
	project := flag.String("mathlib", "", "Trusted local Lake project containing mathlib for the worked proof")
	args := os.Args[1:]
	if runtime.GOOS == "darwin" && len(args) > 0 && strings.HasPrefix(args[0], "-psn_") {
		args = args[1:]
	}
	if err := flag.CommandLine.Parse(args); err != nil {
		return err
	}
	if *publish != "" {
		catalogHTTP.Transport = publisherTransport{token: os.Getenv("GITHUB_TOKEN")}
		return publishCatalog(context.Background(), *publish, *source, *repo, *rev, flag.Args())
	}
	if *reference != "" {
		if !referenceAddress(*reference) {
			return errors.New("Invalid local reference address.")
		}
		if err := showWindow(*reference); err != nil {
			// Closing stdout signals the parent to display its built-in reader.
			fmt.Fprintln(os.Stderr, err)
		}
		return nil
	}
	dir, err := os.MkdirTemp("", "mira-example-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "Defs.lean")
	if err = os.WriteFile(path, []byte(workedProof.Source), 0600); err != nil {
		return err
	}
	config, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	private := miraProfile(config)
	_, scratchErr := os.Stat(filepath.Join(private, "Scratch", "Untitled.lean"))
	fresh := errors.Is(scratchErr, os.ErrNotExist)
	profile, drafts := filepath.Join(private, "chatgpt"), filepath.Join(private, "drafts")
	for _, sub := range []string{private, profile, drafts} {
		if err = os.MkdirAll(sub, 0700); err != nil {
			return err
		}
	}
	plan := newPlanClient(profile)
	defer plan.close()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	a := &app{samplePath: path, draftDir: drafts, plan: plan, local: newLocalModels(), browserMode: runtime.GOOS != "windows" && !*headless}
	defer a.mathlibDocs.close()
	if regularDirectory(a.repoDir()) {
		go func() { _, _ = a.readingCache().usage(ctx, false) }()
	}
	a.gemini.life = ctx
	defer func() { stop(); a.gemini.close() }()
	if *project != "" {
		a.mathlib, err = validatedProject(*project)
		if err != nil {
			return err
		}
	}
	a.starterPath = filepath.Join(private, "examples", "Adding zero", "Addition.lean")
	scratch := filepath.Join(private, "Scratch")
	if err = os.MkdirAll(scratch, 0700); err != nil {
		return err
	}
	path = filepath.Join(scratch, "Untitled.lean")
	if err = createMissing(path, ""); err != nil {
		return err
	}
	sample := flag.NArg() == 0 && *project != ""
	if sample {
		path = a.samplePath
	}
	if fresh && flag.NArg() == 0 && !sample {
		root, err := a.ensureStarterLibrary()
		if err != nil {
			return err
		}
		path = filepath.Join(root, "LibraryImports.lean")
	}
	if flag.NArg() > 0 {
		path = flag.Arg(0)
	}
	if st, e := os.Stat(path); e == nil && st.IsDir() {
		_, err = a.openFolder(path, nil)
	} else {
		_, err = a.open(path, sample)
	}
	if err != nil {
		return err
	}
	defer a.shutdownLean()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	host := ln.Addr().String()
	token := randomID()
	address := "http://" + host + "/#" + token
	srv := &http.Server{Handler: a.handler(host, token), ReadHeaderTimeout: 6 * time.Second, MaxHeaderBytes: 32768, BaseContext: func(net.Listener) context.Context { return ctx }}
	go srv.Serve(ln)
	defer srv.Close()
	signal.Notify(exitSignal, os.Interrupt)
	defer signal.Stop(exitSignal)
	if *headless {
		fmt.Println(address)
		waitForExit()
		return nil
	}
	windowAddress := address
	if runtime.GOOS == "windows" {
		windowAddress = "http://" + host + "/?desktop=1#" + token
	}
	if err = showWindow(windowAddress); err != nil {
		a.mu.Lock()
		a.browserMode = true
		a.mu.Unlock()
		if e := openBrowser(address); e != nil {
			return err
		}
		waitForExit()
	}
	return nil
}

// Let command cancellation reach the operating system before the desktop process exits.
func (a *app) shutdownLean() {
	a.mu.Lock()
	a.clearWarm()
	a.closeVerso()
	d, p := a.doc, a.preview
	terminal := a.terminal
	a.terminal = nil
	jobs := []*projectBuild{a.imports, a.mathlibBuild, a.verso}
	for _, b := range a.builds {
		jobs = append(jobs, b)
	}
	a.mu.Unlock()
	terminal.stop()
	if terminal != nil {
		select {
		case <-terminal.finished:
		case <-time.After(2 * time.Second):
		}
	}
	for _, b := range jobs {
		if b != nil && b.cancel != nil {
			b.cancel()
		}
	}
	d.close()
	p.close()
	deadline := time.NewTimer(4 * time.Second)
	defer deadline.Stop()
	for _, doc := range []*document{d, p} {
		if doc != nil && doc.lean != nil {
			select {
			case <-doc.lean.done:
			case <-deadline.C:
				return
			}
		}
	}
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		active := false
		for _, b := range jobs {
			if b.running() {
				active = true
				break
			}
		}
		if !active {
			return
		}
		select {
		case <-tick.C:
		case <-deadline.C:
			return
		}
	}
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		if runtime.GOOS == "windows" && (flag.Lookup("publish-index") == nil || flag.Lookup("publish-index").Value.String() == "") {
			_ = zenity.Error(err.Error(), zenity.Title("MIЯA"))
		}
		os.Exit(1)
	}
}
