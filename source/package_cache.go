package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/gofrs/flock"
)

// The store contains Git objects. Each project keeps an independent checkout,
// its own remote and its own Lake build products.
func (a *app) packageStore() string {
	if a.draftDir == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(a.draftDir), "Libraries", "Packages")
}

func packagesDirectory(root string, m dependencyManifest) string {
	if m.PackagesDir == "" {
		return filepath.Join(root, ".lake", "packages")
	}
	return rooted(root, filepath.FromSlash(m.PackagesDir))
}

var repoLabelChars = regexp.MustCompile("[^A-Za-z0-9_-]+")

func repositoryKey(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return ""
	}
	u.Host = strings.ToLower(u.Host)
	u.Path = strings.TrimSuffix(strings.TrimRight(u.Path, "/"), ".git")
	if u.Host == "github.com" {
		u.Path = strings.ToLower(u.Path)
	}
	return u.String()
}

func cachedPackage(store string, pin dependencyPin) string {
	key := repositoryKey(pin.URL)
	if store == "" || key == "" || !gitCommit.MatchString(pin.Rev) {
		return ""
	}
	u, _ := url.Parse(key)
	label := repoLabelChars.ReplaceAllString(filepath.Base(u.Path), "-")
	if len(label) > 30 {
		label = label[:30]
	}
	return filepath.Join(store, label+"-"+digestSource(key)[:12], strings.ToLower(pin.Rev))
}

// Keep references to user-opened projects. For upgrades, also consult existing
// catalog working copies, which older MIRA releases already kept on disk.
func (a *app) rememberPackageProject(root string) {
	store := a.packageStore()
	if store == "" || root == "" || configFile(root) == "" {
		return
	}
	index := filepath.Join(filepath.Dir(store), "ProjectIndex")
	f := filepath.Join(index, digestSource(root))
	if !fileExists(f) && os.MkdirAll(index, 0700) == nil {
		_ = atomicPrivate(f, []byte(root))
	}
}

func previousPackageRoots(store string) []string {
	libraries := filepath.Dir(store)
	profile := filepath.Dir(libraries)
	seen := map[string]bool{}
	var roots []string
	add := func(root string) {
		if filepath.IsAbs(root) && !seen[root] {
			seen[root] = true
			roots = append(roots, root)
		}
	}
	index := filepath.Join(libraries, "ProjectIndex")
	files, _ := os.ReadDir(index)
	for _, f := range files {
		add(string(readSmall(filepath.Join(index, f.Name()), 64<<10)))
	}
	for _, parts := range [][]string{{"ProofSources", "*", "*"}, {"ProofProjects", "*", "*", "*"}} {
		// Glob only inside the profile; user-supplied profile names may contain '[', so
		// use os.DirFS for the glob's fixed root.
		matches, _ := fs.Glob(os.DirFS(profile), strings.Join(parts, "/")+"/lake-manifest.json")
		for _, path := range matches {
			add(filepath.Dir(filepath.Join(profile, filepath.FromSlash(path))))
		}
	}
	return roots
}

func existingPackage(ctx context.Context, store string, want dependencyPin) string {
	key := repositoryKey(want.URL)
	for _, root := range previousPackageRoots(store) {
		m := readDependencyManifest(filepath.Join(root, "lake-manifest.json"))
		for _, pin := range m.Packages {
			if pin.Type != "git" || repositoryKey(pin.URL) != key || !filepath.IsLocal(pin.Name) || filepath.Base(pin.Name) != pin.Name {
				continue
			}
			dir := filepath.Join(packagesDirectory(root, m), pin.Name)
			if !isDirectory(filepath.Join(dir, ".git")) && !fileExists(filepath.Join(dir, ".git")) {
				continue
			}
			origin, err := gitOutput(ctx, dir, "config", "--local", "--get", "remote.origin.url")
			if err != nil || repositoryKey(strings.TrimSpace(string(origin))) != key {
				continue
			}
			// Only the requested committed tree is fetched, including from a dirty
			// checkout. The source project's working files and builds are never copied.
			if _, err := gitOutput(ctx, dir, "--no-replace-objects", "cat-file", "-e", want.Rev+"^{commit}"); err == nil {
				return dir
			}
		}
	}
	return ""
}

