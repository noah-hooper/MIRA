package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/gofrs/flock"
)

// Lake is allowed to run only after trust. Read its lock and local files first so
// that opening the language server cannot implicitly clone a research project's dependencies.
type dependencyPin struct{ Name, Type, Dir, Rev, URL, SubDir string }
type dependencyManifest struct {
	PackagesDir string
	Packages    []dependencyPin
}
type importPackage struct {
	dependencyPin
	path, checkout, state string
}
type importPlan struct {
	root                                   string
	packages                               []importPackage
	missing, repair, blocked, cache, build []string
	unlocked, wholeMathlib                 bool
}

var gitCommit = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)
var plainModule = regexp.MustCompile(`^[\pL\pN_'][\pL\pN_'.]*$`)

func rooted(root, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(root, p)
}
func readDependencyManifest(path string) dependencyManifest {
	var m dependencyManifest
	_ = json.Unmarshal(readSmall(path, 4<<20), &m)
	return m
}
func checkoutHEAD(checkout string) string {
	gitDir := filepath.Join(checkout, ".git")
	if f := strings.TrimSpace(string(readSmall(gitDir, 2048))); strings.HasPrefix(f, "gitdir: ") {
		gitDir = rooted(checkout, strings.TrimPrefix(f, "gitdir: "))
	}
	head := strings.TrimSpace(string(readSmall(filepath.Join(gitDir, "HEAD"), 1024)))
	if gitCommit.MatchString(head) {
		return head
	}
	ref, ok := strings.CutPrefix(head, "ref: ")
	if !ok || !strings.HasPrefix(ref, "refs/") || !filepath.IsLocal(filepath.FromSlash(ref)) {
		return ""
	}
	base := gitDir
	if common := strings.TrimSpace(string(readSmall(filepath.Join(gitDir, "commondir"), 2048))); common != "" {
		base = rooted(gitDir, common)
	}
	hash := strings.TrimSpace(string(readSmall(filepath.Join(base, filepath.FromSlash(ref)), 1024)))
	if gitCommit.MatchString(hash) {
		return hash
	}
	for _, line := range strings.Split(string(readSmall(filepath.Join(base, "packed-refs"), 4<<20)), "\n") {
		v, r, ok := strings.Cut(line, " ")
		if ok && strings.TrimSpace(r) == ref && gitCommit.MatchString(v) {
			return v
		}
	}
	return ""
}
func modulePath(root, name, ext string) string {
	return filepath.Join(root, filepath.FromSlash(strings.ReplaceAll(name, ".", "/"))+ext)
}
func objectExists(root, name string) bool {
	i, e := os.Stat(modulePath(filepath.Join(root, ".lake", "build", "lib", "lean"), name, ".olean"))
	return e == nil && i.Size() > 0
}
func mathlibFamily(n string) bool {
	first, _, _ := strings.Cut(n, ".")
	return first == "Mathlib" || first == "Archive" || first == "Counterexamples"
}
func inspectImports(root, source string, expand bool) *importPlan {
	if configFile(root) == "" {
		return nil
	}
	m := readDependencyManifest(filepath.Join(root, "lake-manifest.json"))
	if len(m.Packages) == 0 && !hasMathlib(root) {
		return nil
	}
	if !hasMathlib(root) && !slices.ContainsFunc(m.Packages, func(p dependencyPin) bool { return p.Name == "mathlib" }) {
		gitPins := false
		for _, p := range m.Packages {
			if p.Type == "path" {
				continue
			}
			if p.Type != "git" || repositoryKey(p.URL) == "" || !gitCommit.MatchString(p.Rev) {
				return nil
			}
			gitPins = true
		}
		if !gitPins || packagesDirectory(root, m) != filepath.Join(root, ".lake", "packages") {
			return nil
		}
	}
	plan := &importPlan{root: root, wholeMathlib: slices.Contains(importNames(source), "Mathlib")}
	if len(m.Packages) == 0 {
		plan.unlocked = true
		return plan
	}
	base := packagesDirectory(root, m)
	overrides := map[string]dependencyPin{}
	for _, o := range readDependencyManifest(filepath.Join(root, ".lake", "package-overrides.json")).Packages {
		overrides[o.Name] = o
	}
	for _, pin := range m.Packages {
		if o, ok := overrides[pin.Name]; ok {
			pin = o
		}
		p := importPackage{dependencyPin: pin}
		if pin.Name == "" || !filepath.IsLocal(pin.Name) || filepath.Base(pin.Name) != pin.Name {
			plan.blocked = append(plan.blocked, "Invalid package name in lake-manifest.json")
			continue
		}
		switch pin.Type {
		case "path":
			p.path = rooted(root, filepath.FromSlash(pin.Dir))
			if pin.Dir == "" || !isDirectory(p.path) {
				plan.blocked = append(plan.blocked, "Local path unavailable for "+pin.Name)
			}
		case "git":
			p.checkout = filepath.Join(base, pin.Name)
			p.path = p.checkout
			if pin.SubDir != "" {
				if !filepath.IsLocal(filepath.FromSlash(pin.SubDir)) {
					plan.blocked = append(plan.blocked, "Invalid package subdirectory for "+pin.Name)
					continue
				}
				p.path = filepath.Join(p.path, filepath.FromSlash(pin.SubDir))
			}
			info, err := os.Lstat(p.checkout)
			switch {
			case errors.Is(err, os.ErrNotExist):
				p.state = "missing"
				plan.missing = append(plan.missing, pin.Name)
			case err != nil:
				plan.blocked = append(plan.blocked, "Cannot read "+pin.Name)
			case info.Mode()&os.ModeSymlink != 0:
				if !isDirectory(p.path) {
					plan.blocked = append(plan.blocked, "Broken package link for "+pin.Name)
				}
			case checkoutHEAD(p.checkout) != pin.Rev:
				p.state = "repair"
				plan.repair = append(plan.repair, pin.Name)
			}
		default:
			plan.blocked = append(plan.blocked, "Unsupported dependency entry for "+pin.Name)
			continue
		}
		plan.packages = append(plan.packages, p)
	}
	if len(plan.missing)+len(plan.repair)+len(plan.blocked) > 0 {
		return plan
	}
	roots := sourceRoots(root)
	var mathRoot string
	for _, p := range plan.packages {
		if p.Name == "mathlib" {
			mathRoot = p.path
		}
	}
	seen := map[string]bool{}
	var visit func(string, bool)
	visit = func(name string, direct bool) {
		if seen[name] || !plainModule.MatchString(name) || strings.Contains(name, "..") {
			return
		}
		seen[name] = true
		for _, src := range roots {
			path := modulePath(src, name, ".lean")
			if fileExists(path) {
				if objectExists(root, name) {
					return
				}
				if direct {
					plan.build = append(plan.build, name)
				}
				if expand {
					for _, sub := range importNames(string(readSmall(path, 4<<20))) {
						visit(sub, false)
					}
				}
				return
			}
		}
		if mathRoot != "" && mathlibFamily(name) {
			if !objectExists(mathRoot, name) && fileExists(modulePath(mathRoot, name, ".lean")) {
				plan.cache = append(plan.cache, name)
			}
			return
		}
		for _, p := range plan.packages {
			path := modulePath(p.path, name, ".lean")
			if fileExists(path) {
				if objectExists(p.path, name) {
					return
				}
				if direct {
					plan.build = append(plan.build, name)
				}
				if expand {
					for _, sub := range importNames(string(readSmall(path, 4<<20))) {
						visit(sub, false)
					}
				}
				return
			}
		}
	}
	for _, name := range importNames(source) {
		visit(name, true)
	}
	if slices.Contains(plan.cache, "Mathlib") {
		plan.cache = slices.DeleteFunc(plan.cache, func(m string) bool { return strings.HasPrefix(m, "Mathlib.") })
	}
	sort.Strings(plan.cache)
	sort.Strings(plan.build)
	return plan
}
func (p *importPlan) notice() checkResult {
	r := checkResult{Status: "imports", Action: "prepare"}
	switch {
	case len(p.blocked) > 0:
		r.Action = ""
		r.Detail = strings.Join(p.blocked, ". ") + ". Check the dependency paths in this project."
	case len(p.repair) > 0:
		r.Action = "repair"
		r.Detail = "The local checkout of " + strings.Join(p.repair, ", ") + " has no usable revision matching the project lock. Repair keeps the old checkout in .lake and retrieves the pinned revision."
	case p.unlocked:
		r.Detail = "This project needs its first Lake dependency lock. Prepare imports to resolve its declared packages."
	case len(p.missing) > 0:
		r.Detail = fmt.Sprintf("Set up %d pinned packages for this project. MIRA reuses matching downloads and retrieves missing revisions.", len(p.missing))
	case len(p.cache) > 0:
		r.Detail = fmt.Sprintf("Compiled mathlib files are missing for %s. Prepare imports to download the matching cache.", p.cache[0])
	case len(p.build) > 0:
		r.Detail = "This file imports modules that still need compiling. Prepare imports checks for reusable files first."
	default:
		return checkResult{}
	}
	if p.wholeMathlib && r.Action != "" {
		r.Detail += " This file imports all of Mathlib, so the first download can be large."
	}
	return r
}
func safeCheckout(root, checkout string) error {
	// Automated replacement is restricted to Lake's generated directory, never a path dependency or a symlink.
	pkgdir := filepath.Dir(checkout)
	rel, err := filepath.Rel(filepath.Join(root, ".lake", "packages"), checkout)
	if err != nil || !filepath.IsLocal(rel) || filepath.Base(rel) != rel {
		return errors.New("This project uses a custom package directory. Prepare that checkout with Lake before checking.")
	}
	for _, d := range []string{filepath.Join(root, ".lake"), pkgdir, checkout} {
		i, e := os.Lstat(d)
		if e == nil && (i.Mode()&os.ModeSymlink != 0 || !i.IsDir()) {
			return errors.New("The package path points outside Lake's generated directories.")
		}
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			return e
		}
	}
	return nil
}
func jobGit(ctx context.Context, dir string, b *projectBuild, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(leanEnvironment(), "GIT_TERMINAL_PROMPT=0")
	quietChild(cmd)
	configureBuildCancel(cmd)
	cmd.Stdout = b
	cmd.Stderr = b
	cmd.WaitDelay = 3 * time.Second
	return cmd.Run()
}
func verifyCheckout(ctx context.Context, dir, rev string) bool {
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err != nil {
		return false
	}
	cmd := exec.CommandContext(ctx, "git", "--no-optional-locks", "-C", dir, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	cmd.Env = leanEnvironment()
	quietChild(cmd)
	configureBuildCancel(cmd)
	out, err := cmd.Output()
	return err == nil && strings.EqualFold(strings.TrimSpace(string(out)), rev)
}
func (b *projectBuild) setPhase(s string) { b.mu.Lock(); b.phase = s; b.mu.Unlock() }
func retrievePinned(ctx context.Context, root string, p importPackage, b *projectBuild, repair bool) error {
	if err := safeCheckout(root, p.checkout); err != nil {
		return err
	}
	u, err := url.Parse(p.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || !gitCommit.MatchString(p.Rev) {
		return fmt.Errorf("Prepare %s with Lake: this checkout requires its own Git transport or revision", p.Name)
	}
	if p.state == "repair" && !repair {
		return fmt.Errorf("Choose Repair dependency to preserve and replace %s", p.Name)
	}
	if err = os.MkdirAll(filepath.Dir(p.checkout), 0700); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(filepath.Dir(p.checkout), ".mira-fetch-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	b.setPhase("Preparing " + p.Name + " at " + p.Rev[:10])
	if err = jobGit(ctx, staging, b, "init", "--quiet"); err == nil {
		err = jobGit(ctx, staging, b, "remote", "add", "origin", p.URL)
	}
	if err != nil {
		return err
	}
	if b.store != "" {
		store, e := storePinned(ctx, b, p.dependencyPin)
		if e != nil {
			return fmt.Errorf("Preparing %s: %w", p.Name, e)
		}
		err = checkoutFromStore(ctx, b, staging, store, p.dependencyPin)
	} else if err = jobGit(ctx, staging, b, "fetch", "--depth=1", "--no-tags", "origin", p.Rev); err == nil {
		err = jobGit(ctx, staging, b, "checkout", "--quiet", "--detach", "FETCH_HEAD")
	}
	if err != nil {
		return fmt.Errorf("Checking out %s: %w", p.Name, err)
	}
	if !strings.EqualFold(checkoutHEAD(staging), p.Rev) {
		return errors.New("The downloaded Git revision did not match the project lock.")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = safeCheckout(root, p.checkout); err != nil {
		return err
	}
	var backup string
	if _, e := os.Lstat(p.checkout); e == nil {
		if checkoutHEAD(p.checkout) == p.Rev && verifyCheckout(ctx, p.checkout, p.Rev) {
			return nil
		}
		if !repair || p.state != "repair" {
			return errors.New("The local checkout changed during setup. Check again.")
		}
		saved, e := os.MkdirTemp(filepath.Join(root, ".lake"), "mira-repair-")
		if e != nil {
			return e
		}
		backup = filepath.Join(saved, p.Name)
		if e = os.Rename(p.checkout, backup); e != nil {
			return e
		}
		fmt.Fprintln(b, "Previous checkout saved at", backup)
	}
	if e := os.Rename(staging, p.checkout); e != nil {
		if backup != "" {
			if restore := os.Rename(backup, p.checkout); restore != nil {
				return fmt.Errorf("Install failed: %v. Previous copy: %s", e, backup)
			}
		}
		return e
	}
	return nil
}
func runFileImports(ctx context.Context, a *app, b *projectBuild, source, action string) (string, error) {
	root := b.root
	if e := os.MkdirAll(filepath.Join(root, ".lake"), 0700); e != nil {
		return "", e
	}
	lock := flock.New(filepath.Join(root, ".lake", "mira-imports.lock"))
	ok, e := lock.TryLock()
	if e != nil {
		return "", e
	}
	if !ok {
		return "", errors.New("Another MIЯA window is preparing this project.")
	}
	defer lock.Unlock()
	p := inspectImports(root, source, false)
	if p == nil {
		return "", errors.New("This project has no pinned packages to prepare.")
	}
	if p.unlocked {
		if e = b.run(ctx, "Resolving declared libraries", "--keep-toolchain", "update"); e != nil {
			return "", e
		}
		p = inspectImports(root, source, false)
		if p == nil || p.unlocked {
			return "", errors.New("Lake did not create a usable lock.")
		}
	}
	if len(p.blocked) > 0 {
		return "", errors.New(strings.Join(p.blocked, ". "))
	}
	if matchingMathlib(root) && a.draftDir != "" && len(p.repair) == 0 {
		if e = a.linkProjectBundle(ctx, root, true); e != nil {
			return "", e
		}
		p = inspectImports(root, source, false)
	}
	for _, pkg := range p.packages {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if action == "repair" && pkg.Type == "git" && pkg.state == "" && !verifyCheckout(ctx, pkg.checkout, pkg.Rev) {
			pkg.state = "repair"
		}
		if pkg.state != "" {
			if e = retrievePinned(ctx, root, pkg, b, action == "repair"); e != nil {
				return "", e
			}
		}
	}
	if e = ctx.Err(); e != nil {
		return "", e
	}
	b.setPhase("Reading imports for this file")
	p = inspectImports(root, source, true)
	if r := p.notice(); p.unlocked || len(p.missing)+len(p.blocked)+len(p.repair) > 0 {
		return "", errors.New(r.Detail)
	}
	if action == "build" {
		// Lake's own parser and target options account for native plugins and generated imports.
		// Use this route when the exact draft is saved; other drafts use their in-memory import list.
		if b.file != "" {
			raw := readSmall(b.file, 4<<20)
			if raw != nil && strings.TrimPrefix(strings.ReplaceAll(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\r", "\n"), "\uFEFF") == source {
				return "", b.run(ctx, "Building this file’s imports from source", "setup-file", b.file)
			}
		}
		targets := []string{}
		for _, n := range importNames(source) {
			family, _, _ := strings.Cut(n, ".")
			if slices.Contains([]string{"Init", "Lean", "Std", "Lake"}, family) {
				continue
			}
			if plainModule.MatchString(n) && !strings.Contains(n, "..") && !slices.Contains(targets, "+"+n+":olean") {
				targets = append(targets, "+"+n+":olean")
			}
		}
		if len(targets) == 0 {
			return "", nil
		}
		return "", b.run(ctx, "Building this file’s imports from source", append([]string{"build"}, targets...)...)
	}
	if b.store != "" && len(p.cache)+len(p.build) > 0 && isDirectory(sharedBuildDirectory(filepath.Dir(filepath.Dir(b.store)), root)) {
		targets := append(slices.Clone(p.cache), p.build...)
		restoreImports(ctx, b, targets)
		if err := ctx.Err(); err != nil {
			return "", err
		}
		updated := inspectImports(root, source, true)
		if updated == nil || updated.unlocked || len(updated.missing)+len(updated.repair)+len(updated.blocked) > 0 {
			return "", errors.New("The project dependencies changed while its imports were being prepared.")
		}
		if count := len(targets) - len(updated.cache) - len(updated.build); count > 0 {
			fmt.Fprintf(b, "Reused compiled imports from the local Lake cache (%d targets).\n", count)
		}
		p = updated
	}
	for i := 0; i < len(p.cache); {
		end := i
		chars := 0
		for end < len(p.cache) && chars+len(p.cache[end]) < 16000 {
			chars += len(p.cache[end]) + 1
			end++
		}
		if end == i {
			return "", errors.New("Import name exceeds the command limit.")
		}
		e = b.run(ctx, fmt.Sprintf("Fetching compiled mathlib imports (%d of %d)", end, len(p.cache)), append([]string{"exe", "cache", "get"}, p.cache[i:end]...)...)
		if e != nil {
			return "cacheFailed", e
		}
		i = end
	}
	p = inspectImports(root, source, true)
	if len(p.cache) > 0 {
		return "cacheFailed", fmt.Errorf("The cache has no compiled result for %s at this pin", p.cache[0])
	}
	if len(p.build) > 0 {
		return "sourceNeeded", nil
	}
	return "", nil
}

// A local probe never compiles missing targets or downloads release artifacts.
// An ordinary cache miss is handled by the existing download/build workflow.
func restoreImports(ctx context.Context, b *projectBuild, names []string) {
	b.setPhase("Checking the local cache for compiled imports")
	probe := &projectBuild{root: b.root}
	for len(names) > 0 && ctx.Err() == nil {
		args := []string{"--no-build", "--no-cache", "build"}
		size := 0
		for len(names) > 0 && size+len(names[0])+8 < 16000 {
			args = append(args, "+"+names[0]+":olean")
			size += len(names[0]) + 8
			names = names[1:]
		}
		if size == 0 {
			return
		}
		_ = probe.run(ctx, "", args...)
	}
}
func (a *app) fileSetup(r *http.Request) (any, error) {
	var q struct{ Doc, Source, Action, Job string }
	if err := decode(r, &q); err != nil {
		return nil, err
	}
	a.editMu.Lock()
	defer a.editMu.Unlock()
	a.mu.Lock()
	defer a.mu.Unlock()
	d := a.doc
	if d == nil || d.id != q.Doc {
		return nil, errors.New("The file changed.")
	}
	if r.URL.Path == "/api/imports/progress" {
		if a.imports == nil || a.imports.owner != q.Doc || a.imports.token != q.Job {
			return nil, errors.New("Setup was superseded.")
		}
		return a.imports.status(), nil
	}
	if !(a.trustedID == d.id || a.projectRoot != "" && a.trustedRoot == a.projectRoot) {
		return nil, errors.New("Trust this project before preparing its imports.")
	}
	path := d.path
	if d.variation != nil {
		path = d.variation.Path
	}
	root, ok := projectDir(path)
	if !ok || len(q.Source) > 4<<20 || !slices.Contains([]string{"prepare", "repair", "build"}, q.Action) {
		return nil, errors.New("Choose a file and a supported setup action.")
	}
	if a.builds[root].running() || a.mathlibBuild.running() || a.imports.running() {
		return nil, errors.New("A setup job is already running. Stop it before starting another.")
	}
	ctx, cancel := context.WithCancel(context.Background())
	b := &projectBuild{root: root, store: a.packageStore(), file: path, owner: d.id, token: randomID(), phase: "Preparing imports", cancel: cancel}
	a.imports = b
	a.clearWarm()
	a.closeVerso()
	if a.preview != nil {
		a.preview.close()
		a.preview = nil
	}
	go func() {
		defer cancel()
		outcome, e := runFileImports(ctx, a, b, q.Source, q.Action)
		b.mu.Lock()
		defer b.mu.Unlock()
		b.done = true
		b.outcome = outcome
		switch {
		case ctx.Err() != nil:
			b.phase = "Stopped"
			b.outcome = "stopped"
		case e != nil:
			b.phase = "Setup needs attention"
			b.log += "\n" + e.Error()
		case outcome == "sourceNeeded":
			b.phase = "Packages ready. Project imports still need compiling."
		default:
			b.success = true
			b.phase = "Imports ready"
		}
	}()
	return b.status(), nil
}

func (a *app) stopCheck(r *http.Request) (any, error) {
	var q struct {
		Doc      string
		Revision int64
	}
	if e := decode(r, &q); e != nil {
		return nil, e
	}
	a.editMu.Lock()
	defer a.editMu.Unlock()
	a.mu.Lock()
	if a.doc == nil || a.doc.id != q.Doc || q.Revision <= 0 || a.syncedRevision > q.Revision {
		a.mu.Unlock()
		return false, nil
	}
	a.stoppedThrough = max(a.stoppedThrough, q.Revision)
	p := a.preview
	a.preview = nil
	if a.imports != nil && a.imports.owner == q.Doc {
		a.imports.cancel()
	}
	if a.mathlibBuild != nil && a.mathlibBuildDoc == q.Doc {
		a.mathlibBuild.cancel()
	}
	a.mu.Unlock()
	p.close()
	return true, nil
}
