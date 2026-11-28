package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofrs/flock"
)

// Archives contain the visible conversation. Editor actions and provider credentials stay out of the transcript.
type chatLine struct {
	Role  string `json:"role"`
	Text  string `json:"text"`
	By    string `json:"by,omitempty"`
	Range string `json:"range,omitempty"`
}
type chatHeader struct {
	ID      string `json:"id"`
	Key     string `json:"key"`
	Project string `json:"project"`
	Title   string `json:"title"`
	Updated int64  `json:"updated"`
	Count   int    `json:"count"`
	Version int    `json:"version"`
}
type archivedChat struct {
	chatHeader
	Draft    string     `json:"draft,omitempty"`
	Messages []chatLine `json:"messages"`
}

func planHistoryKey(ac account) string {
	if ac.Subject == "" || ac.Tokens.Access == "" {
		return ""
	}
	return digestSource("ChatGPT:" + ac.Subject)
}
func (a *app) chatHistory(r *http.Request) (any, error) {
	var q struct {
		Action, Provider, Scope, ID string
		Chat                        archivedChat
	}
	if err := decode(r, &q); err != nil {
		return nil, err
	}
	key := ""
	switch q.Provider {
	case "local":
		key = "local"
	case "plan":
		a.plan.mu.Lock()
		e := a.plan.initLocked()
		if e == nil {
			key = planHistoryKey(a.plan.account)
		}
		a.plan.mu.Unlock()
		if e != nil {
			return nil, e
		}
	}
	if key == "" || q.Scope != key {
		return nil, errors.New("This chat history belongs to a different connection.")
	}
	dir := filepath.Join(filepath.Dir(a.draftDir), "ChatHistory", key)
	if q.Action == "list" {
		files, err := os.ReadDir(dir)
		rows := []chatHeader{}
		if errors.Is(err, os.ErrNotExist) {
			return rows, nil
		}
		if err != nil {
			return nil, err
		}
		for _, entry := range files {
			if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			if err := r.Context().Err(); err != nil {
				return nil, err
			}
			f, e := os.Open(filepath.Join(dir, entry.Name()))
			if e != nil {
				return nil, e
			}
			var header chatHeader
			e = json.NewDecoder(f).Decode(&header)
			f.Close()
			if e == nil && header.ID+".json" == entry.Name() {
				rows = append(rows, header)
			}
		}
		return rows, nil
	}
	if !noteID.MatchString(q.ID) {
		return nil, errors.New("Choose a conversation.")
	}
	path := filepath.Join(dir, q.ID+".json")
	if q.Action == "read" {
		b, e := os.ReadFile(path)
		if e != nil {
			return nil, e
		}
		var c archivedChat
		e = json.Unmarshal(b, &c)
		return c, e
	}
	if q.Action != "save" {
		return nil, errors.New("Unknown chat history action.")
	}
	c := q.Chat
	if c.ID != q.ID || c.Key == "" || len(c.Key) > 8192 || len(c.Project) > 2048 || len(c.Title) > 1024 || len(c.Draft) > 16000 {
		return nil, errors.New("Invalid chat history entry.")
	}
	for _, m := range c.Messages {
		if m.Role != "user" && m.Role != "assistant" {
			return nil, errors.New("Invalid message role.")
		}
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	lock := flock.New(path + ".lock")
	ok, e := lock.TryLockContext(r.Context(), 30*time.Millisecond)
	if e != nil || !ok {
		return nil, errors.New("This conversation is being saved in another window.")
	}
	defer lock.Unlock()
	b, e := os.ReadFile(path)
	var previous chatHeader
	if e == nil {
		if e = json.Unmarshal(b, &previous); e != nil {
			return nil, e
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	if c.Version != previous.Version {
		return map[string]bool{"conflict": true}, nil
	}
	c.Version++
	c.Updated = time.Now().UnixMilli()
	c.Count = len(c.Messages)
	b, e = json.Marshal(c)
	if e != nil {
		return nil, e
	}
	if err := atomicPrivate(path, b); err != nil {
		return nil, err
	}
	return c.chatHeader, nil
}
