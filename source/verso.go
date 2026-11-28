package main

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

var manualHeading = regexp.MustCompile(`(?m)^\s*#doc\s*\(\s*(?:Verso\.Genre\.)?Manual\s*\)`)

func (a *app) versoRequest(r *http.Request) (any, error) {
	var q struct{ Doc, Source, Job string }
	if err := decode(r, &q); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	d := a.doc
	if d == nil || d.id != q.Doc {
		return nil, errors.New("The open file changed.")
	}
	if r.URL.Path == "/api/verso/trust" {
		root := d.workspace
		ready := root != "" && root == a.projectRoot && configFile(root) != "" && !d.originalSample && d.variation == nil && len(q.Source) <= 4<<20 && manualHeading.MatchString(q.Source)
		if ready {
			plan := inspectImports(root, q.Source, false)
			ready = plan != nil && plan.notice().Status == "" && !a.imports.running() && !a.builds[root].running()
		}
		if ready {
			a.trustedRoot = root
			a.trustedID = d.id
		}
		return map[string]bool{"ready": ready}, nil
	}
	if r.URL.Path != "/api/verso/start" {
		if a.verso == nil || a.verso.token != q.Job || a.verso.owner != q.Doc {
			return nil, errors.New("This preview has closed.")
		}
		if r.URL.Path == "/api/verso/stop" && a.verso.running() {
			a.verso.cancel()
		}
		return a.verso.status(), nil
	}
	root := d.workspace
	if root == "" || configFile(root) == "" || len(q.Source) > 4<<20 {
		return nil, errors.New("Open a saved Lean module in a Lake project to preview it.")
	}
	if a.trustedID != d.id && a.trustedRoot != root {
		return nil, errors.New("Choose Check in Lean and trust this project before rendering with Verso.")
	}
	if a.imports.running() || a.builds[root].running() {
		return nil, errors.New("Wait for project setup to finish before rendering.")
	}
	body := readSmall(d.path, 4<<20)
	manual := manualHeading.MatchString(q.Source)
	draft := body == nil || strings.TrimPrefix(strings.ReplaceAll(string(body), "\r\n", "\n"), "\uFEFF") != q.Source

	rel, err := filepath.Rel(root, d.path)
	if err != nil || !filepath.IsLocal(rel) || filepath.Ext(rel) != ".lean" {
		return nil, errors.New("Choose a Lean module in this project.")
	}
	module := strings.ReplaceAll(strings.TrimSuffix(filepath.ToSlash(rel), ".lean"), "/", ".")
	if !manual && !plainModule.MatchString(module) {
		return nil, errors.New("The file path must correspond to a Lean module name.")
	}
	if a.verso != nil {
		a.verso.mu.Lock()
		complete := a.verso.success
		a.verso.mu.Unlock()
		if complete {
			if a.versoPage != nil {
				a.versoPage.cancel()
			}
			a.versoPage = a.verso
		} else {
			a.verso.cancel()
		}
	}
	if manual && a.manual == nil {
		a.manual = newManualSession(root)
	}
	session := a.manual
	ctx, cancel := context.WithCancel(context.Background())
	b := &projectBuild{root: root, file: d.path, owner: q.Doc, token: randomID(), phase: "Opening Verso preview", cancel: cancel}
	a.verso = b
	if manual {
		a.manualUse = b
		if a.manualIdle != nil {
			a.manualIdle.Stop()
		}
	}
	go func() {
		if manual {
			defer a.releaseIdleManual(b, session)
		}
		address, err := renderVerso(ctx, b, module, q.Source, manual, draft, session)
		b.mu.Lock()
		defer b.mu.Unlock()
		b.done = true
		if err != nil {
			b.phase = "Verso preview needs attention"
			b.log += "\n" + err.Error()
			cancel()
			return
		}
		b.phase, b.outcome, b.success = "Preview ready", address, true
		if b.builtPage {
			b.phase = "Built page"
		}
	}()
	return b.status(), nil
}

