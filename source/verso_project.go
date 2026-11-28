package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
)

// The caller owns the returned handle. Resolve the public output under the
// project root so a link in .lake cannot publish an unrelated directory.
func builtVersoPage(project, sourcePath, module string) (*os.Root, string) {
	source, err := os.Stat(sourcePath)
	if err != nil {
		return nil, ""
	}
	base, err := os.OpenRoot(project)
	if err != nil {
		return nil, ""
	}
	defer base.Close()
	site, err := base.OpenRoot(filepath.Join(".lake", "build", "literate-html"))
	if err != nil {
		return nil, ""
	}
	updated := source.ModTime()
	var config struct {
		Landing string `toml:"landing_page"`
		Modules map[string]struct {
			URL string `toml:"url"`
		} `toml:"modules"`
	}
	f := filepath.Join(project, "literate.toml")
	if info, e := os.Stat(f); e == nil {
		if info.ModTime().After(updated) {
			updated = info.ModTime()
		}
		_ = toml.Unmarshal(readSmall(f, 2<<20), &config)
	}
	name := strings.ReplaceAll(module, ".", "/")
	if custom := config.Modules[module].URL; custom != "" {
		name = strings.Trim(custom, "/")
	}
	candidates := []string{name + "/index.html", module + ".html"}
	if config.Landing == module {
		candidates = append(candidates, "index.html")
	}
	for _, page := range candidates {
		if !fs.ValidPath(page) || strings.ContainsAny(page, "\\:") {
			continue
		}
		if st, e := fs.Stat(site.FS(), page); e == nil && st.Mode().IsRegular() && !st.ModTime().Before(updated) {
			return site, page
		}
	}
	site.Close()
	return nil, ""
}

func versoPackages(root string) map[string]string {
	lock := readDependencyManifest(filepath.Join(root, "lake-manifest.json"))
	dirs := make(map[string]string)
	for _, pin := range lock.Packages {
		if pin.Type == "path" {
			dirs[pin.Name] = rooted(root, pin.Dir)
		} else {
			dirs[pin.Name] = filepath.Join(packagesDirectory(root, lock), pin.Name, pin.SubDir)
		}
	}
	for _, pin := range readDependencyManifest(filepath.Join(root, ".lake", "package-overrides.json")).Packages {
		if pin.Type == "path" {
			dirs[pin.Name] = rooted(root, pin.Dir)
		}
	}
	return dirs
}
func modernVerso(root string) bool {
	dir := versoPackages(root)["verso"]
	return dir != "" && fileExists(filepath.Join(dir, "src", "verso-literate-html", "LiterateHtmlMain.lean"))
}

