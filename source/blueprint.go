package main

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/gofrs/flock"
)

const blueprintTemplate = "import Verso\nimport VersoManual\nimport VersoBlueprint\n\nopen Verso.Genre Verso.Genre.Manual Informal\n\n#doc (Manual) \"Proof blueprint\" =>\n\n:::theorem \"addition_zero\" (lean := \"Nat.add_zero\")\nAdding zero on the right preserves a natural number.\n:::\n\n:::proof \"addition_zero\"\nThis follows from the defining equation for addition at zero.\n:::\n"

// Existing blueprint projects keep their own imports and Lake pins. A new
// companion has its own known-compatible toolchain and dependency.
func createBlueprint(root string) (string, error) {
	for _, pkg := range projectLibraries(root) {
		if strings.EqualFold(pkg.Name, "VersoBlueprint") {
			return "MiraBlueprint.lean", newSource(filepath.Join(root, "MiraBlueprint.lean"), blueprintTemplate)
		}
	}
	const folder = "MiraBlueprint"
	dest := filepath.Join(root, folder)
	if _, e := os.Lstat(dest); e == nil {
		return "", errors.New("The MiraBlueprint folder already exists. Open its blueprint or choose another project.")
	} else if !errors.Is(e, os.ErrNotExist) {
		return "", e
	}
	stage, e := os.MkdirTemp(root, ".mira-blueprint-")
	if e != nil {
		return "", e
	}
	defer os.RemoveAll(stage)
	config := "import Lake\nopen Lake DSL\n\nrequire VersoBlueprint from git \"https://github.com/leanprover/verso-blueprint\" @ \"v4.35.0\"\n\npackage MiraBlueprint where\n  precompileModules := false\n\nlean_lib MiraBlueprint\n"
	driver := "import VersoManual\nimport VersoBlueprint.PreviewManifest\nimport MiraBlueprint\n\nopen Verso Doc\nopen Verso.Genre Manual\n\ndef main (args : List String) : IO UInt32 :=\n  Informal.PreviewManifest.blueprintMainWithPreviewData (%doc MiraBlueprint) args (extensionImpls := by exact extension_impls%)\n"
	for name, body := range map[string]string{"lean-toolchain": "leanprover/lean4:v4.35.0\n", "lakefile.lean": config, "MiraBlueprint.lean": blueprintTemplate, "MiraBlueprintMain.lean": driver} {
		if e := newSource(filepath.Join(stage, name), body); e != nil {
			return "", e
		}
	}
	if e = publishDirectory(stage, dest); e != nil {
		return "", e
	}
	return folder + "/MiraBlueprint.lean", nil
}

func isBlueprintSource(s string) bool {
	return manualHeading.MatchString(s) && (strings.Contains(s, "VersoBlueprint") || strings.Contains(s, ":::theorem") || strings.Contains(s, ":::definition"))
}

// Scan project-owned sources. In FLT the blueprint is itself a nested Lake project.
func blueprintFiles(ctx context.Context, root string) ([]string, error) {
	files := []string{}
	base, e := os.OpenRoot(root)
	if e != nil {
		return nil, e
	}
	defer base.Close()
	e = fs.WalkDir(base.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != "." && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" || d.Name() == "build" || d.Name() == "_out" || d.Name() == "html" || d.Name() == "dist") {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !strings.HasSuffix(path, ".lean") {
			return nil
		}
		// Document roots and chapter folders cover both conventional starter layouts and FLT.
		if !strings.Contains(strings.ToLower(path), "blueprint") && !strings.Contains(strings.ToLower(path), "/chapters/") && !strings.HasPrefix(strings.ToLower(path), "chapters/") && strings.Contains(path, "/") {
			return nil
		}
		if info, e := d.Info(); e != nil || info.Size() > 2<<20 {
			return nil
		}
		b, e := base.ReadFile(filepath.FromSlash(path))
		if e == nil && isBlueprintSource(string(b)) {
			files = append(files, path)
		}
		return nil
	})
	slices.SortStableFunc(files, func(a, b string) int {
		rank := func(s string) int {
			n := strings.ToLower(filepath.Base(s))
			if n == "blueprint.lean" || n == "mirablueprint.lean" || n == "contents.lean" {
				return 0
			}
			return 1
		}
		return rank(a) - rank(b)
	})
	return files, e
}

func blueprintLakeRoot(root, file string) string {
	for dir := filepath.Dir(file); ; dir = filepath.Dir(dir) {
		if configFile(dir) != "" {
			return dir
		}
		if dir == root || filepath.Dir(dir) == dir {
			return root
		}
	}
}

