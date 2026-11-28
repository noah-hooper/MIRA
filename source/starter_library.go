package main

import (
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Verso matches the local Lean 4.36 analysis project's lock. CSLib matches
// the recorded 4.36 build in the offline Reservoir catalog.
const starterPackages = `
[[require]]
name = "verso"
git = "https://github.com/leanprover/verso"
rev = "6674cf83c82a2c260bf5827d44e58f26568f7cbe"

[[require]]
name = "cslib"
git = "https://github.com/leanprover/cslib"
rev = "e60b7760d6300ca790bc6a9adf6ded47f5773953"

[[require]]
name = "MD4Lean"
path = ".mira-deps/MD4Lean"
`

const starterImports = `import Mathlib
import Cli
import Illuminate
import Plausible
import MD4Lean
import SubVerso.Highlighting
import LeanSearchClient
import ImportGraph
import ProofWidgets
import Aesop
import Qq
import Batteries
import Cslib
import Verso

set_option doc.verso true

/-- Adding zero preserves a natural number. -/
theorem add_zero_example (n : Nat) : n + 0 = n := by
  simp

#eval (List.range 5).sum
`

func (a *app) starterLibrary(r *http.Request) (any, error) {
	var q struct{ Doc string }
	if err := decode(r, &q); err != nil {
		return nil, err
	}
	current, err := a.document(q.Doc)
	if err != nil {
		return nil, err
	}
	root, err := a.ensureStarterLibrary()
	if err != nil {
		return nil, err
	}
	return a.openFolder(root, current)
}

func (a *app) ensureStarterLibrary() (string, error) {
	root := filepath.Join(filepath.Dir(a.draftDir), "Examples", "Proof library "+workedProof.Version)
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	parser, err := fs.Sub(assets, "examples/MD4Lean")
	if err != nil {
		return "", err
	}
	target := filepath.Join(root, ".mira-deps", "MD4Lean")
	err = fs.WalkDir(parser, ".", func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		location := filepath.Join(target, filepath.FromSlash(path))
		if entry.IsDir() {
			return os.MkdirAll(location, 0700)
		}
		data, err := fs.ReadFile(parser, path)
		if err != nil {
			return err
		}
		return createMissing(location, string(data))
	})
	if err != nil {
		return "", err
	}

	guide, err := assets.ReadFile("examples/MiraGuide.lean")
	if err != nil {
		return "", err
	}
	files := []struct{ name, content string }{
		{"MiraGuide.lean", string(guide)},
		{"lean-toolchain", "leanprover/lean4:v" + workedProof.Version + "\n"},
		{"lakefile.toml", starterConfig + mathlibRequirement + starterPackages + starterGuideTarget + guideRenderOptions},
		{"LibraryImports.lean", starterImports},
	}
	for _, file := range files {
		if err := createMissing(filepath.Join(root, file.name), file.content); err != nil {
			return "", err
		}
	}
	return root, nil
}

const starterConfig = "name = \"mira_library\"\nversion = \"0.1.0\"\ndefaultTargets = [\"LibraryImports\"]\n\n[[lean_lib]]\nname = \"LibraryImports\"\n"

const starterGuideTarget = "\n[[lean_lib]]\nname = \"MiraGuide\"\n"
const guideRenderOptions = "[lean_lib.leanOptions]\nweak.verso.code.warnLineLength = 0\n"

// Update only MIRA's own unmodified starter target. Existing Lean files and
// user-customized Lake configurations are left intact.
func (a *app) configureStarterGuide(root string) error {
	if root == "" || filepath.Clean(root) != filepath.Join(filepath.Dir(a.draftDir), "Examples", "Proof library "+workedProof.Version) {
		return nil
	}
	path := filepath.Join(root, "lakefile.toml")
	raw := readSmall(path, 1<<18)
	old := starterConfig + mathlibRequirement + starterPackages + starterGuideTarget
	if strings.ReplaceAll(string(raw), "\r\n", "\n") != old {
		return nil
	}
	return replaceTextFile(path, raw, append(append([]byte(nil), raw...), []byte(guideRenderOptions)...))
}
