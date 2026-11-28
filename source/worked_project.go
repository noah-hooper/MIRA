package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func createMissing(path, content string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err = f.WriteString(content); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	return f.Close()
}

// The worked excerpt keeps its own module context. The Lake target prepares
// just its import, while the published source and user edits stay separate.
func (a *app) prepareWorked(r *http.Request) (any, error) {
	var p struct {
		Doc   string
		Trust bool
	}
	if e := decode(r, &p); e != nil {
		return nil, e
	}
	d, e := a.document(p.Doc)
	if e != nil {
		return nil, e
	}
	if !p.Trust || !d.originalSample {
		return nil, errors.New("Choose the worked example and trust its mathlib project to prepare it.")
	}
	root := filepath.Join(filepath.Dir(a.draftDir), "examples", "mathlib-"+workedProof.Version)
	if e = os.MkdirAll(root, 0700); e != nil {
		return nil, e
	}
	module := "MiraExample"
	if strings.Contains(string(readSmall(filepath.Join(root, "lakefile.toml"), 16384)), "ProofLensExample") {
		module = "ProofLensExample"
	}
	contents := map[string]string{"lean-toolchain": "leanprover/lean4:v" + workedProof.Version + "\n",
		"lakefile.toml":  fmt.Sprintf("name = \"mira_example\"\nversion = \"0.1.0\"\ndefaultTargets = [%q]\n\n[[lean_lib]]\nname = %q\n\n[[require]]\nname = \"mathlib\"\ngit = \"https://github.com/leanprover-community/mathlib4.git\"\nrev = %q\n", module, module, workedProof.Commit),
		module + ".lean": "import Mathlib.Analysis.InnerProductSpace.Defs\n"}
	for n, text := range contents {
		if e = createMissing(filepath.Join(root, n), text); e != nil {
			return nil, e
		}
	}
	a.mu.Lock()
	if a.doc != d {
		a.mu.Unlock()
		return nil, errors.New("The open file changed.")
	}
	a.mathlib = root
	a.projectRoot = root
	a.mu.Unlock()
	return a.prepare(d, root, true, "", "", "")
}
