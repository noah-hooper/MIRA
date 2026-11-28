package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const paperFeedURL = "https://paperswithlean.com/site_papers.json"

type paperSnapshot struct {
	Date    string
	ETag    string
	Checked time.Time
	Papers  []directoryRecord
}

type paperDirectory struct {
	once     sync.Once
	mu       sync.Mutex
	snapshot paperSnapshot
	records  []directoryRecord
	next     time.Time
	fetching bool
	offline  bool
}

func (a *app) paperCachePath() string {
	return filepath.Join(filepath.Dir(a.draftDir), "Catalog", "papers.json")
}

func (p *paperDirectory) install(snapshot paperSnapshot) {
	bundled, _ := directories()
	records := make([]directoryRecord, 0, len(snapshot.Papers)+100)
	records = append(records, snapshot.Papers...)
	for _, r := range bundled.Records {
		if r.Family != "Papers" {
			records = append(records, r)
		}
	}
	p.snapshot, p.records = snapshot, records
}

// Published slices are immutable. Searches can continue during a network request.
func (a *app) paperView() ([]directoryRecord, string, bool, bool) {
	p := &a.papers
	p.once.Do(func() {
		bundled, err := directories()
		if err != nil {
			return
		}
		p.records = bundled.Records
		p.snapshot.Date = bundled.Date
		var cache paperSnapshot
		if raw := readSmall(a.paperCachePath(), 16<<20); len(raw) > 0 && json.Unmarshal(raw, &cache) == nil && len(cache.Papers) > 0 && cache.Date >= bundled.Date {
			p.install(cache)
			if !cache.Checked.After(time.Now()) {
				p.next = cache.Checked.Add(24 * time.Hour)
			}
		}
	})
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.records, p.snapshot.Date, !p.fetching && !time.Now().Before(p.next), p.offline
}

type feedPaper struct {
	ID, Title, Published, Repo string
	Authors, Tags              []string
}

func paperSource(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return ""
	}
	switch u.Host {
	case "github.com", "gitlab.com", "codeberg.org", "arxiv.org", "doi.org", "zenodo.org", "huggingface.co":
		return raw
	}
	return ""
}

var errPaperService = errors.New("Papers with Lean is unavailable.")

func fetchPaperSnapshot(ctx context.Context, client *http.Client, prior paperSnapshot) (paperSnapshot, error) {
	snap, err := fetchPaperURL(ctx, client, prior, paperFeedURL)
	if errors.Is(err, errPaperService) {
		return fetchPaperURL(ctx, client, prior, "https://raw.githubusercontent.com/soonhokong/paperswithlean/HEAD/site_papers.json")
	}
	return snap, err
}
func fetchPaperURL(ctx context.Context, client *http.Client, prior paperSnapshot, address string) (paperSnapshot, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return prior, err
	}
	req.Header.Set("User-Agent", "MIRA-Lean-Proof-Browser")
	if prior.ETag != "" && len(prior.Papers) > 0 {
		req.Header.Set("If-None-Match", prior.ETag)
	}
	resp, err := client.Do(req)
	if err != nil {
		return prior, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified && len(prior.Papers) > 0 {
		prior.Checked = time.Now()
		return prior, nil
	}
	if resp.StatusCode != http.StatusOK {
		return prior, errPaperService
	}
	const limit = 24 << 20
	bounded := &io.LimitedReader{R: resp.Body, N: limit + 1}
	decoder := json.NewDecoder(bounded)
	var feed struct {
		Generated string
		Papers    []feedPaper
	}
	if err := decoder.Decode(&feed); err != nil {
		return prior, err
	}
	if decoder.Decode(new(any)) != io.EOF || bounded.N == 0 || len(feed.Papers) == 0 {
		return prior, errors.New("Incomplete paper directory.")
	}
	if _, err := time.Parse(time.DateOnly, feed.Generated); err != nil || feed.Generated < prior.Date {
		return prior, errors.New("Invalid paper directory date.")
	}
	snapshot := paperSnapshot{Date: feed.Generated, ETag: resp.Header.Get("ETag"), Checked: time.Now()}
	seen := make(map[string]bool, len(feed.Papers))
	for _, item := range feed.Papers {
		if !recordID.MatchString(item.ID) || strings.TrimSpace(item.Title) == "" || seen[item.ID] {
			continue
		}
		seen[item.ID] = true
		snapshot.Papers = append(snapshot.Papers, directoryRecord{ID: "paper:" + item.ID, Family: "Papers", Title: item.Title,
			Authors: strings.Join(item.Authors, ", "), Tags: strings.Join(item.Tags, ", "), URL: "https://arxiv.org/abs/" + item.ID, Code: paperSource(item.Repo), Date: item.Published})
	}
	if len(snapshot.Papers) == 0 {
		return prior, errors.New("No readable paper records.")
	}
	return snapshot, nil
}

func (a *app) refreshPapers(ctx context.Context) bool {
	a.paperView()
	p := &a.papers
	p.mu.Lock()
	if p.fetching || time.Now().Before(p.next) {
		p.mu.Unlock()
		return false
	}
	p.fetching = true
	prior := p.snapshot
	p.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	snapshot, err := fetchPaperSnapshot(ctx, catalogHTTP, prior)
	if err == nil {
		path := a.paperCachePath()
		if data, e := json.Marshal(snapshot); e == nil && os.MkdirAll(filepath.Dir(path), 0700) == nil {
			_ = atomicPrivate(path, data)
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.fetching = false
	p.offline = err != nil
	if err != nil {
		p.next = time.Now().Add(15 * time.Minute)
		return false
	}
	p.install(snapshot)
	p.next = snapshot.Checked.Add(24 * time.Hour)
	return true
}
