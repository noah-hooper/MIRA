package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gofrs/flock"
)

// Only these flat, content-addressed stores contain disposable reader data.
// Installed indexes, working copies, original sources and user records live elsewhere.
const readingCacheLimit int64 = 256 << 20

var cacheDigest = regexp.MustCompile("^[a-f0-9]{64}$")

type readingCache struct {
	root  string
	limit int64
}

func (a *app) readingCache() readingCache { return readingCache{a.repoDir(), readingCacheLimit} }
func cacheFilename(bucket, key string) bool {
	switch bucket {
	case "sources":
		return cacheDigest.MatchString(key)
	case "trees":
		return strings.HasSuffix(key, ".json") && cacheDigest.MatchString(strings.TrimSuffix(key, ".json"))
	}
	return false
}
func regularDirectory(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0
}
func (c readingCache) get(bucket, key string, maxBytes int64) []byte {
	dir := filepath.Join(c.root, bucket)
	if !cacheFilename(bucket, key) || !regularDirectory(c.root) || !regularDirectory(dir) {
		return nil
	}
	path := filepath.Join(dir, key)
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	data := readSmall(path, maxBytes)
	if data != nil {
		now := time.Now()
		_ = os.Chtimes(path, now, now)
	}
	return data
}

type readingEntry struct {
	path    string
	size    int64
	touched time.Time
}

func (c readingCache) scan() ([]readingEntry, int64, error) {
	var entries []readingEntry
	var size int64
	for _, bucket := range []string{"sources", "trees"} {
		dir := filepath.Join(c.root, bucket)
		if !regularDirectory(dir) {
			continue
		}
		files, err := os.ReadDir(dir)
		if err != nil {
			return nil, 0, err
		}
		for _, file := range files {
			if !cacheFilename(bucket, file.Name()) || !file.Type().IsRegular() {
				continue
			}
			info, err := file.Info()
			if err != nil {
				return nil, 0, err
			}
			size += info.Size()
			entries = append(entries, readingEntry{filepath.Join(dir, file.Name()), info.Size(), info.ModTime()})
		}
	}
	return entries, size, nil
}
func (c readingCache) locked(ctx context.Context, fn func() error) error {
	if err := os.MkdirAll(c.root, 0700); err != nil {
		return err
	}
	if !regularDirectory(c.root) {
		return errors.New("Reading cache folder is unavailable.")
	}
	lock := flock.New(filepath.Join(c.root, "reading-cache.lock"))
	ok, err := lock.TryLockContext(ctx, 20*time.Millisecond)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("Reading cache is busy.")
	}
	defer lock.Unlock()
	return fn()
}
func (c readingCache) meter() string { return filepath.Join(c.root, "reading-cache.bytes") }
func (c readingCache) setSize(n int64) error {
	return atomicPrivate(c.meter(), []byte(strconv.FormatInt(n, 10)))
}

// Scan on migration, explicit inspection, and reaching the limit. Reserving
// bytes before writing keeps a crashed writer from undercounting the cache.
func (c readingCache) prune(target int64, clear bool) (int64, error) {
	entries, size, err := c.scan()
	if err != nil {
		return 0, err
	}
	if clear || size > target {
		sort.Slice(entries, func(i, j int) bool { return entries[i].touched.Before(entries[j].touched) })
		for _, entry := range entries {
			if !clear && size <= target {
				break
			}
			if err = os.Remove(entry.path); err != nil && !os.IsNotExist(err) {
				return size, err
			}
			size -= entry.size
		}
	}
	return size, c.setSize(size)
}
func (c readingCache) put(ctx context.Context, bucket, key string, data []byte) error {
	n := int64(len(data))
	if !cacheFilename(bucket, key) || n > c.limit {
		return nil
	}
	return c.locked(ctx, func() error {
		dir := filepath.Join(c.root, bucket)
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		if !regularDirectory(dir) {
			return errors.New("Invalid cache directory.")
		}
		path := filepath.Join(dir, key)
		counter := readSmall(c.meter(), 32)
		size, err := strconv.ParseInt(string(counter), 10, 64)
		if err != nil || size < 0 || size > c.limit-n {
			size, err = c.prune(min(c.limit-n, c.limit*7/8), false)
			if err != nil {
				return err
			}
		}
		var oldSize int64
		if info, err := os.Lstat(path); err == nil {
			if !info.Mode().IsRegular() {
				return errors.New("Invalid reading cache entry.")
			}
			oldSize = info.Size()
		} else if !os.IsNotExist(err) {
			return err
		}
		if err = c.setSize(size + max(0, n-oldSize)); err != nil {
			return err
		}
		if err = atomicPrivate(path, data); err != nil {
			return err
		}
		if n < oldSize {
			return c.setSize(max(0, size-oldSize+n))
		}
		return nil
	})
}
func (c readingCache) usage(ctx context.Context, clear bool) (int64, error) {
	var size int64
	err := c.locked(ctx, func() error { var err error; size, err = c.prune(c.limit, clear); return err })
	return size, err
}
func (a *app) readingStorage(r *http.Request) (any, error) {
	var q struct{ Action string }
	if err := decode(r, &q); err != nil {
		return nil, err
	}
	if q.Action != "usage" && q.Action != "clear" && q.Action != "projects" {
		return nil, errors.New("Unknown storage action.")
	}
	if q.Action == "projects" {
		return a.managedProjectSizes(r.Context())
	}
	size, err := a.readingCache().usage(r.Context(), q.Action == "clear")
	return map[string]int64{"bytes": size, "limit": readingCacheLimit}, err
}
func (a *app) managedProjectSizes(ctx context.Context) (map[string]int64, error) {
	sizes := map[string]int64{"sources": 0, "builds": 0, "packages": 0}
	profile := filepath.Dir(a.draftDir)
	for _, dir := range []string{"ProofSources", "CatalogSources", "ProofProjects", filepath.Join("Libraries", "Builds"), filepath.Join("Libraries", "Packages")} {
		root := filepath.Join(profile, dir)
		if !regularDirectory(root) {
			continue
		}
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				if os.IsNotExist(err) {
					return nil
				}
				return err
			}
			if d.IsDir() || !d.Type().IsRegular() {
				return nil
			}
			info, err := d.Info()
			if os.IsNotExist(err) {
				return nil
			}
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			kind := "sources"
			if dir == filepath.Join("Libraries", "Packages") {
				kind = "packages"
			}
			if dir == filepath.Join("Libraries", "Builds") || strings.Contains("/"+filepath.ToSlash(rel)+"/", "/.lake/") {
				kind = "builds"
			}
			sizes[kind] += info.Size()
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("Could not measure project storage: %w", err)
		}
	}
	return sizes, nil
}
