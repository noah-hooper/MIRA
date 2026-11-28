package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gofrs/flock"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func visibleProjectPath(root, rel string) (string, error) {
	full, err := projectPath(root, rel)
	if err != nil {
		return "", err
	}
	if rel == "." || filepath.Join(root, filepath.FromSlash(rel)) != full {
		return "", errors.New("Choose an item in the project tree.")
	}
	for _, part := range strings.Split(rel, "/") {
		if part == "" || strings.HasPrefix(part, ".") || part == "build" || part == "lake-packages" || part == "node_modules" {
			return "", errors.New("Choose a project source item.")
		}
	}
	return full, nil
}
func revealProjectItem(path string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("explorer.exe", "/select,", path)
	case "darwin":
		cmd = exec.Command("open", "-R", path)
	default:
		cmd = exec.Command("xdg-open", filepath.Dir(path))
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
func (a *app) projectFileAction(r *http.Request) (any, error) {
	var q struct{ Doc, Path, Name, Action string }
	if err := decode(r, &q); err != nil {
		return nil, err
	}
	a.editMu.Lock()
	defer a.editMu.Unlock()
	d, err := a.document(q.Doc)
	if err != nil {
		return nil, err
	}
	full, err := visibleProjectPath(d.workspace, q.Path)
	if err != nil {
		return nil, err
	}
	switch q.Action {
	case "path":
		return map[string]string{"path": full}, nil
	case "reveal":
		return nil, revealProjectItem(full)
	case "rename":
	default:
		return nil, errors.New("Unknown file action.")
	}
	if !strings.HasSuffix(q.Path, ".lean") || !strings.HasSuffix(q.Name, ".lean") || !filepath.IsLocal(q.Name) || filepath.Base(q.Name) != q.Name || strings.HasPrefix(q.Name, ".") || strings.ContainsAny(q.Name, "/\\:*?\"<>|") || len(q.Name) > 240 {
		return nil, errors.New("Enter a Lean filename ending in .lean.")
	}
	from, err := loadDocument(full, false)
	if err != nil {
		return nil, err
	}
	a.restoreBaseline(from)
	dest := filepath.Join(filepath.Dir(full), q.Name)
	if dest == full {
		return d.public(), nil
	}
	if _, e := os.Lstat(dest); e == nil {
		return nil, errors.New("That filename already exists.")
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	next := newDocument(dest, from.text, from.original, false)
	next.workspace = d.workspace
	bookPath := notebookPath(d.workspace)
	lock := flock.New(bookPath + ".lock")
	ok, err := lock.TryLock()
	if err != nil || !ok {
		return nil, errors.New("The project notebook is busy. Try renaming the file again.")
	}
	defer lock.Unlock()
	book, _, err := loadNotebook(bookPath)
	if err != nil {
		return nil, err
	}
	updated := false
	rel, _ := filepath.Rel(d.workspace, dest)
	for i := range book.Entries {
		for j := range book.Entries[i].Lemmas {
			link := &book.Entries[i].Lemmas[j]
			if link.Path == q.Path {
				link.Path = filepath.ToSlash(rel)
				updated = true
			}
		}
	}
	var bookData []byte
	if updated {
		bookData, err = json.MarshalIndent(book, "", "  ")
		if err != nil {
			return nil, err
		}
	}
	// Stage history at the destination before moving the source.
	pairs := [][2]string{{a.baselinePath(from), a.baselinePath(next)}, {a.draftFile(from), a.draftFile(next)}}
	for _, pair := range pairs {
		if _, err := os.Lstat(pair[1]); err == nil {
			return nil, errors.New("The new filename already has saved edit history. Choose a different name.")
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	var created []string
	rollback := func() {
		for _, p := range created {
			_ = os.Remove(p)
		}
	}
	for _, pair := range pairs {
		data, err := os.ReadFile(pair[0])
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			rollback()
			return nil, err
		}
		f, err := os.OpenFile(pair[1], os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			rollback()
			return nil, err
		}
		created = append(created, pair[1])
		_, err = f.Write(data)
		closeErr := f.Close()
		if err != nil || closeErr != nil {
			rollback()
			return nil, errors.Join(err, closeErr)
		}
	}
	if err := moveSourceFile(full, dest); err != nil {
		rollback()
		return nil, err
	}
	if updated {
		if err := atomicPrivate(bookPath, bookData); err != nil {
			if moveErr := moveSourceFile(dest, full); moveErr != nil {
				return nil, errors.Join(err, moveErr)
			}
			rollback()
			return nil, err
		}
	}
	for _, pair := range pairs {
		_ = os.Remove(pair[0])
	}
	out, err := a.replaceDocumentLocked(d, next)
	if err != nil {
		return nil, err
	}
	oldKey := fmt.Sprintf("%x", sha256.Sum256([]byte(full)))
	a.mu.Lock()
	delete(a.tabs, oldKey)
	a.takeWarm(oldKey, d.workspace).close()
	a.mu.Unlock()
	return out, nil
}