func renderVerso(ctx context.Context, b *projectBuild, module, source string, manual, draft bool, session *manualSession) (string, error) {
	if !manual && !draft {
		if site, page := builtVersoPage(b.root, b.file, module); site != nil {
			b.mu.Lock()
			b.builtPage = true
			b.mu.Unlock()
			return serveVersoRoot(ctx, site, page, "")
		}
	}
	temp, err := os.MkdirTemp("", "mira-verso-")
	if err != nil {
		return "", err
	}
	output := filepath.Join(temp, "html")
	pages := []string{strings.ReplaceAll(module, ".", "/") + "/index.html", module + ".html", "index.html"}
	if manual {
		if session == nil {
			err = renderManual(ctx, b, source, temp, output)
		} else {
			err = session.render(ctx, source, output)
			if errors.Is(err, errPreviewServer) && ctx.Err() == nil {
				err = renderManual(ctx, b, source, temp, output)
			}
		}
		output = filepath.Join(output, "html-single")
		pages = []string{"index.html"}
	} else {
		err = renderLiterateDraft(ctx, b, module, source, temp, output)
	}
	if err == nil {
		var address string
		address, err = serveVerso(ctx, temp, output, pages)
		if err == nil {
			return address, nil
		}
	}
	_ = os.RemoveAll(temp)
	return "", err
}

func renderManual(ctx context.Context, b *projectBuild, source, temp, output string) error {
	name := "MiraDocument" + b.token
	document := filepath.Join(temp, name+".lean")
	driver := filepath.Join(temp, "MiraRender.lean")
	if err := os.WriteFile(document, []byte(source), 0600); err != nil {
		return err
	}
	main := "import VersoManual\nimport " + name + "\nopen Verso.Genre.Manual\ndef main := manualMain (%doc " + name + ") (config := {features := {.KaTeX}})\n"
	if err := os.WriteFile(driver, []byte(main), 0600); err != nil {
		return err
	}
	if err := b.run(ctx, "Preparing Verso Manual", "build", "+VersoManual:olean"); err != nil {
		return err
	}
	b.leanPath = temp
	if err := b.run(ctx, "Evaluating the current document", "env", "lean", "--root="+temp, "-o", filepath.Join(temp, name+".olean"), document); err != nil {
		return err
	}
	args := []string{"env", "lean"}
	// The interpreter needs the native MarkDown parser on Windows. Lake's
	// executable linker and the interpreter load foreign functions differently.
	if runtime.GOOS == "windows" {
		lock := readDependencyManifest(filepath.Join(b.root, "lake-manifest.json"))
		for _, dep := range lock.Packages {
			if dep.Name != "MD4Lean" {
				continue
			}
			pkg := filepath.Join(packagesDirectory(b.root, lock), dep.Name, dep.SubDir)
			if dep.Type == "path" {
				pkg = rooted(b.root, dep.Dir)
			}
			for _, name := range []string{"MD4Lean_MD4Lean.dll", "MD4Lean_MD4Lean_Basic.dll", "MD4Lean_MD4Lean_FFI.dll"} {
				lib := filepath.Join(pkg, ".lake", "build", "lib", name)
				if info, e := os.Stat(lib); e == nil && info.Mode().IsRegular() {
					args = append(args, "--load-dynlib="+lib)
				}
			}
		}
	}
	args = append(args, "--run", driver, "--output", output, "--with-html-single", "--without-html-multi", "--without-tex")
	return b.run(ctx, "Rendering formulas, examples and diagrams", args...)
}

func serveVerso(ctx context.Context, temp, dir string, pages []string) (string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	page := ""
	for _, p := range pages {
		if info, err := fs.Stat(root.FS(), p); err == nil && info.Mode().IsRegular() {
			page = p
			break
		}
	}
	if page == "" {
		root.Close()
		return "", errors.New("Verso produced no start page for this module.")
	}
	// Keep the web edition’s navigation out of the editor pane. The document
	// and its interactive math, evaluated examples and diagrams are Verso's HTML.
	if raw, e := root.ReadFile(filepath.FromSlash(page)); e == nil {
		decorated := bytes.Replace(raw, []byte("</head>"), append([]byte(readerHead), []byte("</head>")...), 1)
		if e := root.WriteFile(filepath.FromSlash(page), decorated, 0600); e != nil {
			root.Close()
			return "", e
		}
	}
	return serveVersoRoot(ctx, root, page, temp)
}

