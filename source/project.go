package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ncruces/zenity"
	"github.com/pelletier/go-toml/v2"
)

type projectEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Dir  bool   `json:"dir"`
}
type library struct {
	Name   string `json:"name"`
	Rev    string `json:"revision,omitempty"`
	State  string `json:"state"`
	locked bool
}
type projectBuild struct {
	mu                    sync.Mutex
	root, store           string
	leanPath              string
	packageLog            string
	cancel                context.CancelFunc
	phase, log            string
	owner, token, outcome string
	file                  string
	done, success         bool
	builtPage             bool
}

func (b *projectBuild) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.log += string(data)
	if len(b.log) > 12000 {
		b.log = b.log[len(b.log)-12000:]
	}
	return len(data), nil
}
func (b *projectBuild) status() any {
	b.mu.Lock()
	defer b.mu.Unlock()
	return map[string]any{"phase": b.phase, "log": strings.ToValidUTF8(b.packageLog+b.log, ""), "done": b.done, "success": b.success, "job": b.token, "outcome": b.outcome}
}
func (b *projectBuild) packageEvent(action, name, location string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.phase = action + " " + name
	b.packageLog += fmt.Sprintf("%s %s · %s\n", action, name, location)
}
func (b *projectBuild) running() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return !b.done
}
func (b *projectBuild) run(ctx context.Context, phase string, args ...string) error {
	b.mu.Lock()
	b.phase = phase
	b.mu.Unlock()
	cmd, e := toolCommand(ctx, b.root, "lake", args...)
	if e != nil {
		return e
	}
	configureBuildCancel(cmd)
	cmd.Env = append(cmd.Env, "MATHLIB_NO_CACHE_ON_UPDATE=1")
	if b.leanPath != "" {
		extra := b.leanPath
		if inherited := os.Getenv("LEAN_PATH"); inherited != "" {
			extra += string(os.PathListSeparator) + inherited
		}
		cmd.Env = append(cmd.Env, "LEAN_PATH="+extra)
	}
	cmd.Stdout = b
	if len(args) > 0 && args[0] == "setup-file" {
		cmd.Stdout = io.Discard
	} // Lake prints its machine-readable import map on stdout.
	cmd.Stderr = b
	cmd.WaitDelay = 3 * time.Second
	return cmd.Run()
}
func readSmall(path string, limit int64) []byte {
	f, e := os.Open(path)
	if e != nil {
		return nil
	}
	defer f.Close()
	s, e := f.Stat()
	if e != nil || !s.Mode().IsRegular() || s.Size() > limit {
		return nil
	}
	b, _ := io.ReadAll(io.LimitReader(f, limit))
	return b
}
func toolchainFor(dir string) string {
	return strings.TrimSpace(string(readSmall(filepath.Join(dir, "lean-toolchain"), 4096)))
}
func configFile(root string) string {
	for _, n := range []string{"lakefile.lean", "lakefile.toml"} {
		p := filepath.Join(root, n)
		if s, e := os.Stat(p); e == nil && s.Mode().IsRegular() {
			return p
		}
	}
	return ""
}
func projectEntries(root, rel string) ([]projectEntry, error) {
	path := root
	if rel != "" {
		var e error
		path, e = projectPath(root, rel)
		if e != nil {
			return nil, e
		}
	}
	dir, e := os.ReadDir(path)
	if e != nil {
		return nil, e
	}
	out := []projectEntry{}
	for _, v := range dir {
		n := v.Name()
		if strings.HasPrefix(n, ".") || n == "lake-packages" || n == "build" || n == "node_modules" || v.Type()&os.ModeSymlink != 0 {
			continue
		}
		if !v.IsDir() && (!v.Type().IsRegular() || !strings.HasSuffix(n, ".lean")) {
			continue
		}
		out = append(out, projectEntry{n, filepath.ToSlash(filepath.Join(rel, n)), v.IsDir()})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}
func projectPath(root, rel string) (string, error) {
	if root == "" || rel == "" || strings.Contains(rel, "\\") || !filepath.IsLocal(filepath.FromSlash(rel)) {
		return "", errors.New("Choose a file in the open project.")
	}
	full := filepath.Join(root, filepath.FromSlash(rel))
	key, ok := relativeTo(root, full)
	if !ok {
		return "", errors.New("The file is outside this project or is missing.")
	}
	return filepath.Join(root, filepath.FromSlash(key)), nil
}
func (a *app) openFolder(path string, expected *document) (any, error) {
	root, e := filepath.Abs(path)
	if e != nil {
		return nil, e
	}
	root, e = filepath.EvalSymlinks(root)
	if e != nil {
		return nil, e
	}
	entries, e := projectEntries(root, "")
	if e != nil {
		return nil, e
	}
	// Keep the current document when locating its original workspace.
	var first string
	if expected != nil && !expected.originalSample {
		if rel, ok := relativeTo(root, expected.path); ok {
			first = rel
		}
	}
	if first == "" {
		for _, v := range entries {
			if !v.Dir && v.Name != "lakefile.lean" {
				first = v.Path
				break
			}
		}
	}
	if first == "" {
		found := errors.New("found")
		_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			n := d.Name()
			if p != root && d.IsDir() && (strings.HasPrefix(n, ".") || n == "lake-packages" || n == "build" || n == "node_modules") {
				return filepath.SkipDir
			}
			if d.Type().IsRegular() && strings.HasSuffix(n, ".lean") && n != "lakefile.lean" {
				first, _ = filepath.Rel(root, p)
				return found
			}
			return nil
		})
	}
	if first == "" && configFile(root) == "" {
		return nil, errors.New("Choose a folder containing Lean sources or a Lake project.")
	}
	var d *document
	if first == "" {
		d = newDocument(filepath.Join(root, "Scratch.lean"), "", "", false)
		d.virtual = true
	} else {
		d, e = loadDocument(filepath.Join(root, first), false)
		if e != nil {
			return nil, e
		}
	}
	d.workspace = root
	return a.replaceDocument(expected, d)
}

