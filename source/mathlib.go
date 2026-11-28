package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"github.com/pelletier/go-toml/v2"
)

//go:embed offline/lake-manifest.json
var bundledManifest []byte

var bundleSHA = "318ab36ec7de7fbbe507cac8bc13cdf933f812b387c26da7fbc6c585ae71aea7"
const mathlibRequirement = "\n[[require]]\nname = \"mathlib\"\nscope = \"leanprover-community\"\ngit = \"https://github.com/leanprover-community/mathlib4\"\nrev = \"v4.36.0\"\n"

type lockedPackage struct {
	Name, Scope, Rev, Type, URL, ConfigFile, ManifestFile string
	Inherited                                             bool
}
type packageLock struct {
	Packages      []lockedPackage
	Name, Version string
}

func manifestNamed(pkg string) string {
	var m map[string]any
	_ = json.Unmarshal(bundledManifest, &m)
	m["name"] = pkg
	b, _ := json.MarshalIndent(m, "", "  ")
	return string(b) + "\n"
}
func matchingMathlib(root string) bool {
	var release, current packageLock
	if json.Unmarshal(bundledManifest, &release) != nil || json.Unmarshal(readSmall(filepath.Join(root, "lake-manifest.json"), 1<<20), &current) != nil {
		return false
	}
	pins := map[string]lockedPackage{}
	for _, p := range current.Packages {
		pins[p.Name] = p
	}
	for _, p := range release.Packages {
		got := pins[p.Name]
		if got.Type != "git" || got.Rev != p.Rev || strings.TrimSuffix(got.URL, ".git") != strings.TrimSuffix(p.URL, ".git") {
			return false
		}
	}
	return strings.TrimSpace(toolchainFor(root)) == "leanprover/lean4:v"+workedProof.Version
}

func (a *app) libraryRoot() string {
	return filepath.Join(filepath.Dir(a.draftDir), "Libraries", "mathlib4-"+workedProof.Version)
}
func bundledArchive() (string, error) {
	exe, e := os.Executable()
	if e != nil {
		return "", e
	}
	dir := filepath.Dir(exe)
	for _, p := range []string{filepath.Join(dir, "tools", "mathlib.zip"), filepath.Join(dir, "..", "Resources", "mathlib.zip"), filepath.Join(dir, "..", "resources", "mathlib.zip"), filepath.Join(dir, "../../../..", "resources", "mathlib.zip")} {
		if i, e := os.Stat(p); e == nil && i.Mode().IsRegular() {
			return p, nil
		}
	}
	return "", errors.New("The bundled mathlib archive is missing. Extract the entire MIЯA download, including its tools folder.")
}

