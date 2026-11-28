package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func pinnedFixture(t *testing.T) (string, dependencyPin) {
	t.Helper()
	remote := testWorkDir(t)
	fixtureGit(t, remote, "init", "-q")
	fixtureFile(t, filepath.Join(remote, "Lib.lean"), "def value := 1\n")
	fixtureFile(t, filepath.Join(remote, "lakefile.toml"), "name = \"small\"\n[[lean_lib]]\nname = \"Lib\"\n")
	fixtureGit(t, remote, "add", ".")
	fixtureGit(t, remote, "-c", "user.name=Test", "-c", "user.email=tests@example.invalid", "commit", "-qm", "original")
	url := "https://example.invalid/owner/small.git"
	configureFixtureRemote(t, remote, url)
	return remote, dependencyPin{Name: "small", Type: "git", Rev: fixtureGit(t, remote, "rev-parse", "HEAD"), URL: url}
}

func packageProject(t *testing.T, root string, pin dependencyPin) string {
	t.Helper()
	lock, _ := json.Marshal(dependencyManifest{PackagesDir: ".lake/packages", Packages: []dependencyPin{pin}})
	fixtureFile(t, filepath.Join(root, "lake-manifest.json"), string(lock))
	fixtureFile(t, filepath.Join(root, "lakefile.toml"), "name = \"Example\"\n")
	fixtureFile(t, filepath.Join(root, "Proof.lean"), "import Lib\n")
	return filepath.Join(root, ".lake", "packages", pin.Name)
}

