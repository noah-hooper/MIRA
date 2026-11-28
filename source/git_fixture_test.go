package main

import (
	"io/fs"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// Git objects and Lake artifacts can be read-only on Windows. Restore write access
// inside this test's own temporary directory before testing removes it.
func testWorkDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if runtime.GOOS == "windows" {
		t.Cleanup(func() {
			_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
				if err == nil && entry.Type().IsRegular() {
					if err := os.Chmod(path, 0600); err != nil && !os.IsNotExist(err) {
						t.Errorf("prepare test file for cleanup: %v", err)
					}
				}
				return nil
			})
		})
	}
	return dir
}

func configureFixtureRemote(t *testing.T, remote, url string) {
	t.Helper()
	config := filepath.Join(testWorkDir(t), "gitconfig")
	mapURL := func(from, to string) {
		fixtureGit(t, remote, "config", "--file", config, "--add", "url."+to+".insteadOf", from)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	if runtime.GOOS != "windows" {
		mapURL(url, fileURI(remote))
		t.Setenv("GIT_ALLOW_PROTOCOL", "file")
		return
	}

	// Git for Windows runs its file transport in an MSYS shell. Use native
	// Git over loopback so the same fixture also runs in restricted desktops.
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Dir(remote)
	server := httptest.NewServer(&cgi.Handler{
		Path: git, Args: []string{"http-backend"}, Dir: base,
		Env:        []string{"GIT_PROJECT_ROOT=" + base, "GIT_HTTP_EXPORT_ALL=1"},
		InheritEnv: []string{"SystemRoot", "TEMP", "TMP"},
	})
	t.Cleanup(server.Close)
	mapURL(url, server.URL+"/"+filepath.Base(remote)+"/.git")
	mapURL(fileURI(base)+"/", server.URL+"/")
	t.Setenv("GIT_ALLOW_PROTOCOL", "http")
}