// The website server is scoped to a conventional build output inside the project.
func builtBlueprint(root string) (*os.Root, string) {
	project, e := os.OpenRoot(root)
	if e != nil {
		return nil, ""
	}
	defer project.Close()
	for _, path := range []string{"blueprint-verso/_out/site/html-multi", "blueprint-verso/_out/html-multi", "_out/site/html-multi", "_out/html-multi", "blueprint/web", "docs/blueprint", "blueprint/html"} {
		dir, e := project.OpenRoot(filepath.FromSlash(path))
		if e != nil {
			continue
		}
		if info, e := dir.Stat("index.html"); e == nil && info.Mode().IsRegular() {
			return dir, path
		}
		dir.Close()
	}
	return nil, ""
}

func (a *app) blueprintRequest(r *http.Request) (any, error) {
	var q struct {
		Doc, Edition, Action, Path, Revision, Source, Name string
		Trust                                              bool
	}
	if e := decode(r, &q); e != nil {
		return nil, e
	}
	d, e := a.document(q.Doc)
	if e != nil {
		return nil, e
	}
	root := d.workspace
	if q.Edition != "" {
		ed := explorerEdition(q.Edition)
		if ed == nil {
			return nil, errors.New("Unknown proof edition.")
		}
		root, e = a.prepareExplorerWork(r.Context(), ed)
		if e != nil {
			return nil, e
		}
	}
	if root == "" {
		return nil, errors.New("Open a project folder to write a blueprint.")
	}
	if q.Action == "list" {
		files, e := blueprintFiles(r.Context(), root)
		if e != nil {
			return nil, e
		}
		site, path := builtBlueprint(root)
		if site != nil {
			site.Close()
		}
		return map[string]any{"files": files, "project": filepath.Base(root), "built": path}, nil
	}
	if q.Action == "site" {
		site, _ := builtBlueprint(root)
		if site == nil {
			return nil, errors.New("No built blueprint website was found.")
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.verso.running() {
			site.Close()
			return nil, errors.New("A preview is building. Wait for it to finish.")
		}
		life, cancel := context.WithCancel(context.Background())
		url, e := serveVersoRoot(life, site, "index.html", "")
		if e != nil {
			cancel()
			return nil, e
		}
		if a.verso != nil {
			a.verso.cancel()
		}
		a.verso = &projectBuild{owner: d.id, token: randomID(), cancel: cancel, done: true, success: true, outcome: url}
		return map[string]string{"url": url}, nil
	}
	if q.Action == "create" {
		q.Path, e = createBlueprint(root)
		if e != nil {
			return nil, e
		}
		q.Action = "read"
	}
	if q.Action == "locate" {
		// Resolve declaration links against project-owned Lean source, including the formalization beside a nested blueprint.
		if q.Name == "" || len(q.Name) > 600 {
			return nil, errors.New("Choose a linked Lean declaration.")
		}
		parts := strings.Split(q.Name, ".")
		var found []contentEntry
		e := filepath.WalkDir(root, func(p string, de fs.DirEntry, err error) error {
			if r.Context().Err() != nil {
				return r.Context().Err()
			}
			if err != nil {
				return nil
			}
			if de.IsDir() {
				if p != root && (strings.HasPrefix(de.Name(), ".") || de.Name() == "node_modules" || de.Name() == "build" || de.Name() == "_out") {
					return fs.SkipDir
				}
				return nil
			}
			if !de.Type().IsRegular() || !strings.HasSuffix(p, ".lean") {
				return nil
			}
			s := string(readSmall(p, 2<<20))
			if !strings.Contains(s, parts[len(parts)-1]) {
				return nil
			}
			rel, ok := relativeTo(root, p)
			if !ok {
				return nil
			}
			for _, item := range indexContents(rel, s) {
				if item.Name == q.Name {
					found = append(found, item)
				}
			}
			return nil
		})
		if e != nil {
			return nil, e
		}
		if len(found) != 1 {
			return nil, errors.New("This declaration has no unique source location in the project.")
		}
		return found[0], nil
	}
	if !fs.ValidPath(q.Path) || strings.ContainsAny(q.Path, "\\:") || !strings.HasSuffix(q.Path, ".lean") {
		return nil, errors.New("Choose a blueprint source in this project.")
	}
	full, e := projectPath(root, q.Path)
	if e != nil {
		return nil, e
	}
	if q.Action == "save" {
		lock := flock.New(full + ".mira-lock")
		ok, e := lock.TryLockContext(r.Context(), 30*time.Millisecond)
		if e != nil || !ok {
			return nil, errors.New("The blueprint is in use.")
		}
		defer lock.Unlock()
	}
	b := readSmall(full, 2<<20)
	if b == nil {
		return nil, errors.New("The blueprint source could not be read.")
	}
	if !isBlueprintSource(string(b)) {
		return nil, errors.New("Choose a Verso blueprint document.")
	}
	rev := digestSource(string(b))
	lake := blueprintLakeRoot(root, full)
	switch q.Action {
	case "read":
	case "save":
		if q.Revision != rev {
			return nil, errors.New("The blueprint changed on disk. Copy your edits before reopening it.")
		}
		if len(q.Source) > 2<<20 || !isBlueprintSource(q.Source) {
			return nil, errors.New("Keep the Verso document heading and its blueprint import when saving.")
		}
		// Preserve the line-ending convention of existing project files.
		src := q.Source
		if strings.Contains(string(b), "\r\n") {
			src = strings.ReplaceAll(strings.ReplaceAll(src, "\r\n", "\n"), "\n", "\r\n")
		}
		if e = replaceTextFile(full, b, []byte(src)); e != nil {
			return nil, e
		}
		b = []byte(src)
		rev = digestSource(src)
	case "check":
		if q.Revision != rev {
			return nil, errors.New("Save the current blueprint before checking it.")
		}
		return a.startBlueprintCheck(d, lake, full, string(b), q.Trust)
	default:
		return nil, errors.New("Unknown blueprint action.")
	}
	return map[string]any{"path": q.Path, "source": string(b), "revision": rev, "toolchain": toolchainFor(lake)}, nil
}

func (a *app) startBlueprintCheck(d *document, root, file, source string, trust bool) (any, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.doc != d {
		return nil, errors.New("The active project changed.")
	}
	if !trust && a.trustedRoot != root {
		return map[string]any{"requiresTrust": true, "toolchain": toolchainFor(root)}, nil
	}
	if configFile(root) == "" {
		return nil, errors.New("The blueprint needs a Lake project for a checked preview.")
	}
	if a.imports.running() || a.builds[root].running() || a.verso.running() {
		return nil, errors.New("Another build is running. Wait for it to finish.")
	}
	if a.verso != nil {
		a.verso.cancel()
	}
	life, cancel := context.WithCancel(context.Background())
	b := &projectBuild{root: root, file: file, owner: d.id, token: randomID(), phase: "Checking blueprint imports", cancel: cancel}
	a.verso = b
	go func() {
		args := []string{"build"}
		for _, mod := range importNames(source) {
			if plainModule.MatchString(mod) {
				args = append(args, "+"+mod+":olean")
			}
		}
		var err error
		var address string
		if len(args) > 1 {
			err = b.run(life, "Preparing blueprint imports", args...)
		}
		if err == nil {
			address, err = renderBlueprint(life, b, source)
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		b.done = true
		if err != nil {
			b.phase = "Blueprint check needs attention"
			b.log += "\n" + err.Error()
			cancel()
			return
		}
		b.phase = "Checked preview"
		b.success = true
		b.outcome = address
	}()
	return b.status(), nil
}

// Prefer the author's generator and its extension implementations for complete blueprints.
func renderBlueprint(ctx context.Context, b *projectBuild, source string) (string, error) {
	entries, err := os.ReadDir(b.root)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), "Main.lean") {
			continue
		}
		main := filepath.Join(b.root, entry.Name())
		code := string(readSmall(main, 128<<10))
		if !strings.Contains(code, "%doc") || (!strings.Contains(code, "blueprintMain") && !strings.Contains(code, "manualMain")) || !strings.Contains(strings.ToLower(code), "blueprint") {
			continue
		}
		// Only use a generator that includes this chapter (possibly transitively).
		rel, ok := relativeTo(b.root, b.file)
		if !ok {
			continue
		}
		module := strings.ReplaceAll(strings.TrimSuffix(rel, ".lean"), "/", ".")
		seen := map[string]bool{}
		var includes func(string) bool
		includes = func(text string) bool {
			for _, dep := range importNames(text) {
				if dep == module {
					return true
				}
				if seen[dep] || !plainModule.MatchString(dep) {
					continue
				}
				seen[dep] = true
				p, e := projectPath(b.root, strings.ReplaceAll(dep, ".", "/")+".lean")
				if e == nil && includes(string(readSmall(p, 2<<20))) {
					return true
				}
			}
			return false
		}
		if !includes(code) {
			continue
		}
		tmp, e := os.MkdirTemp("", "mira-blueprint-")
		if e != nil {
			return "", e
		}
		okBuild := false
		defer func() {
			if !okBuild {
				os.RemoveAll(tmp)
			}
		}()
		args := []string{"build"}
		for _, mod := range importNames(code) {
			if plainModule.MatchString(mod) {
				args = append(args, "+"+mod+":olean")
			}
		}
		if len(args) > 1 {
			if e = b.run(ctx, "Building blueprint chapters", args...); e != nil {
				return "", e
			}
		}
		if e = b.run(ctx, "Rendering the project blueprint", "env", "lean", "--run", main, "--output", tmp, "--with-html-multi", "--without-html-single", "--without-tex"); e != nil {
			return "", e
		}
		dir := filepath.Join(tmp, "html-multi")
		address, e := serveVerso(ctx, tmp, dir, []string{"index.html"})
		okBuild = e == nil
		return address, e
	}
	return renderVerso(ctx, b, "MiraBlueprint", source, true, true, nil)
}
