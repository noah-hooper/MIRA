package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/ncruces/zenity"
)

func newSource(path, content string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("%s already exists. Choose a different name.", filepath.Base(path))
	}
	if err != nil {
		return err
	}
	_, err = f.WriteString(content)
	closeErr := f.Close()
	if err = errors.Join(err, closeErr); err != nil {
		_ = os.Remove(path)
	}
	return err
}

func validProjectName(name string) bool {
	if name == "" || len([]rune(name)) > 100 || name == "." || name == ".." || strings.HasSuffix(name, ".") || strings.ContainsAny(name, `/\:*?"<>|`) || strings.IndexFunc(name, unicode.IsControl) != -1 || !filepath.IsLocal(name) {
		return false
	}
	// These device names cannot be used as directories on Windows, even with an extension.
	stem, _, _ := strings.Cut(strings.ToUpper(name), ".")
	switch stem {
	case "CON", "NUL", "PRN", "AUX":
		return false
	}
	return !(len(stem) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) && stem[3] >= '1' && stem[3] <= '9')
}

func makeProject(parent, name string) (string, error) {
	if !validProjectName(name) {
		return "", errors.New("Enter a project name without path separators or reserved filename characters.")
	}
	root := filepath.Join(parent, name)
	if err := os.Mkdir(root, 0755); err != nil {
		if errors.Is(err, os.ErrExist) {
			return "", fmt.Errorf("%s already exists in that folder. Choose another name or location.", name)
		}
		return "", err
	}
	parts := strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	pkg := strings.Join(parts, "_")
	if pkg == "" {
		pkg = "proofs"
	}
	config := fmt.Sprintf("name = %q\nversion = \"0.1.0\"\ndefaultTargets = [\"Proofs\"]\n\n[[lean_lib]]\nname = \"Proofs\"\n", pkg)
	files := []struct{ name, text string }{
		{"lean-toolchain", "leanprover/lean4:v" + workedProof.Version + "\n"},
		{"lakefile.toml", config + mathlibRequirement},
		{"lake-manifest.json", manifestNamed(pkg)},
		{"Proofs.lean", "example (n : Nat) : n + 0 = n := by\n  rfl\n"},
	}
	for i, file := range files {
		if err := newSource(filepath.Join(root, file.name), file.text); err != nil {
			for _, made := range files[:i] {
				_ = os.Remove(filepath.Join(root, made.name))
			}
			_ = os.Remove(root)
			return "", err
		}
	}
	return filepath.Join(root, "Proofs.lean"), nil
}

func (a *app) createRequest(r *http.Request) (any, error) {
	var in struct{ Doc, Name, Source string }
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	current, err := a.document(in.Doc)
	if err != nil {
		return nil, err
	}
	project := r.URL.Path == "/api/new/project"
	variation := r.URL.Path == "/api/variation/save"
	if variation && (current.variation == nil || len(in.Source) > 4<<20) {
		return nil, errors.New("Open a variation to save its source.")
	}
	var path string
	if project {
		in.Name = strings.TrimSpace(in.Name)
		if !validProjectName(in.Name) {
			return nil, errors.New("Enter a project name without path separators or reserved filename characters.")
		}
		path, err = zenity.SelectFile(zenity.Directory(), zenity.Title("Choose the parent folder for "+in.Name), zenity.OKLabel("Create project here"))
	} else {
		dir := current.workspace
		if current.starter || current.originalSample {
			dir, _ = os.UserHomeDir()
		} else if dir == "" {
			dir = filepath.Dir(current.path)
		}
		name, title := "Untitled.lean", "New Lean file"
		if variation {
			dir = filepath.Dir(current.variation.Path)
			name = strings.TrimSuffix(current.variation.Name, ".lean") + "Variation.lean"
			title = "Save variation as a new file"
		}
		path, err = zenity.SelectFileSave(zenity.Title(title), zenity.Filename(filepath.Join(dir, name)), zenity.FileFilters{{Name: "Lean source", Patterns: []string{"*.lean"}}}, zenity.OKLabel("Create file"))
	}
	if errors.Is(err, zenity.ErrCanceled) {
		return map[string]bool{"cancelled": true}, nil
	}
	if err != nil {
		return nil, err
	}
	if _, err = a.document(in.Doc); err != nil {
		return nil, err
	}
	if project {
		path, err = makeProject(path, in.Name)
	} else {
		if filepath.Ext(path) == "" {
			path += ".lean"
		}
		if !strings.EqualFold(filepath.Ext(path), ".lean") {
			return nil, errors.New("Use the .lean extension for a Lean source file.")
		}
		content := ""
		if variation {
			content = in.Source
			if current.variation.Sample {
				content = workedProof.Prefix + content + workedProof.Suffix
			}
		}
		err = newSource(path, content)
	}
	if err != nil {
		return nil, err
	}
	d, err := loadDocument(path, false)
	if err != nil {
		return nil, err
	}
	if project {
		d.workspace = filepath.Dir(path)
		if err = a.linkProjectBundle(r.Context(), d.workspace, false); err != nil {
			return nil, err
		}
	} else if _, inside := relativeTo(current.workspace, path); inside {
		d.workspace = current.workspace
	}
	return a.replaceDocument(current, d)
}
