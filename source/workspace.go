package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ncruces/zenity"
)

var workedProof = func() (p struct {
	Source, Prefix, Suffix, Commit, Path, Version string
	FirstLine                                     int
}) {
	b, err := assets.ReadFile("web/proof.json")
	if err != nil {
		panic(err)
	}
	if err = json.Unmarshal(b, &p); err != nil || p.Source == "" {
		panic("Missing worked proof")
	}
	return
}()

func validatedProject(dir string) (string, error) {
	dir, err := filepath.Abs(dir)
	if err == nil {
		for _, name := range []string{"lakefile.lean", "lakefile.toml"} {
			if st, e := os.Stat(filepath.Join(dir, name)); e == nil && st.Mode().IsRegular() {
				return dir, nil
			}
		}
	}
	return "", errors.New("Choose the root of a prepared Lake project containing mathlib. It should contain lakefile.lean or lakefile.toml.")
}

func (a *app) checked(id string) (*document, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if id == "" || a.preview == nil || a.preview.id != id {
		return nil, errors.New("Check this version again to inspect its live Lean states.")
	}
	return a.preview, nil
}

func (a *app) checkDraft(ctx context.Context, id, source string, trust bool) (checkResult, error) {
	d, res, err := a.syncDraft(ctx, id, source, trust, 0)
	if d == nil || err != nil {
		return res, err
	}
	return a.diagnostics(ctx, d)
}

type draft struct {
	HasAssistantHistory    bool            `json:"hasAssistantHistory,omitempty"`
	AwaitingAssistantCheck bool            `json:"awaitingAssistantCheck,omitempty"`
	Source                 string          `json:"source"`
	Editor                 json.RawMessage `json:"editor,omitempty"`
}

func (a *app) draftFile(d *document) string {
	key := d.path
	if d.originalSample {
		key = "mathlib:" + workedProof.Commit
	}
	return filepath.Join(a.draftDir, fmt.Sprintf("%x.json", sha256.Sum256([]byte(key+"\x00"+d.original))))
}
func (a *app) workspaceRequest(r *http.Request) (any, error) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	switch r.URL.Path {
	case "/api/read":
		var s selection
		if err := decode(r, &s); err != nil {
			return nil, err
		}
		d, err := a.checked(s.Doc)
		if err != nil {
			return nil, err
		}
		return d.read(ctx, s, savedGoals{})
	case "/api/symbol":
		var s symbolHit
		if err := decode(r, &s); err != nil {
			return nil, err
		}
		d, err := a.checked(s.Doc)
		if err != nil {
			return nil, err
		}
		return d.inspectSymbol(ctx, s)
	}
	var p struct {
		Seq    int64
		Doc    string
		Source string
		Trust  bool
		Draft  *draft
	}
	if err := decode(r, &p); err != nil {
		return nil, err
	}
	d, err := a.document(p.Doc)
	if err != nil {
		return nil, err
	}
	switch r.URL.Path {
	case "/api/project":
		if !d.originalSample {
			return nil, errors.New("This file uses its existing project.")
		}
		path, err := zenity.SelectFile(zenity.Directory(), zenity.Title("Choose a trusted Lake project with mathlib "+workedProof.Version))
		if errors.Is(err, zenity.ErrCanceled) {
			return map[string]bool{"cancelled": true}, nil
		}
		if err != nil {
			return nil, errors.New("The folder picker is unavailable. Launch MIRA with -mathlib and the trusted project directory.")
		}
		path, err = validatedProject(path)
		if err != nil {
			return nil, err
		}
		a.mu.Lock()
		if a.doc != d {
			a.mu.Unlock()
			return nil, errors.New("The open file changed.")
		}
		a.mathlib = path
		a.trustedID = ""
		a.mu.Unlock()
		return map[string]bool{"ready": true}, nil
	case "/api/check":
		return a.checkDraft(ctx, p.Doc, p.Source, p.Trust)
	}
	a.saveMu.Lock()
	defer a.saveMu.Unlock()
	target := a.draftFile(d)
	if r.URL.Path == "/api/draft/load" {
		b, err := os.ReadFile(target)
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, errors.New("The saved draft could not be read.")
		}
		var v draft
		if len(b) > 20<<20 || json.Unmarshal(b, &v) != nil {
			return nil, errors.New("The saved draft could not be restored.")
		}
		return v, nil
	}
	if p.Draft == nil || len(p.Draft.Source) > 4<<20 || len(p.Draft.Editor) > 15<<20 {
		return nil, errors.New("This draft exceeds the local save limit.")
	}
	if a.savedSequences == nil {
		a.savedSequences = make(map[string]int64)
	}
	if p.Seq <= 0 {
		return nil, errors.New("The draft revision is missing.")
	}
	if p.Seq <= a.savedSequences[d.id] {
		return map[string]bool{"saved": true}, nil
	}
	at, err := os.CreateTemp(a.draftDir, ".draft-")
	if err != nil {
		return nil, err
	}
	defer os.Remove(at.Name())
	err = json.NewEncoder(at).Encode(p.Draft)
	if err == nil {
		err = at.Sync()
	}
	closeErr := at.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(at.Name(), target)
	}
	if err == nil {
		a.savedSequences[d.id] = p.Seq
	}
	return map[string]bool{"saved": err == nil}, err
}

func leanEnvironment() []string {
	var env []string
	for _, e := range os.Environ() {
		k, _, _ := strings.Cut(e, "=")
		switch strings.ToUpper(k) {
		case "OPENAI_API_KEY", "OPENAI_ADMIN_KEY", "CODEX_API_KEY", "CHATGPT_ACCESS_TOKEN", "ANTHROPIC_API_KEY", "AZURE_OPENAI_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY",
			"GITHUB_TOKEN", "GH_TOKEN", "GITLAB_TOKEN", "NPM_TOKEN", "NODE_AUTH_TOKEN", "PYPI_API_TOKEN",
			"AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AZURE_CLIENT_SECRET", "GOOGLE_APPLICATION_CREDENTIALS",
			"HF_TOKEN", "HUGGING_FACE_HUB_TOKEN", "OPENROUTER_API_KEY":
			continue
		}
		env = append(env, e)
	}
	return env
}

type modelChoice struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Effort   string `json:"effort"`
}

func (a *app) choicePath(provider string) string {
	return filepath.Join(filepath.Dir(a.draftDir), "model-"+provider+".json")
}
func (a *app) withChoice(provider string, out any, err error) (any, error) {
	c, ok := out.(connection)
	if !ok || err != nil {
		return out, err
	}
	b, e := os.ReadFile(a.choicePath(provider))
	var pref modelChoice
	if e == nil && len(b) < 2000 && json.Unmarshal(b, &pref) == nil {
		c.Preference = &pref
	}
	return c, nil
}
func (a *app) saveChoice(r *http.Request) (any, error) {
	var v modelChoice
	if e := decode(r, &v); e != nil {
		return nil, e
	}
	if (v.Provider != "plan" && v.Provider != "local" && v.Provider != "gemini") || len(v.Model) > 180 || len(v.Effort) > 40 {
		return nil, errors.New("Invalid model preference.")
	}
	b, _ := json.Marshal(v)
	return true, atomicPrivate(a.choicePath(v.Provider), b)
}
