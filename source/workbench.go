package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Tabs refer only to sources already opened through the picker or a project.
type openedSource struct {
	variation       *variationOrigin
	path, root      string
	sample, virtual bool
}

func isDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func (a *app) rememberTab(d *document) {
	if a.tabs == nil {
		a.tabs = make(map[string]openedSource)
	}
	d.tabKey = fmt.Sprintf("%x", sha256.Sum256([]byte(d.path)))
	a.tabs[d.tabKey] = openedSource{path: d.path, root: d.workspace, sample: d.originalSample, virtual: d.virtual, variation: d.variation}
}

func (a *app) reopenTab(r *http.Request) (any, error) {
	var in struct{ Doc, Key string }
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	current, err := a.document(in.Doc)
	if err != nil {
		return nil, err
	}
	a.mu.RLock()
	ref, ok := a.tabs[in.Key]
	a.mu.RUnlock()
	if !ok {
		return nil, errors.New("Open the file from the project to restore this tab.")
	}
	if v := ref.variation; v != nil {
		d := newDocument(ref.path, v.Source, v.Source, false)
		d.workspace, d.virtual, d.variation = ref.root, true, v
		d.name = "Variation · " + strings.TrimSuffix(v.Name, ".lean")
		return a.replaceDocument(current, d)
	}
	if ref.virtual {
		if _, err := os.Lstat(ref.path); errors.Is(err, os.ErrNotExist) {
			d := newDocument(ref.path, "", "", false)
			d.workspace, d.virtual = ref.root, true
			return a.replaceDocument(current, d)
		}
	}
	if ref.root != "" {
		if _, ok := relativeTo(ref.root, ref.path); !ok {
			return nil, errors.New("This file is no longer in the project.")
		}
	}
	d, err := loadDocument(ref.path, ref.sample)
	if err != nil {
		return nil, err
	}
	d.workspace = ref.root
	return a.replaceDocument(current, d)
}

type appearance struct {
	VersoDock         string            `json:"versoDock,omitempty"`
	VersoRight        int               `json:"versoRight,omitempty"`
	VersoBottom       int               `json:"versoBottom,omitempty"`
	LibraryIntroduced bool              `json:"libraryIntroduced,omitempty"`
	Shortcuts         map[string]string `json:"shortcuts,omitempty"`
	Suggestions       bool              `json:"suggestions"`
	Palette           string            `json:"palette"`
	FontSize          int               `json:"fontSize"`
	Left              int               `json:"left"`
	Right             int               `json:"right"`
	Provider          string            `json:"provider"`
	Dock              string            `json:"dock"`
	Bottom            int               `json:"bottom"`
	FilesOpen         bool              `json:"filesOpen"`
}

func defaultAppearance() appearance {
	return appearance{Suggestions: true, Palette: "light", FontSize: 15, Left: 224, Right: 360, Provider: "plan", Dock: "bottom", Bottom: 252}
}

func (v appearance) valid() bool {
	palette := v.Palette == "light" || v.Palette == "dark"
	provider := v.Provider == "plan" || v.Provider == "local" || v.Provider == "gemini"
	return (v.VersoDock == "" || v.VersoDock == "right" || v.VersoDock == "bottom") && v.VersoRight >= 0 && v.VersoRight <= 2400 && v.VersoBottom >= 0 && v.VersoBottom <= 2400 && palette && provider && (v.Dock == "bottom" || v.Dock == "right") &&
		v.Bottom >= 125 && v.Bottom <= 2400 && v.FontSize >= 11 && v.FontSize <= 28 &&
		v.Left >= 144 && v.Left <= 1600 && v.Right >= 220 && v.Right <= 2400
}

func (a *app) appearance(r *http.Request) (any, error) {
	a.appearanceMu.Lock()
	defer a.appearanceMu.Unlock()
	path := filepath.Join(filepath.Dir(a.draftDir), "appearance.json")
	if r.URL.Path == "/api/settings/save" {
		v := defaultAppearance()
		if err := decode(r, &v); err != nil || !v.valid() {
			return nil, errors.New("Choose a supported editor setting.")
		}
		b, err := json.Marshal(v)
		if err == nil {
			err = atomicPrivate(path, b)
		}
		return v, err
	}
	// Older profiles only contain the palette, font, sidebar widths, and provider.
	v := defaultAppearance()
	if json.Unmarshal(readSmall(path, 8192), &v) == nil {
		legacy := v.Palette
		oldProvider := v.Provider
		if oldProvider == "guide" {
			v.Provider = "local"
		}
		switch legacy {
		case "paper":
			v.Palette = "light"
		case "graphite", "ocean":
			v.Palette = "dark"
		case "system":
			v.Palette = "light"
			if r.URL.Query().Get("theme") == "dark" {
				v.Palette = "dark"
			}
		}
		if v.valid() {
			if legacy != v.Palette || oldProvider != v.Provider {
				b, err := json.Marshal(v)
				if err == nil {
					_ = atomicPrivate(path, b)
				}
			}
			return v, nil
		}
	}
	return defaultAppearance(), nil
}

func (a *app) parkEditor(r *http.Request) (any, error) {
	var in struct{ Doc string }
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	a.editMu.Lock()
	defer a.editMu.Unlock()
	a.mu.Lock()
	if a.doc == nil || a.doc.id != in.Doc {
		a.mu.Unlock()
		return nil, errors.New("The active tab changed.")
	}
	if a.imports != nil && a.imports.owner == in.Doc {
		a.imports.cancel()
	}
	preview := a.preview
	a.terminal.stop()
	a.terminal = nil
	a.closeVerso()
	a.preview = nil
	a.syncedRevision = 0
	a.mu.Unlock()
	preview.close()
	return true, nil
}
