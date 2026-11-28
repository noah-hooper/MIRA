package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"unicode/utf16"
)

type recordedLine struct {
	Line          int
	Before, After goal
}
type moduleRecording struct {
	Format, File, Module, Toolchain, ManifestSHA256, SourceSHA256, Source string
	Repository, BaseRevision                                              string
	States                                                                []recordedLine
}

func readerHash(s string) string {
 h := sha256.Sum256([]byte(s))
 return hex.EncodeToString(h[:])
}
func (a *app) captureReader(ctx context.Context, d *document, q readerQuery) (*moduleRecording, error) {
	// Never launch a Lean process to record a file. Sample the already checked
	// document and discard the result if its language-server version changes.
	live, e := a.checked(q.Preview)
	if e != nil {
		return nil, e
	}
	if live.lean == nil || live.text != q.Source {
		return nil, errors.New("Check this exact file in the editor before recording it.")
	}
	root := d.workspace
	if root == "" {
		root = filepath.Dir(d.path)
	}
	name, _ := moduleFor(d.path, sourceRoots(root))
	file, _ := filepath.Rel(root, d.path)
	pack := moduleRecording{Format: "mira-infoview/1", File: filepath.ToSlash(file), Module: name, Toolchain: toolchainFor(root), Source: live.text, SourceSHA256: readerHash(live.text), States: []recordedLine{}}
	if b := readSmall(filepath.Join(root, "lake-manifest.json"), 4<<20); b != nil {
		pack.ManifestSHA256 = readerHash(string(b))
	}
	origin, ok := a.sourceOrigin(d.path)
	if !ok {
		origin, _ = gitOrigin(ctx, d.path)
	}
	pack.Repository = origin.Repository
	pack.BaseRevision = origin.Revision
	savedBytes := len(live.text)
	for i, line := range live.lines {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if _, e = a.checked(q.Preview); e != nil {
			return nil, e
		}
		trimmed := strings.TrimLeft(line, " \t")
		if trimmed == "" || strings.HasPrefix(trimmed, "--") {
			continue
		}
		b, e := live.lean.goalAt(ctx, position{i, len(line) - len(trimmed)})
		if e != nil {
			return nil, e
		}
		after, e := live.lean.goalAt(ctx, position{i, len(utf16.Encode([]rune(line)))})
		if e != nil {
			return nil, e
		}
		if b.Kind == "none" && after.Kind == "none" {
			continue
		}
		savedBytes += len(b.Text) + len(after.Text)
		if savedBytes > 12<<20 {
			return nil, errors.New("This module exceeds the 12 MiB recording limit.")
		}
		pack.States = append(pack.States, recordedLine{i + 1, b, after})
	}
	if _, e = a.checked(q.Preview); e != nil {
		return nil, e
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if len(pack.States) == 0 {
		return nil, errors.New("Lean reported no goals to record for this file.")
	}
	return &pack, nil
}
func (a *app) recordReader(ctx context.Context, d *document, q readerQuery) (any, error) {
	pack, e := a.captureReader(ctx, d, q)
	if e != nil {
		return nil, e
	}
	raw, e := json.Marshal(pack)
	if e != nil {
		return nil, e
	}
	if len(raw) > 16<<20 {
		return nil, errors.New("The recording exceeds 16 MiB.")
	}
	dir, e := systemDownloads()
	if e != nil {
		return nil, e
	}
	saved, e := writeDownload(dir, downloadStem(pack.Module), "mira-proof.json", raw)
	return map[string]any{"file": saved, "lines": len(pack.States)}, e
}