var leanRequire = regexp.MustCompile("(?m)^\\s*require\\s+(?:\"[^\"\\n]+\"\\s*/\\s*)?(?:\"([^\"]+)\"|«([^»]+)»|([A-Za-z_][A-Za-z0-9_']*))")

func projectLibraries(root string) []library {
	type entry struct{ Name, Rev, Type, Dir string }
	var m struct {
		PackagesDir string
		Packages    []json.RawMessage
	}
	_ = json.Unmarshal(readSmall(filepath.Join(root, "lake-manifest.json"), 8<<20), &m)
	set := map[string]library{}
	for _, raw := range m.Packages {
		var p entry
		_ = json.Unmarshal(raw, &p)
		if p.Name == "" {
			var old struct{ Git, Path *entry }
			_ = json.Unmarshal(raw, &old)
			if old.Git != nil {
				p = *old.Git
			} else if old.Path != nil {
				p = *old.Path
				p.Type = "path"
			}
		}
		if p.Name == "" {
			continue
		}
		state := "Needs download"
		if p.Type == "path" {
			state = "Local dependency"
		} else if filepath.IsLocal(p.Name) {
			for _, base := range []string{m.PackagesDir, ".lake/packages", "lake-packages"} {
				if base != "" && filepath.IsLocal(base) {
					if s, e := os.Stat(filepath.Join(root, base, p.Name)); e == nil && s.IsDir() {
						state = "Downloaded"
						break
					}
				}
			}
		}
		set[p.Name] = library{p.Name, p.Rev, state, true}
	}
	cfg := configFile(root)
	var names []string
	raw := readSmall(cfg, 4<<20)
	if strings.HasSuffix(cfg, ".toml") {
		var t struct{ Require []struct{ Name string } }
		if toml.Unmarshal(raw, &t) == nil {
			for _, p := range t.Require {
				names = append(names, p.Name)
			}
		}
	} else {
		for _, match := range leanRequire.FindAllStringSubmatch(string(raw), -1) {
			for _, v := range match[1:] {
				if v != "" {
					names = append(names, v)
					break
				}
			}
		}
	}
	for _, n := range names {
		if n != "" {
			if _, ok := set[n]; !ok {
				set[n] = library{Name: n, State: "Declared"}
			}
		}
	}
	libs := make([]library, 0, len(set))
	for _, l := range set {
		libs = append(libs, l)
	}
	sort.Slice(libs, func(i, j int) bool { return libs[i].Name < libs[j].Name })
	return libs
}

var moduleName = regexp.MustCompile(`^[\pL_][\pL\pN\pM_']*(\.[\pL_][\pL\pN\pM_']*)*$`)
var libraryName = regexp.MustCompile("^[\\pL_][\\pL\\pM\\pN_'-]*$")
var gitRef = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_./+-]*$")