// This pair of upstream revisions needs two explicit Windows DLL exports.
// Build the tools in project-private copies, leaving the locked checkouts and
// their read-only shared build artifacts available to the editor.
func versoToolOverrides(ctx context.Context, root string, dirs map[string]string) ([]string, error) {
	if runtime.GOOS != "windows" || toolchainFor(root) != "leanprover/lean4:v4.36.0" {
		return nil, nil
	}
	lock := readDependencyManifest(filepath.Join(root, "lake-manifest.json"))
	revs := map[string]string{}
	for _, p := range lock.Packages {
		if p.Type == "git" && dirs[p.Name] == filepath.Join(packagesDirectory(root, lock), p.Name, p.SubDir) {
			revs[p.Name] = p.Rev
		}
	}
	if revs["MD4Lean"] != "31907cc18f48a95384f99cee5582c00fb39e0f67" || revs["verso"] != "6674cf83c82a2c260bf5827d44e58f26568f7cbe" {
		return nil, nil
	}
	cache := filepath.Join(root, ".lake", "mira-verso-6674cf83-31907cc1")
	config := filepath.Join(cache, "packages.json")
	if !fileExists(config) {
		stage, err := os.MkdirTemp(filepath.Dir(cache), "mira-verso-tools-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(stage)
		parser, err := fs.Sub(assets, "examples/MD4Lean")
		if err != nil {
			return nil, err
		}
		if err = os.CopyFS(filepath.Join(stage, "MD4Lean"), parser); err != nil {
			return nil, err
		}
		src := os.DirFS(dirs["verso"])
		err = fs.WalkDir(src, ".", func(path string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			out := filepath.Join(stage, "verso", filepath.FromSlash(path))
			if e.IsDir() {
				if e.Name() == ".lake" || e.Name() == ".git" {
					return fs.SkipDir
				}
				return os.MkdirAll(out, 0700)
			}
			if !e.Type().IsRegular() {
				return nil
			}
			in, err := src.Open(path)
			if err != nil {
				return err
			}
			defer in.Close()
			dest, err := os.Create(out)
			if err != nil {
				return err
			}
			_, err = io.Copy(dest, in)
			closeErr := dest.Close()
			if err != nil {
				return err
			}
			return closeErr
		})
		if err != nil {
			return nil, err
		}
		packages := []map[string]any{}
		for _, name := range []string{"MD4Lean", "verso"} {
			packages = append(packages, map[string]any{"type": "path", "name": name, "dir": filepath.Join(cache, name), "configFile": "lakefile.lean", "manifestFile": "lake-manifest.json", "inherited": name == "MD4Lean", "scope": ""})
		}
		body, err := json.Marshal(map[string]any{"version": "1.3.0", "packages": packages})
		if err != nil {
			return nil, err
		}
		if err = os.WriteFile(filepath.Join(stage, "packages.json"), body, 0600); err != nil {
			return nil, err
		}
		if err = os.Rename(stage, cache); err != nil && !fileExists(config) {
			return nil, err
		}
	}
	dirs["MD4Lean"] = filepath.Join(cache, "MD4Lean")
	dirs["verso"] = filepath.Join(cache, "verso")
	return []string{"--packages=" + config}, nil
}

// renderModernModule invokes Verso's module extractor and HTML renderer on a
// one-entry module map. Its output never depends on another chapter's JSON.
func renderModernModule(ctx context.Context, b *projectBuild, module, src, target, temp, output string) error {
	dirs := versoPackages(b.root)
	override, err := versoToolOverrides(ctx, b.root, dirs)
	if err != nil {
		return err
	}
	binDir := filepath.Join(dirs["verso"], ".lake", "build", "bin")
	if len(override) == 0 || !fileExists(filepath.Join(binDir, "verso-literate.exe")) || !fileExists(filepath.Join(binDir, "verso-literate-html.exe")) {
		if err = b.run(ctx, "Preparing Verso's preview tools", append(override, "build", "verso-literate", "verso-literate-html")...); err != nil {
			return err
		}
	}
	setup, err := toolCommand(ctx, b.root, "lake", append(override, "env")...)
	if err != nil {
		return err
	}
	setup.Stderr = b
	raw, err := setup.Output()
	if err != nil {
		return err
	}
	env := setup.Environ()
	paths := []string{}
	sourcePath := src
	for _, line := range strings.Split(string(raw), "\n") {
		key, v, ok := strings.Cut(strings.TrimSuffix(line, "\r"), "=")
		if !ok {
			continue
		}
		switch strings.ToUpper(key) {
		case "PATH":
			paths = append(paths, v)
			continue
		case "LEAN_SRC_PATH":
			sourcePath = src + string(os.PathListSeparator) + v
			continue
		case "LEAN_SYSROOT":
			paths = append([]string{filepath.Join(v, "bin")}, paths...)
		case "LEAN_PATH", "ELAN_TOOLCHAIN", "LD_LIBRARY_PATH", "DYLD_LIBRARY_PATH":
		default:
			continue
		}
		env = append(env, key+"="+v)
	}
	if runtime.GOOS == "windows" {
		var libs []string
		for _, dir := range dirs {
			libs = append(libs, filepath.Join(dir, ".lake", "build", "lib"))
		}
		slices.Sort(libs)
		paths = append(libs, paths...)
	}
	paths = append(paths, os.Getenv("PATH"))
	env = append(env, "LEAN_SRC_PATH="+sourcePath, "PATH="+strings.Join(paths, string(os.PathListSeparator)))
	run := func(phase, name string, args ...string) error {
		b.mu.Lock()
		b.phase = phase
		b.mu.Unlock()
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		cmd := exec.CommandContext(ctx, filepath.Join(binDir, name), args...)
		cmd.Dir = b.root
		cmd.Env = env
		cmd.Stdout = b
		cmd.Stderr = b
		configureBuildCancel(cmd)
		cmd.WaitDelay = 3 * time.Second
		return cmd.Run()
	}
	args := []string{module, target}
	moduleSetup := modulePath(filepath.Join(b.root, ".lake", "build", "ir"), module, ".setup.json")
	if f, e := os.Open(moduleSetup); e == nil {
		var setup struct{ Options map[string]any }
		if json.NewDecoder(f).Decode(&setup) == nil {
			if b.file != "" && slices.Equal(importNames(string(readSmall(b.file, 4<<20))), importNames(string(readSmall(modulePath(src, module, ".lean"), 4<<20)))) {
				args = append(args, "--setup", moduleSetup)
			}
			for k, v := range setup.Options {
				args = append(args, "-D"+k+"="+fmt.Sprint(v))
			}
		}
		f.Close()
	}
	if err = run("Rendering "+module, "verso-literate", args...); err != nil {
		return err
	}
	mapping := filepath.Join(temp, "module-map.tsv")
	if err = os.WriteFile(mapping, []byte(module+"\t"+target+"\t"+src+"\n"), 0600); err != nil {
		return err
	}
	args = []string{output, mapping}
	var settings map[string]any
	if toml.Unmarshal(readSmall(filepath.Join(b.root, "literate.toml"), 2<<20), &settings) == nil && len(settings) > 0 {
		for _, k := range []string{"targets", "exclude", "order_children", "order"} {
			delete(settings, k)
		}
		settings["landing_page"] = module
		cfg, e := toml.Marshal(settings)
		if e != nil {
			return e
		}
		path := filepath.Join(temp, "literate.toml")
		if e = os.WriteFile(path, cfg, 0600); e != nil {
			return e
		}
		args = append(args, path)
	}
	return run("Opening "+module, "verso-literate-html", args...)
}
