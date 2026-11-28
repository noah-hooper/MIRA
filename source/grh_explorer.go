package main

import (
	"archive/zip"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

//go:embed offline/grh-explorer-files.zip
var grhExplorerFiles []byte

var explorerArchive = sync.OnceValues(func() (*zip.Reader, error) {
	return zip.NewReader(bytes.NewReader(grhExplorerFiles), int64(len(grhExplorerFiles)))
})

func explorerEdition(name string) *shortEdition {
	switch name {
	case "grh":
		return readableEdition
	case "grh-compact":
		return compactEdition
	default:
		return nil
	}
}

func (a *app) explorerWork(ed *shortEdition) string {
	return filepath.Join(filepath.Dir(a.draftDir), "ProofSources", "grh-"+shortGRHRev[:12], ed.directory)
}

func (a *app) workEdition(root string) *shortEdition {
	for _, ed := range []*shortEdition{compactEdition, readableEdition} {
		if filepath.Clean(root) == a.explorerWork(ed) {
			return ed
		}
	}
	return nil
}

// The project is published atomically after its source and Lake configuration
// have both been written. Returning to the editor preserves the working copy.
func (a *app) prepareExplorerWork(ctx context.Context, ed *shortEdition) (string, error) {
	root := a.explorerWork(ed)
	if fi, err := os.Stat(root); err == nil && fi.IsDir() {
		return root, nil
	}
	parent := filepath.Dir(root)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return "", err
	}
	stage, err := os.MkdirTemp(parent, ".edition-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	write := func(z *zip.Reader, prefix string) error {
		for _, entry := range z.File {
			name, ok := strings.CutPrefix(entry.Name, prefix)
			if !ok || entry.FileInfo().IsDir() {
				continue
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if !fs.ValidPath(name) || !filepath.IsLocal(filepath.FromSlash(name)) || !entry.Mode().IsRegular() {
				return errors.New("Invalid bundled project file.")
			}
			path := filepath.Join(stage, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				return err
			}
			body, err := fs.ReadFile(z, entry.Name)
			if err != nil {
				return err
			}
			if err := os.WriteFile(path, body, 0600); err != nil {
				return err
			}
		}
		return nil
	}
	sources, err := ed.sources()
	if err != nil {
		return "", err
	}
	if err = write(sources, ed.directory+"/"); err != nil {
		return "", err
	}
	extra, err := explorerArchive()
	if err != nil {
		return "", err
	}
	if err = write(extra, "project/"+ed.directory+"/"); err != nil {
		return "", err
	}
	if err = publishDirectory(stage, root); err != nil {
		if fi, e := os.Stat(root); e != nil || !fi.IsDir() {
			return "", err
		}
	}
	return root, nil
}

func (a *app) explorerRequest(r *http.Request) (any, error) {
	var q struct{ Doc, Edition, File string }
	if err := decode(r, &q); err != nil {
		return nil, err
	}
	d, err := a.document(q.Doc)
	if err != nil {
		return nil, err
	}
	ed := explorerEdition(q.Edition)
	if ed == nil {
		return nil, errors.New("Choose a bundled GRH edition.")
	}
	if !fs.ValidPath(q.File) || !strings.HasPrefix(q.File, "src/") || !strings.HasSuffix(q.File, ".lean") {
		return nil, errors.New("Choose a Lean file in the selected edition.")
	}
	text, err := readableText(ed.directory + "/" + q.File)
	if err != nil {
		return nil, err
	}
	if r.URL.Path == "/api/grh/editor" {
		root, err := a.prepareExplorerWork(r.Context(), ed)
		if err != nil {
			return nil, err
		}
		path, err := projectPath(root, q.File)
		if err != nil {
			return nil, err
		}
		next, err := loadDocument(path, false)
		if err != nil {
			return nil, err
		}
		next.workspace = root
		return a.replaceDocument(d, next)
	}
	z, err := explorerArchive()
	if err != nil {
		return nil, err
	}
	// Look up locations by file path, which also ties them to the source text.
	file, err := z.Open(ed.slug + "/" + strings.TrimSuffix(q.File, ".lean") + ".json")
	if err != nil {
		return nil, err
	}
	defer file.Close()
	body, err := io.ReadAll(file)
	if err != nil {
		return nil, err
	}
	return map[string]any{"source": text, "symbols": json.RawMessage(body)}, nil
}
