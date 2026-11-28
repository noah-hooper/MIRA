package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestPaperDirectoryRefresh(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "drafts")
	a := &app{draftDir: profile}
	const id = "2611.99999"
	const payload = `{"generated":"2026-11-24","papers":[{"id":"2611.99999","title":"A new theorem","authors":["Author"],"published":"2026-11-24","tags":["algebra"],"repo":"https://github.com/example/proof"}]}`
	saved := catalogHTTP
	defer func() { catalogHTTP = saved }()
	calls := 0
	catalogHTTP = &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != paperFeedURL {
			t.Fatal(r.URL)
		}
		calls++
		switch calls {
		case 1:
			return &http.Response{StatusCode: 200, Header: http.Header{"Etag": {`"edition"`}}, Body: io.NopCloser(strings.NewReader(payload))}, nil
		case 2:
			if r.Header.Get("If-None-Match") != `"edition"` {
				t.Fatal("missing validator")
			}
			return &http.Response{StatusCode: 304, Body: http.NoBody}, nil
		default:
			return nil, errors.New("offline")
		}
	})}
	if !a.refreshPapers(context.Background()) || a.refreshPapers(context.Background()) || calls != 1 {
		t.Fatal("refresh interval")
	}
	reopened := &app{draftDir: profile}
	rows, date, due, _ := reopened.paperView()
	found, total := searchDirectoryRecords(rows, "", "Papers", 0, 5, subjectIDs["algebra"])
	if due || date != "2026-11-24" || total != 1 || found[0].ID != "paper:"+id {
		t.Fatal(date, due, total)
	}
	entry, _, err := reopened.lookupDirectoryRecord("paper:"+id, "")
	if err != nil || entry.Code != "https://github.com/example/proof" {
		t.Fatal(entry, err)
	}
	if community, total := searchDirectoryRecords(rows, "", "Community", 0, 5); total < 1 || len(community) == 0 {
		t.Fatal("lost community projects")
	}
	reopened.papers.next = time.Time{}
	if !reopened.refreshPapers(context.Background()) || calls != 2 {
		t.Fatal("conditional refresh")
	}
	reopened.papers.next = time.Time{}
	if reopened.refreshPapers(context.Background()) {
		t.Fatal("offline refresh succeeded")
	}
	rows, _, due, offline := reopened.paperView()
	if !offline || due || len(rows) == 0 || rows[0].ID != entry.ID {
		t.Fatal("lost offline copy")
	}
}

func TestTheoremSubjectCoverage(t *testing.T) {
	c, err := loadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	other := 0
	for _, r := range c.theorems {
		if r.subjects == 0 {
			other++
		}
	}
	t.Logf("%d out of %d declarations in Other", other, len(c.theorems))
	if other > 4000 {
		t.Fatalf("unexpected subject coverage: %d remain", other)
	}
	for path, field := range map[string]string{"Mathlib.Data.Set.Basic": "logic", "Mathlib.Data.Nat.Basic": "number", "Mathlib.Data.Finset.Basic": "combinatorics", "Mathlib.Data.List.Basic": "computing", "Mathlib.Basic.ENNReal": "analysis"} {
		if !moduleSubjectMask(path).matches(subjectIDs[field]) {
			t.Fatal(path, field)
		}
	}
}

func TestIdleWorkersExpire(t *testing.T) {
	root := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		base := &document{tabKey: "first", workspace: root}
		a := &app{}
		preview := &document{}
		a.parkWarm(base, preview)
		time.Sleep(4 * time.Minute)
		if a.takeWarm(base.tabKey, root) != preview {
			t.Fatal("lost recent tab")
		}
		a.parkWarm(base, preview)
		time.Sleep(2 * time.Minute)
		if len(a.warm) != 1 {
			t.Fatal("earlier timer evicted a re-parked tab")
		}
		time.Sleep(4 * time.Minute)
		synctest.Wait()
		if len(a.warm) != 0 {
			t.Fatal("idle tab was retained")
		}
		session := newManualSession(root)
		job := &projectBuild{}
		a.manual, a.manualUse = session, job
		a.releaseIdleManual(job, session)
		time.Sleep(3 * time.Minute)
		synctest.Wait()
		if a.manual != nil || session.life.Err() == nil {
			t.Fatal("idle Verso worker was retained")
		}
	})
}