func unpackMathlib(ctx context.Context, root string) error {
	if string(readSmall(filepath.Join(root, "bundle.sha256"), 100)) == bundleSHA {
		return nil
	}
	src, e := bundledArchive()
	if e != nil {
		return e
	}
	file, e := os.Open(src)
	if e != nil {
		return e
	}
	defer file.Close()
	h := sha256.New()
	size, e := io.Copy(h, file)
	if e != nil {
		return e
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != bundleSHA {
		return errors.New("The bundled mathlib archive did not match the release checksum. Extract a fresh copy.")
	}
	archive, e := zip.NewReader(file, size)
	if e != nil {
		return e
	}
	parent := filepath.Dir(root)
	stage, e := os.MkdirTemp(parent, "mathlib-install-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(stage)
	for _, entry := range archive.File {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel := filepath.FromSlash(entry.Name)
		if !filepath.IsLocal(rel) || !entry.Mode().IsRegular() {
			return errors.New("Invalid entry in the mathlib archive.")
		}
		out := filepath.Join(stage, ".lake", "packages", rel)
		if e = os.MkdirAll(filepath.Dir(out), 0700); e != nil {
			return e
		}
		input, e := entry.Open()
		if e != nil {
			return e
		}
		dest, e := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600|(entry.Mode().Perm()&0100))
		if e != nil {
			input.Close()
			return e
		}
		_, copyErr := io.Copy(dest, input)
		e = errors.Join(copyErr, dest.Close(), input.Close())
		if e != nil {
			return e
		}
	}
	var m packageLock
	if e = json.Unmarshal(bundledManifest, &m); e != nil {
		return e
	}
	paths := []map[string]any{}
	for _, p := range m.Packages {
		paths = append(paths, map[string]any{"type": "path", "name": p.Name, "scope": p.Scope, "inherited": p.Inherited, "manifestFile": p.ManifestFile, "configFile": p.ConfigFile, "dir": filepath.Join(root, ".lake", "packages", p.Name)})
	}
	overrides, _ := json.Marshal(map[string]any{"version": m.Version, "packages": paths, "miraBundledRelease": bundleSHA})
	if e = os.MkdirAll(filepath.Join(stage, ".lake"), 0700); e != nil {
		return e
	}
	files := map[string]string{"lakefile.toml": "name = \"mira_mathlib\"\n" + mathlibRequirement, "lean-toolchain": "leanprover/lean4:v" + workedProof.Version + "\n", "lake-manifest.json": string(bundledManifest), ".lake/package-overrides.json": string(overrides), "bundle.sha256": bundleSHA}
	for name, body := range files {
		if e = os.WriteFile(filepath.Join(stage, filepath.FromSlash(name)), []byte(body), 0600); e != nil {
			return e
		}
	}
	return os.Rename(stage, root)
}

var importHeader = regexp.MustCompile(`^(?:(?:public|private|meta|all)\s+)*import\s+(.+)$`)
var mathlibModule = regexp.MustCompile(`^Mathlib(?:\.[\pL_][\pL\pN_'!]*)*$`)

// Mathlib also ships theorem modules outside the Mathlib namespace.
func bundledExtra(name string) bool {
	family, _, _ := strings.Cut(name, ".")
	if family != "Archive" && family != "Counterexamples" {
		return false
	}
	catalog, err := loadCatalog()
	return err == nil && catalog.modules[name]
}

func importedMathlib(source string) []string {
	var modules []string
	for _, name := range importNames(source) {
		if mathlibModule.MatchString(name) || bundledExtra(name) {
			modules = append(modules, name)
		}
	}
	return modules
}
func importNames(source string) []string {
	seen := map[string]bool{}
	var out []string
	depth := 0
	for _, line := range strings.Split(source, "\n") {
		var code strings.Builder
		for i := 0; i < len(line); {
			if strings.HasPrefix(line[i:], "/-") {
				depth++
				i += 2
				continue
			}
			if depth > 0 {
				if strings.HasPrefix(line[i:], "-/") {
					depth--
					i += 2
				} else {
					i++
				}
				continue
			}
			if strings.HasPrefix(line[i:], "--") {
				break
			}
			code.WriteByte(line[i])
			i++
		}
		text := strings.TrimSpace(code.String())
		m := importHeader.FindStringSubmatch(text)
		if m == nil {
			if text != "" && text != "module" && text != "prelude" && !strings.HasPrefix(text, "module ") {
				break
			}
			continue
		}
		for _, name := range strings.Fields(m[1]) {
			if name != "all" && !seen[name] {
				seen[name] = true
				out = append(out, name)
			}
		}
	}
	return out
}
func objectsReady(root string, modules []string) bool {
	if string(readSmall(filepath.Join(root, "bundle.sha256"), 100)) != bundleSHA {
		return false
	}
	for _, m := range modules {
		p := filepath.Join(root, ".lake", "packages", "mathlib", ".lake", "build", "lib", "lean", filepath.FromSlash(strings.ReplaceAll(m, ".", "/"))+".olean")
		if i, e := os.Stat(p); e != nil || i.Size() == 0 {
			return false
		}
	}
	return true
}

// A normal Lake build (including setup-file started by the Lean worker) must
// resolve the same source tree as an interactive check.
func (a *app) linkProjectBundle(ctx context.Context, root string, install bool) error {
	if !matchingMathlib(root) || isDirectory(filepath.Join(root, ".lake", "packages", "mathlib")) {
		return nil
	}
	dest := filepath.Join(root, ".lake", "package-overrides.json")
	if _, e := os.Stat(dest); e == nil {
		return nil
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	shared := a.libraryRoot()
	if !objectsReady(shared, nil) {
		if !install {
			return nil
		}
		if e := os.MkdirAll(filepath.Dir(shared), 0700); e != nil {
			return e
		}
		lock := flock.New(shared + ".lock")
		if _, e := lock.TryLockContext(ctx, 200*time.Millisecond); e != nil {
			return e
		}
		e := unpackMathlib(ctx, shared)
		_ = lock.Unlock()
		if e != nil {
			return e
		}
	}
	content := readSmall(filepath.Join(shared, ".lake", "package-overrides.json"), 1<<20)
	if len(content) == 0 {
		return errors.New("The shared mathlib package map is missing.")
	}
	if e := os.MkdirAll(filepath.Dir(dest), 0700); e != nil {
		return e
	}
	return createMissing(dest, string(content))
}

func (a *app) runMathlib(b *projectBuild, modules []string, build bool, ctx context.Context) {
	defer b.cancel()
	root := a.libraryRoot()
	parent := filepath.Dir(root)
	e := os.MkdirAll(parent, 0700)
	lock := flock.New(root + ".lock")
	if e == nil {
		_, e = lock.TryLockContext(ctx, 200*time.Millisecond)
	}
	if e == nil {
		defer lock.Unlock()
		e = unpackMathlib(ctx, root)
		if e == nil && !objectsReady(root, modules) {
			if build {
				targets := []string{"build"}
				for _, m := range modules {
					targets = append(targets, "+"+m)
				}
				e = b.run(ctx, "Building imported mathlib modules", targets...)
			} else {
				e = b.run(ctx, "Downloading compiled mathlib modules", append([]string{"exe", "cache", "get"}, modules...)...)
			}
			if e == nil && !objectsReady(root, modules) {
				e = errors.New("The cache has no compiled result for one or more imports. Retry the download or build those imports from source.")
			}
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.done = true
	b.success = e == nil
	switch {
	case ctx.Err() != nil:
		b.phase = "Mathlib setup cancelled"
	case e != nil:
		b.phase = "Mathlib setup needs attention"
		b.log += "\n" + e.Error()
	default:
		b.phase = "Mathlib ready"
	}
}

// A project with its own mathlib checkout must build archived imports at its own revision.
func (a *app) prepareProjectArchives(d *document, root string, modules []string) *projectBuild {
	pkg := filepath.Join(root, ".lake", "packages", "mathlib")
	if !isDirectory(pkg) {
		return nil
	}
	targets := []string{"build"}
	for _, name := range modules {
		if !bundledExtra(name) {
			continue
		}
		rel := filepath.FromSlash(strings.ReplaceAll(name, ".", "/"))
		if _, err := os.Stat(filepath.Join(pkg, rel+".lean")); err != nil {
			continue
		}
		if _, err := os.Stat(filepath.Join(pkg, ".lake", "build", "lib", "lean", rel+".olean")); errors.Is(err, os.ErrNotExist) {
			targets = append(targets, "+"+name)
		}
	}
	if len(targets) == 1 {
		return nil
	}
	a.mathlibBuildDoc = d.id
	if a.mathlibBuild.running() {
		return a.mathlibBuild
	}
	ctx, cancel := context.WithCancel(context.Background())
	job := &projectBuild{root: root, phase: "Preparing this project's archived proofs", cancel: cancel}
	a.mathlibBuild = job
	go func() {
		defer cancel()
		err := job.run(ctx, "Building archived proofs at the project revision", targets...)
		job.mu.Lock()
		defer job.mu.Unlock()
		job.done = true
		job.success = err == nil
		if err == nil {
			job.phase = "Archived proofs ready"
		} else {
			job.phase = "Archive build needs attention"
			job.log += "\n" + err.Error()
		}
	}()
	return job
}

// Called with the application mutex after the local project has been trusted.
func (a *app) mathlibFor(d *document, source string, build bool) (string, *projectBuild, error) {
	root, lake := projectDir(d.path)
	modules := importedMathlib(source)
	if a.draftDir == "" || d.originalSample {
		return d.path, nil, nil
	}
	shared := a.libraryRoot()
	// setup-file starts a second Lake process. Both it and the first server read this
	// machine-local override. The project's source configuration and lock remain portable.
	var override string
	var existing, bundled []byte
	if lake {
		// A project may define its own Archive modules or even shadow a bundled module.
		resolvedModules := modules[:0]
		for _, m := range modules {
			if bundledExtra(m) {
				if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(strings.ReplaceAll(m, ".", "/"))+".lean")); err == nil {
					continue
				}
			}
			resolvedModules = append(resolvedModules, m)
		}
		modules = resolvedModules
		if job := a.prepareProjectArchives(d, root, modules); job != nil {
			return d.path, job, nil
		}
		override = filepath.Join(root, ".lake", "package-overrides.json")
		existing = readSmall(override, 1<<20)
		bundled = readSmall(filepath.Join(shared, ".lake", "package-overrides.json"), 1<<20)
		owns := len(bundled) > 0 && bytes.Equal(bundled, existing)
		if !matchingMathlib(root) {
			if owns {
				if e := os.Remove(override); e != nil {
					return "", nil, e
				}
			}
			if len(modules) > 0 && stableLeanPin.MatchString(toolchainFor(root)) && !hasMathlib(root) {
				return "", nil, errUndeclaredMathlib
			}
			return d.path, nil, nil
		}
		if existing != nil && !owns {
			return d.path, nil, nil
		}
		if isDirectory(filepath.Join(root, ".lake", "packages", "mathlib")) {
			return d.path, nil, nil
		}
	} else if len(modules) == 0 || (toolchainFor(root) != "" && toolchainFor(root) != "leanprover/lean4:v"+workedProof.Version) {
		return d.path, nil, nil
	}
	resolved := d.path
	if !lake {
		resolved = filepath.Join(shared, "MiraScratch_"+d.id+".lean")
	}
	if string(readSmall(filepath.Join(shared, "bundle.sha256"), 100)) == bundleSHA {
		present := []string{}
		for _, module := range modules {
			src := filepath.Join(shared, ".lake", "packages", "mathlib", filepath.FromSlash(strings.ReplaceAll(module, ".", "/"))+".lean")
			if st, e := os.Stat(src); e == nil && st.Mode().IsRegular() {
				present = append(present, module)
			}
		}
		// Let Lean diagnose a misspelled import in the actual source.
		modules = present
	}
	if objectsReady(shared, modules) {
		if lake && existing == nil {
			if e := os.MkdirAll(filepath.Dir(override), 0700); e != nil {
				return "", nil, e
			}
			if len(bundled) == 0 {
				return "", nil, errors.New("The shared mathlib package map is missing.")
			}
			if e := createMissing(override, string(bundled)); e != nil {
				return "", nil, e
			}
		}
		return resolved, nil, nil
	}
	if a.mathlibBuild.running() {
		a.mathlibBuildDoc = d.id
		return resolved, a.mathlibBuild, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	b := &projectBuild{root: shared, phase: "Installing bundled mathlib sources", cancel: cancel}
	a.mathlibBuild = b
	a.mathlibBuildDoc = d.id
	go a.runMathlib(b, modules, build, ctx)
	return resolved, b, nil
}

func (a *app) mathlibRequest(r *http.Request) (any, error) {
	var q struct{ Doc, Source string }
	if e := decode(r, &q); e != nil {
		return nil, e
	}
	d, e := a.document(q.Doc)
	if e != nil {
		return nil, e
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	b := a.mathlibBuild
	if b == nil || a.mathlibBuildDoc != d.id {
		return nil, errors.New("No mathlib setup is active for this file.")
	}
	switch r.URL.Path {
	case "/api/mathlib/cancel":
		b.cancel()
	case "/api/mathlib/build":
		if len(q.Source) > 4<<20 || a.trustedID != d.id {
			return nil, errors.New("Check this draft in a trusted project first.")
		}
		_, b, e = a.mathlibFor(d, q.Source, true)
		if e != nil {
			return nil, e
		}
		if b == nil {
			return map[string]any{"done": true, "success": true}, nil
		}
	}
	return b.status(), nil
}

var errUndeclaredMathlib = errors.New("This project has not declared mathlib.")
var stableLeanPin = regexp.MustCompile(`^leanprover/lean4:(v[0-9]+\.[0-9]+\.[0-9]+(?:-rc[0-9]+)?)$`)

func hasMathlib(root string) bool {
	for _, p := range projectLibraries(root) {
		if p.Name == "mathlib" {
			return true
		}
	}
	return false
}

// Existing projects opt in to changing their Lake configuration. New projects
// already have a portable lock with the release's complete dependency graph.
func (a *app) enableProjectMathlib(r *http.Request) (any, error) {
	var q struct{ Doc string }
	if e := decode(r, &q); e != nil {
		return nil, e
	}
	d, e := a.document(q.Doc)
	if e != nil {
		return nil, e
	}
	root, lake := projectDir(d.path)
	pin := stableLeanPin.FindStringSubmatch(toolchainFor(root))
	a.mu.RLock()
	trusted := a.trustedID == d.id && a.projectRoot == root
	a.mu.RUnlock()
	if !trusted || !lake || len(pin) != 2 {
		return nil, errors.New("Enable Lean for a project with a pinned Lean release first.")
	}
	if pin[1] == "v"+workedProof.Version && len(projectLibraries(root)) == 0 && filepath.Ext(configFile(root)) == ".toml" {
		a.editMu.Lock()
		defer a.editMu.Unlock()
		if _, e = a.document(q.Doc); e != nil {
			return nil, e
		}
		cfg := configFile(root)
		before := readSmall(cfg, 4<<20)
		var packageInfo struct{ Name string }
		if e = toml.Unmarshal(before, &packageInfo); e != nil {
			return nil, e
		}
		if packageInfo.Name == "" {
			return nil, errors.New("The Lake configuration must include a package name.")
		}
		lockFile := filepath.Join(root, "lake-manifest.json")
		old, readErr := os.ReadFile(lockFile)
		if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
			return nil, readErr
		}
		updated := append(append([]byte(nil), before...), []byte(mathlibRequirement)...)
		if e = replaceTextFile(cfg, before, updated); e != nil {
			return nil, e
		}
		if readErr == nil {
			e = replaceTextFile(lockFile, old, []byte(manifestNamed(packageInfo.Name)))
		} else {
			e = newSource(lockFile, manifestNamed(packageInfo.Name))
		}
		if e != nil {
			return nil, errors.Join(e, replaceTextFile(cfg, updated, before))
		}
		return map[string]bool{"ready": true}, nil
	}
	if hasMathlib(root) {
		return map[string]bool{"ready": true}, nil
	}
	return a.prepare(d, root, true, "mathlib", "https://github.com/leanprover-community/mathlib4", pin[1])
}