func serveVersoRoot(ctx context.Context, root *os.Root, page, temp string) (string, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		root.Close()
		return "", err
	}
	host := listener.Addr().String()
	prefix := "/" + randomID() + "/"
	files := http.StripPrefix(prefix, http.FileServerFS(root.FS()))
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host || !strings.HasPrefix(r.URL.Path, prefix) || (r.Method != "GET" && r.Method != "HEAD") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; object-src 'none'; form-action 'none'")
		files.ServeHTTP(w, r)
	})}
	go func() {
		_ = server.Serve(listener)
	}()
	go func() {
		<-ctx.Done()
		_ = server.Close()
		_ = root.Close()
		if temp != "" {
			_ = os.RemoveAll(temp)
		}
	}()
	return (&url.URL{Scheme: "http", Host: host, Path: prefix + page}).String(), nil
}

//go:embed semantic/verso-reader.html
var readerHead string

// Called with app.mu held.
func (a *app) clearVersoPages() {
	if a.verso != nil {
		a.verso.cancel()
		a.verso = nil
	}
	if a.versoPage != nil {
		a.versoPage.cancel()
		a.versoPage = nil
	}
}

// A completed preview has its own HTML server. It can remain on screen
// after the idle Lean worker has been released.
func (a *app) releaseIdleManual(b *projectBuild, session *manualSession) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.manual != session || a.manualUse != b {
		return
	}
	a.manualIdle = time.AfterFunc(2*time.Minute, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.manual == session && a.manualUse == b {
			session.cancel()
			a.manual, a.manualUse, a.manualIdle = nil, nil, nil
		}
	})
}

func (a *app) closeVerso() {
	if a.manualIdle != nil {
		a.manualIdle.Stop()
		a.manualIdle = nil
	}
	a.manualUse = nil
	a.clearVersoPages()
	if a.manual != nil {
		a.manual.cancel()
		a.manual = nil
	}
}

// Give Verso the actual module name and the current draft as its first source
// root. Imported modules, options and binaries come from the trusted Lake project.
func renderLiterateDraft(ctx context.Context, b *projectBuild, module, source, temp, output string) error {
	src := filepath.Join(temp, "src")
	lit := filepath.Join(temp, "literate")
	input := modulePath(src, module, ".lean")
	target := modulePath(lit, module, ".json")
	for _, dir := range []string{filepath.Dir(input), filepath.Dir(target)} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}
	if err := os.WriteFile(input, []byte(source), 0600); err != nil {
		return err
	}
	if modernVerso(b.root) {
		return renderModernModule(ctx, b, module, src, target, temp, output)
	}
	setup, err := toolCommand(ctx, b.root, "lake", "env")
	if err != nil {
		return err
	}
	raw, err := setup.Output()
	if err != nil {
		return err
	}
	env := setup.Environ()
	var binPath, srcPath string
	for _, line := range strings.Split(string(raw), "\n") {
		name, value, ok := strings.Cut(strings.TrimSuffix(line, "\r"), "=")
		if !ok {
			continue
		}
		switch strings.ToUpper(name) {
		case "PATH":
			binPath = value
		case "LEAN_SRC_PATH":
			srcPath = value
			continue
		case "LEAN_PATH", "LEAN_SYSROOT", "ELAN_TOOLCHAIN", "LD_LIBRARY_PATH", "DYLD_LIBRARY_PATH":
		default:
			continue
		}
		env = append(env, name+"="+value)
	}
	exe := "verso-literate"
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	locate := func() string {
		for _, dir := range filepath.SplitList(binPath) {
			f := filepath.Join(rooted(b.root, dir), exe)
			if fileExists(f) {
				return f
			}
		}
		return ""
	}
	bin := locate()
	if bin == "" {
		if err := b.run(ctx, "Preparing Verso's source renderer", "build", "verso-literate"); err != nil {
			return err
		}
		bin = locate()
		if bin == "" {
			return errors.New("Lake could not locate the verso-literate executable.")
		}
	}
	cmd := exec.CommandContext(ctx, bin, module, target)
	cmd.Dir = b.root
	cmd.Env = append(env, "LEAN_SRC_PATH="+strings.TrimRight(src+string(os.PathListSeparator)+srcPath, string(os.PathListSeparator)))
	cmd.Stdout, cmd.Stderr = b, b
	configureBuildCancel(cmd)
	cmd.WaitDelay = 3 * time.Second
	if err := cmd.Run(); err != nil {
		return err
	}
	return b.run(ctx, "Rendering Lean source", "exe", "verso-html", lit, output)
}