func TestPinnedPackagesSharedBetweenProjects(t *testing.T) {
	remote, pin := pinnedFixture(t)
	a := &app{draftDir: filepath.Join(testWorkDir(t), "drafts")}
	var jobs [2]*projectBuild
	var locations [2]string
	for i := range jobs {
		root := testWorkDir(t)
		locations[i] = packageProject(t, root, pin)
		jobs[i] = &projectBuild{root: root, store: a.packageStore()}
	}
	var wg sync.WaitGroup
	for _, job := range jobs {
		wg.Go(func() {
			if err := prepareLockedSources(t.Context(), job, dependencyPin{}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if t.Failed() {
		return
	}
	events := jobs[0].packageLog + jobs[1].packageLog
	if strings.Count(events, "Downloaded small") != 1 || strings.Count(events, "Reused small") != 1 {
		t.Fatalf("concurrent projects: %s", events)
	}
	for _, loc := range locations {
		if !verifyCheckout(t.Context(), loc, pin.Rev) || fixtureGit(t, loc, "config", "--get", "remote.origin.url") != pin.URL {
			t.Fatal("project checkout or remote does not match", loc)
		}
	}
	if err := os.Rename(remote, filepath.Join(testWorkDir(t), "offline")); err != nil {
		t.Fatal(err)
	}
	fixtureFile(t, filepath.Join(locations[0], "Lib.lean"), "-- local edits")
	root := testWorkDir(t)
	dest := packageProject(t, root, pin)
	job := &projectBuild{root: root, store: a.packageStore()}
	if _, err := runFileImports(t.Context(), a, job, "import Lib", "prepare"); err != nil {
		t.Fatal("offline file setup", err, job.log)
	}
	if !strings.Contains(job.packageLog, "Reused small") || string(readSmall(filepath.Join(dest, "Lib.lean"), 200)) != "def value := 1\n" {
		t.Fatal("file setup did not use the clean, locked revision")
	}
	for _, different := range []dependencyPin{
		{Name: pin.Name, Rev: strings.Repeat("9", 40), URL: pin.URL, Type: "git"},
		{Name: pin.Name, Rev: pin.Rev, URL: "https://other.invalid/owner/small.git", Type: "git"},
	} {
		root := testWorkDir(t)
		dest := packageProject(t, root, different)
		b := &projectBuild{root: root, store: a.packageStore()}
		if err := prepareLockedSources(t.Context(), b, dependencyPin{}); err == nil || isDirectory(dest) {
			t.Fatal("substituted an incompatible cached source", different)
		}
	}
}

func TestSeedFromEarlierCatalogDownload(t *testing.T) {
	remote, pin := pinnedFixture(t)
	profile := testWorkDir(t)
	a := &app{draftDir: filepath.Join(profile, "drafts")}
	oldRoot := filepath.Join(profile, "ProofSources", "catalogrevision", "FLT")
	oldPkg := packageProject(t, oldRoot, pin)
	p := importPackage{dependencyPin: pin, checkout: oldPkg, state: "missing"}
	if err := retrievePinned(t.Context(), oldRoot, p, &projectBuild{root: oldRoot}, false); err != nil {
		t.Fatal(err)
	}
	fixtureFile(t, filepath.Join(oldPkg, "Lib.lean"), "-- private local change\n")
	if err := os.Rename(remote, filepath.Join(testWorkDir(t), "offline")); err != nil {
		t.Fatal(err)
	}
	root := testWorkDir(t)
	dest := packageProject(t, root, pin)
	job := &projectBuild{root: root, store: a.packageStore()}
	if err := prepareLockedSources(t.Context(), job, dependencyPin{}); err != nil {
		t.Fatal(err, job.log)
	}
	if !strings.Contains(job.packageLog, oldPkg) || string(readSmall(filepath.Join(dest, "Lib.lean"), 80)) != "def value := 1\n" {
		t.Fatal("failed to adopt a previous download", job.packageLog)
	}
	a.projectRoot = root
	paths := map[string]string{}
	for _, row := range a.packageLocations() {
		paths[row.ID] = row.Path
	}
	if paths["packages"] != filepath.Dir(dest) || paths["shared"] != a.packageStore() || paths["project"] != root {
		t.Fatal(paths)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := storePinned(ctx, job, pin); err == nil {
		t.Fatal("cancelled cache operation succeeded")
	}
}

func TestSharedCompiledImportsAcrossWorkspaces(t *testing.T) {
	if _, err := leanTool("lake"); err != nil {
		t.Skip("requires Lake")
	}
	t.Setenv("LAKE_CACHE_DIR", testWorkDir(t))
	t.Setenv("LAKE_ARTIFACT_CACHE", "true")
	t.Setenv("LAKE_RESTORE_ARTIFACTS", "true")
	a := &app{draftDir: filepath.Join(testWorkDir(t), "drafts")}
	for i, value := range []string{"17", "17", "18"} {
		root := testWorkDir(t)
		dep := filepath.Join(root, "dep")
		fixtureFile(t, filepath.Join(root, "lakefile.toml"), "name = \"demo\"\n[[require]]\nname = \"mathlib\"\npath = \"dep\"\n")
		fixtureFile(t, filepath.Join(dep, "lakefile.toml"), "name = \"mathlib\"\n[[lean_lib]]\nname = \"Mathlib\"\n")
		fixtureFile(t, filepath.Join(dep, "Mathlib", "Only.lean"), "def cacheValue : Nat := "+value+"\n")
		b := &projectBuild{root: root, store: a.packageStore()}
		if err := b.run(t.Context(), "", "update"); err != nil {
			t.Fatal(err, b.log)
		}
		if i == 0 {
			if err := b.run(t.Context(), "", "build", "+Mathlib.Only:olean"); err != nil {
				t.Fatal(err, b.log)
			}
			continue
		}
		mode, err := runFileImports(t.Context(), a, b, "import Mathlib.Only", "prepare")
		if i == 1 && (err != nil || mode != "" || !objectExists(dep, "Mathlib.Only") || !strings.Contains(b.log, "Reused compiled imports")) {
			t.Fatal("matching artifact not restored", mode, err, b.log)
		}
		// There is no download command in this fixture. A changed source must
		// reach the normal cache-miss path rather than using the old artifact.
		if i == 2 && (err == nil || mode != "cacheFailed" || objectExists(dep, "Mathlib.Only")) {
			t.Fatal("incompatible artifact accepted", mode, err, b.log)
		}
	}
}

func TestLakeAcceptsReusedPinnedGitCheckoutOffline(t *testing.T) {
	if _, err := leanTool("lake"); err != nil {
		t.Skip("requires Lake")
	}
	t.Setenv("LAKE_CACHE_DIR", testWorkDir(t))
	t.Setenv("LAKE_NO_CACHE", "true")
	remote, pin := pinnedFixture(t)
	a := &app{draftDir: filepath.Join(testWorkDir(t), "drafts")}
	first, second := testWorkDir(t), testWorkDir(t)
	toml := "name = \"example\"\n[[require]]\nname = \"small\"\ngit = \"" + pin.URL + "\"\nrev = \"" + pin.Rev + "\"\n[[lean_lib]]\nname = \"Proof\"\n"
	proof := "import Lib\ntheorem checked : value = 1 := rfl\n"
	for _, dir := range []string{first, second} {
		fixtureFile(t, filepath.Join(dir, "lakefile.toml"), toml)
		fixtureFile(t, filepath.Join(dir, "Proof.lean"), proof)
	}
	b := &projectBuild{root: first}
	if err := b.run(t.Context(), "", "update"); err != nil {
		t.Fatal(err, b.log)
	}
	if err := b.run(t.Context(), "", "build", "+Proof:olean"); err != nil {
		t.Fatal(err, b.log)
	}
	a.rememberPackageProject(first)
	lock := readSmall(filepath.Join(first, "lake-manifest.json"), 1<<20)
	fixtureFile(t, filepath.Join(second, "lake-manifest.json"), string(lock))
	if err := os.Rename(remote, filepath.Join(testWorkDir(t), "offline")); err != nil {
		t.Fatal(err)
	}
	b = &projectBuild{root: second, file: filepath.Join(second, "Proof.lean"), store: a.packageStore()}
	mode, err := runFileImports(t.Context(), a, b, proof, "prepare")
	if err != nil || mode != "" || !strings.Contains(b.packageLog, "Reused small") {
		t.Fatal(mode, err, b.log, b.packageLog)
	}
	if err := b.run(t.Context(), "", "env", "lean", "Proof.lean"); err != nil {
		t.Fatal(err, b.log)
	}
	if got := readSmall(filepath.Join(second, "lake-manifest.json"), 1<<20); string(got) != string(lock) {
		t.Fatal("Lake lock changed after offline reuse")
	}
}