func addDependency(root, name, repo, revision string) error {
	if !libraryName.MatchString(name) || len(name) > 100 {
		return errors.New("Enter the package name from its Lake configuration. Hyphens are supported.")
	}
	u, e := url.Parse(repo)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path == "" || u.RawQuery != "" || u.Fragment != "" || len(repo) > 2048 || strings.ContainsAny(repo, "\r\n\t\\\" ") {
		return errors.New("Use an HTTPS Git repository URL.")
	}
	if revision != "" && (!gitRef.MatchString(revision) || len(revision) > 180) {
		return errors.New("Enter a Git tag, branch or commit.")
	}
	path := configFile(root)
	if path == "" {
		return errors.New("This folder has no Lake configuration.")
	}
	for _, l := range projectLibraries(root) {
		if strings.EqualFold(l.Name, name) {
			return errors.New("This package is already listed in the project.")
		}
	}
	raw := readSmall(path, 4<<20)
	if raw == nil {
		return errors.New("Could not read the Lake configuration.")
	}
	var text string
	if strings.HasSuffix(path, ".toml") {
		text = "\n[[require]]\nname = " + strconv.Quote(name) + "\ngit = " + strconv.Quote(repo) + "\n"
		if revision != "" {
			text += "rev = " + strconv.Quote(revision) + "\n"
		}
	} else {
		text = "\nrequire «" + name + "» from git " + strconv.Quote(repo)
		if revision != "" {
			text += " @ " + strconv.Quote(revision)
		}
		text += "\n"
	}
	if strings.Contains(string(raw), "\r\n") {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	updated := append(append([]byte(nil), raw...), []byte(text)...)
	if strings.HasSuffix(path, ".toml") {
		var parsed map[string]any
		if e := toml.Unmarshal(updated, &parsed); e != nil {
			return fmt.Errorf("Lake configuration: %w", e)
		}
	}
	return replaceTextFile(path, raw, updated)
}
func (a *app) prepare(d *document, root string, trust bool, name, repo, revision string) (any, error) {
	if !trust {
		return nil, errors.New("Review the project before running Lake.")
	}
	a.editMu.Lock()
	defer a.editMu.Unlock()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.doc != d || a.projectRoot != root || configFile(root) == "" {
		return nil, errors.New("Open a Lake project to prepare its libraries.")
	}
	if a.builds[root].running() || a.imports.running() {
		return nil, errors.New("A project build is already running.")
	}
	if name != "" {
		if e := addDependency(root, name, repo, revision); e != nil {
			return nil, e
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	b := &projectBuild{root: root, store: a.packageStore(), cancel: cancel, phase: "Preparing project"}
	if a.builds == nil {
		a.builds = make(map[string]*projectBuild)
	}
	a.builds[root] = b
	a.trustedRoot = root
	go func() {
		defer cancel()
		libs := projectLibraries(root)
		var missing []string
		mathlib := false
		for _, l := range libs {
			if !l.locked && libraryName.MatchString(l.Name) {
				missing = append(missing, l.Name)
			}
			if l.Name == "mathlib" {
				mathlib = true
			}
		}
		var e error
		if mathlib && a.draftDir != "" {
			e = a.linkProjectBundle(ctx, root, true)
		}
		if e == nil && b.store != "" {
			e = prepareLockedSources(ctx, b, dependencyPin{Name: name, Type: "git", URL: repo, Rev: revision})
		}
		if e == nil && len(missing) > 0 {
			e = b.run(ctx, "Resolving packages", append([]string{"update"}, missing...)...)
		}
		if e == nil && mathlib && ctx.Err() == nil {
			if err := b.run(ctx, "Fetching compiled mathlib files", "exe", "cache", "get"); err != nil && ctx.Err() == nil {
				e = fmt.Errorf("Could not retrieve the compiled mathlib cache: %w. Retry when the cache is available, or use the file’s import setup for a targeted source build.", err)
			}
		}
		if e == nil && name != "" && ctx.Err() == nil {
			e = b.run(ctx, "Building "+name, "build", "@"+name)
		}
		if e == nil && ctx.Err() == nil {
			e = b.run(ctx, "Building project", "build")
		}
		if e == nil && ctx.Err() == nil {
			a.editMu.Lock()
			a.mu.Lock()
			var previous *document
			if a.projectRoot == root {
				a.clearWarm()
				a.closeVerso()
				previous = a.preview
				a.preview = nil
			}
			a.mu.Unlock()
			previous.close()
			a.editMu.Unlock()
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		b.done = true
		switch {
		case ctx.Err() != nil:
			b.phase = "Build cancelled"
		case e != nil:
			b.phase = "Build failed"
			b.log += "\n" + e.Error()
		default:
			b.phase = "Project ready"
			b.success = true
		}
	}()
	return b.status(), nil
}
func (a *app) folderRequest(r *http.Request) (any, error) {
	var p struct {
		Doc, Path, Name, Repository, Revision string
		Trust                                 bool
	}
	if err := decode(r, &p); err != nil {
		return nil, err
	}
	d, err := a.document(p.Doc)
	if err != nil {
		return nil, err
	}
	a.mu.RLock()
	root, b, trusted := a.projectRoot, a.builds[a.projectRoot], a.trustedID == d.id || (a.projectRoot != "" && a.trustedRoot == a.projectRoot)
	a.mu.RUnlock()
	switch r.URL.Path {
	case "/api/folder/choose":
		path, e := zenity.SelectFile(zenity.Directory(), zenity.Title("Open Lean project folder"))
		if errors.Is(e, zenity.ErrCanceled) {
			return map[string]bool{"cancelled": true}, nil
		}
		if e != nil {
			return nil, e
		}
		return a.openFolder(path, d)
	case "/api/folder/info":
		if root == "" {
			return map[string]any{"active": false, "trusted": trusted}, nil
		}
		current, _ := relativeTo(root, d.path)
		libs := projectLibraries(root)
		states := map[string]string{}
		manifest := readDependencyManifest(filepath.Join(root, "lake-manifest.json"))
		bundled := matchingMathlib(root)
		var release packageLock
		_ = json.Unmarshal(bundledManifest, &release)
		installed := map[string]lockedPackage{}
		for _, pin := range release.Packages {
			installed[pin.Name] = pin
		}
		for _, pin := range manifest.Packages {
			path := cachedPackage(a.packageStore(), pin)
			local, known := installed[pin.Name]
			switch {
			case bundled && known:
				states[pin.Name] = "Bundled"
			case path != "" && fileExists(filepath.Join(path, "HEAD")):
				states[pin.Name] = "Available in shared cache"
			case known && a.draftDir != "" && local.Rev != pin.Rev && repositoryKey(local.URL) == repositoryKey(pin.URL) && isDirectory(filepath.Join(a.libraryRoot(), ".lake", "packages", pin.Name)):
				states[pin.Name] = "Different version required"
			case path != "":
				// A different pinned revision of the same repository may already be cached.
				entries, _ := os.ReadDir(filepath.Dir(path))
				for _, e := range entries {
					if e.IsDir() && gitCommit.MatchString(e.Name()) && fileExists(filepath.Join(filepath.Dir(path), e.Name(), "HEAD")) {
						states[pin.Name] = "Different version required"
						break
					}
				}
			}
		}
		for i, l := range libs {
			if l.State == "Needs download" && states[l.Name] != "" {
				libs[i].State = states[l.Name]
			}
		}
		return map[string]any{"active": true, "name": filepath.Base(root), "key": fmt.Sprintf("%x", sha256.Sum256([]byte(root))), "path": current, "lake": configFile(root) != "", "toolchain": toolchainFor(root), "libraries": libs, "trusted": trusted}, nil
	}
	if root == "" {
		return nil, errors.New("Open the project folder containing this file.")
	}
	switch r.URL.Path {
	case "/api/folder/list":
		return projectEntries(root, p.Path)
	case "/api/folder/import":
		if !moduleName.MatchString(p.Name) || len(p.Name) > 500 {
			return nil, errors.New("Invalid module name.")
		}
		suffix := strings.ReplaceAll(p.Name, ".", "/") + ".lean"
		if _, e := projectPath(root, suffix); e == nil {
			return map[string]string{"path": suffix}, nil
		}
		var matches []string
		_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, e error) error {
			if e != nil {
				return nil
			}
			if entry.IsDir() && path != root && (strings.HasPrefix(entry.Name(), ".") || entry.Name() == "lake-packages" || entry.Name() == "build" || entry.Name() == "node_modules") {
				return filepath.SkipDir
			}
			if entry.Type().IsRegular() && strings.HasSuffix(filepath.ToSlash(path), "/"+suffix) {
				rel, _ := filepath.Rel(root, path)
				matches = append(matches, filepath.ToSlash(rel))
				if len(matches) > 1 {
					return filepath.SkipAll
				}
			}
			return nil
		})
		if len(matches) == 1 {
			return map[string]string{"path": matches[0]}, nil
		}
		return nil, nil
	case "/api/folder/open":
		path, e := projectPath(root, p.Path)
		if e != nil {
			return nil, e
		}
		next, e := loadDocument(path, false)
		if e != nil {
			return nil, e
		}
		next.workspace = root
		return a.replaceDocument(d, next)
	case "/api/folder/prepare":
		return a.prepare(d, root, p.Trust, "", "", "")
	case "/api/folder/add":
		if p.Name == "" {
			return nil, errors.New("Enter a package name.")
		}
		return a.prepare(d, root, p.Trust, p.Name, p.Repository, p.Revision)
	case "/api/folder/cancel", "/api/folder/build":
		if b == nil || b.root != root {
			return nil, nil
		}
		if r.URL.Path == "/api/folder/cancel" {
			b.cancel()
		}
		return b.status(), nil
	}
	return nil, errors.New("Unknown project action.")
}
