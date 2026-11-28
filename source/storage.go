package main

import (
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

func miraProfile(config string) string {
	if previous := filepath.Join(config, "ProofLens"); isDirectory(previous) {
		return previous
	}
	return filepath.Join(config, "MIRA")
}

func sharedBuildDirectory(profile, root string) string {
	if dir, ok := os.LookupEnv("LAKE_CACHE_DIR"); ok {
		if dir == "" {
			return ""
		}
		return rooted(root, dir)
	}
	version := toolchainFor(root)
	if version == "" {
		version = "default"
	}
	label := repoLabelChars.ReplaceAllString(version, "-")
	if len(label) > 45 {
		label = label[:45]
	}
	return filepath.Join(profile, "Libraries", "Builds", label+"-"+digestSource(version)[:8])
}

type packageLocation struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Path   string `json:"path"`
	Exists bool   `json:"exists"`
}

func (a *app) packageLocations() []packageLocation {
	a.mu.RLock()
	root, doc := a.projectRoot, a.doc
	a.mu.RUnlock()
	if doc != nil && !doc.originalSample {
		if folder, lake := projectDir(doc.path); lake {
			root = folder
		}
	}
	var locations []packageLocation
	add := func(id, label, path string) {
		if path != "" {
			locations = append(locations, packageLocation{id, label, path, isDirectory(path)})
		}
	}
	if root != "" && configFile(root) != "" {
		m := readDependencyManifest(filepath.Join(root, "lake-manifest.json"))
		add("project", "Active project", root)
		add("packages", "Project package checkouts", packagesDirectory(root, m))
		add("build", "Project build", filepath.Join(root, ".lake", "build"))
		add("artifacts", "Shared Lean build cache", sharedBuildDirectory(filepath.Dir(a.draftDir), root))
	}
	add("shared", "Shared Git package cache", a.packageStore())
	add("mathlib", "Bundled Mathlib "+workedProof.Version, a.libraryRoot())
	cache := os.Getenv("MATHLIB_CACHE_DIR")
	if cache == "" {
		if xdg := os.Getenv("XDG_CACHE_HOME"); xdg != "" {
			cache = filepath.Join(xdg, "mathlib")
		} else {
			home := os.Getenv("HOME")
			if runtime.GOOS == "windows" {
				home = os.Getenv("HOMEDRIVE") + os.Getenv("HOMEPATH")
			}
			cache = filepath.Join(home, ".cache", "mathlib")
		}
	}
	if !filepath.IsAbs(cache) && root != "" {
		cache = filepath.Join(root, cache)
	}
	add("archives", "Downloaded Mathlib build archives", cache)
	return locations
}

func (a *app) storageRequest(r *http.Request) (any, error) {
	locations := a.packageLocations()
	if r.URL.Path == "/api/storage/locations" {
		return locations, nil
	}
	var q struct{ ID string }
	if err := decode(r, &q); err != nil {
		return nil, err
	}
	for _, loc := range locations {
		if loc.ID != q.ID || !loc.Exists {
			continue
		}
		program := "xdg-open"
		switch runtime.GOOS {
		case "darwin":
			program = "open"
		case "windows":
			program = "explorer.exe"
		}
		cmd := exec.Command(program, loc.Path)
		if err := cmd.Start(); err != nil {
			return nil, err
		}
		go cmd.Wait()
		return true, nil
	}
	return nil, errors.New("This folder is not available on disk.")
}