func storePinned(ctx context.Context, b *projectBuild, pin dependencyPin) (string, error) {
	dest := cachedPackage(b.store, pin)
	parent := filepath.Dir(dest)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return "", err
	}
	lock := flock.New(dest + ".lock")
	locked, err := lock.TryLockContext(ctx, 100*time.Millisecond)
	if err != nil {
		return "", err
	}
	if !locked {
		return "", errors.New("could not lock the shared package cache")
	}
	defer lock.Unlock()
	if isDirectory(dest) {
		rev, e := gitOutput(ctx, dest, "rev-parse", "--verify", "HEAD^{commit}")
		if e == nil && strings.EqualFold(strings.TrimSpace(string(rev)), pin.Rev) {
			b.packageEvent("Reused", pin.Name, dest)
			return dest, nil
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
	}
	stage, err := os.MkdirTemp(parent, ".fetch-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	if err = jobGit(ctx, stage, b, "init", "--quiet", "--bare"); err != nil {
		return "", err
	}
	ref := "refs/heads/pinned"
	fetch := func(remote string) error {
		return jobGit(ctx, stage, b, "--no-replace-objects", "-c", "fetch.unpackLimit=1", "fetch", "--no-tags", "--no-recurse-submodules", "--depth=1", remote, pin.Rev+":"+ref)
	}
	donor := existingPackage(ctx, b.store, pin)
	fromDisk := donor != "" && fetch(fileURI(donor)) == nil
	if !fromDisk {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		b.setPhase("Downloading " + pin.Name + " at " + pin.Rev[:10])
		if err := fetch(pin.URL); err != nil {
			return "", err
		}
	}
	if err = jobGit(ctx, stage, b, "symbolic-ref", "HEAD", ref); err != nil {
		return "", err
	}
	rev, err := gitOutput(ctx, stage, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil || !strings.EqualFold(strings.TrimSpace(string(rev)), pin.Rev) {
		return "", fmt.Errorf("could not verify the stored revision for %s", pin.Name)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// Only replace a damaged cache entry after a verified replacement exists.
	var old string
	if isDirectory(dest) {
		old = stage + ".previous"
		if err = os.Rename(dest, old); err != nil {
			return "", err
		}
	}
	if err = os.Rename(stage, dest); err != nil {
		if old != "" {
			err = errors.Join(err, os.Rename(old, dest))
		}
		return "", err
	}
	if old != "" {
		_ = os.RemoveAll(old)
	}
	if fromDisk {
		b.packageEvent("Reused", pin.Name, donor)
	} else {
		b.packageEvent("Downloaded", pin.Name, dest)
	}
	return dest, nil
}

// Link only immutable Git objects. Ordinary project files, refs, the index,
// configuration and shallow boundaries stay independent on Windows and Unix.
func copyGitFile(src, dest string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

func checkoutFromStore(ctx context.Context, b *projectBuild, stage, store string, pin dependencyPin) error {
	objects := filepath.Join(store, "objects")
	target := filepath.Join(stage, ".git", "objects")
	err := filepath.WalkDir(objects, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || ctx.Err() != nil {
			return errors.Join(err, ctx.Err())
		}
		rel, err := filepath.Rel(objects, path)
		if err != nil {
			return err
		}
		dest := filepath.Join(target, rel)
		if entry.IsDir() {
			if rel == "info" {
				return filepath.SkipDir
			}
			return os.MkdirAll(dest, 0700)
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("unexpected entry in cached Git objects: %s", rel)
		}
		if os.Link(path, dest) == nil {
			return nil
		}
		return copyGitFile(path, dest)
	})
	if err != nil {
		return err
	}
	shallow := filepath.Join(store, "shallow")
	if fileExists(shallow) {
		if err := copyGitFile(shallow, filepath.Join(stage, ".git", "shallow")); err != nil {
			return err
		}
	}
	return jobGit(ctx, stage, b, "checkout", "--quiet", "--detach", pin.Rev)
}

// Let Lake resolve unlocked packages and custom transports as usual. Materialize
// the standard pinned Git entries before Lake attempts to clone them itself.
func prepareLockedSources(ctx context.Context, b *projectBuild, added dependencyPin) error {
	m := readDependencyManifest(filepath.Join(b.root, "lake-manifest.json"))
	dir := packagesDirectory(b.root, m)
	if dir != filepath.Join(b.root, ".lake", "packages") {
		return nil
	}
	if err := os.MkdirAll(filepath.Join(b.root, ".lake"), 0700); err != nil {
		return err
	}
	lock := flock.New(filepath.Join(b.root, ".lake", "mira-imports.lock"))
	if ok, err := lock.TryLockContext(ctx, 100*time.Millisecond); err != nil {
		return err
	} else if !ok {
		return errors.New("could not lock the project's packages")
	}
	defer lock.Unlock()
	overridden := map[string]bool{}
	for _, p := range readDependencyManifest(filepath.Join(b.root, ".lake", "package-overrides.json")).Packages {
		overridden[p.Name] = true
	}
	for _, p := range append(m.Packages, added) {
		if p.Type != "git" || !filepath.IsLocal(p.Name) || filepath.Base(p.Name) != p.Name || overridden[p.Name] || cachedPackage(b.store, p) == "" {
			continue
		}
		path := filepath.Join(dir, p.Name)
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err := retrievePinned(ctx, b.root, importPackage{dependencyPin: p, checkout: path, state: "missing"}, b, false); err != nil {
			return err
		}
	}
	return nil
}
