package main

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

func xdgDownloadPath(config, home string) string {
	for _, line := range strings.Split(config, "\n") {
		value, ok := strings.CutPrefix(strings.TrimSpace(line), "XDG_DOWNLOAD_DIR=")
		if !ok {
			continue
		}
		value, err := strconv.Unquote(strings.TrimSpace(value))
		if err != nil {
			continue
		}
		if value == "$HOME" || strings.HasPrefix(value, "$HOME/") {
			value = home + value[len("$HOME"):]
		} else if value == "\u0024{HOME}" || strings.HasPrefix(value, "\u0024{HOME}/") {
			value = home + value[len("\u0024{HOME}"):]
		}
		if filepath.IsAbs(value) {
			return filepath.Clean(value)
		}
	}
	return ""
}

func downloadStem(input string) string {
	var name strings.Builder
	for _, r := range input {
		if (unicode.IsLetter(r) || unicode.IsNumber(r) || strings.ContainsRune(" -_.", r)) && name.Len() < 112 {
			name.WriteRune(r)
		}
	}
	s := strings.Trim(name.String(), " .")
	if s == "" {
		return "Proof"
	}
	if !filepath.IsLocal(s + ".pdf") {
		return "Proof-" + s
	}
	return s
}

func writeDownload(dir, stem, ext string, b []byte) (string, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", fmt.Errorf("Could not open your Downloads folder: %w", err)
	}
	for i := 0; i < 10000; i++ {
		suffix := ""
		if i != 0 {
			suffix = fmt.Sprintf(" (%d)", i)
		}
		name := stem + suffix + "." + ext
		path := filepath.Join(dir, name)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("Could not save to Downloads: %w", err)
		}
		_, err = f.Write(b)
		closeErr := f.Close()
		if err = errors.Join(err, closeErr); err != nil {
			_ = os.Remove(path)
			return "", fmt.Errorf("Could not finish this download: %w", err)
		}
		return name, nil
	}
	return "", errors.New("Too many downloads already use that name.")
}

func saveProofDownload(r *http.Request) (any, error) {
	var q struct {
		Source, Format string
		Content        []byte
	}
	if err := decode(r, &q); err != nil {
		return nil, err
	}
	if len(q.Content) == 0 || len(q.Content) > 12<<20 {
		return nil, errors.New("The proof download is empty or exceeds 12 MiB.")
	}
	switch q.Format {
	case "tex":
		if !utf8.Valid(q.Content) || !bytes.Contains(q.Content, []byte("\\begin{document}")) {
			return nil, errors.New("The LaTeX document is incomplete.")
		}
	case "pdf":
		if !bytes.HasPrefix(q.Content, []byte("%PDF-")) || !bytes.HasSuffix(bytes.TrimSpace(q.Content), []byte("%%EOF")) {
			return nil, errors.New("The PDF is incomplete.")
		}
	default:
		return nil, errors.New("Choose LaTeX or PDF.")
	}
	dir, err := systemDownloads()
	if err != nil {
		return nil, errors.New("Could not locate your Downloads folder.")
	}
	name, err := writeDownload(dir, downloadStem(q.Source), q.Format, q.Content)
	if err != nil {
		return nil, err
	}
	return map[string]string{"name": name}, nil
}
