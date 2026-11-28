package main

import (
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Only a declaration's own documentation can identify it as a main result.
var mainResultDoc = regexp.MustCompile("(?i)^(?:the |our )?main (?:theorem|result)(?:\\b|:)")

type readerResult struct {
	readerHit
	Title string
}

func (p *projectReader) noteMainResults(module string, rows []contentEntry) {
	for _, row := range rows {
		if (row.Kind != "theorem" && row.Kind != "lemma") || row.Title == row.Name ||
			!mainResultDoc.MatchString(strings.TrimLeft(row.Title, "* ")) {
			continue
		}
		hit := readerHit{module, row.Name, row.Line}
		found := false
		for _, prior := range p.mainResults {
			if prior.readerHit == hit {
				found = true
				break
			}
		}
		if !found {
			p.mainResults = append(p.mainResults, readerResult{hit, row.Title})
		}
	}
}

// These are spelling matches at a pinned source revision. Namespace resolution
// and tactic execution require Lean. Return alternatives instead of guessing.
func (p *projectReader) proofReferences(ctx context.Context, q readerQuery) (map[string][]readerHit, error) {
	if len(q.Names) > 160 {
		return nil, errors.New("Too many names in one lookup.")
	}
	matches := map[string][]readerHit{}
	buckets := map[uint32]map[string]bool{}
	for _, name := range q.Names {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if name == "" || len(name) > 512 {
			continue
		}
		leaf := readerLeaf(name)
		for _, hit := range p.byName[leaf] {
			if hit.Name == name || strings.HasSuffix(hit.Name, "."+name) {
				matches[name] = append(matches[name], hit)
			}
		}
		if p.repo == rhRepository && p.rev == rhRevision {
			b := crc32.ChecksumIEEE([]byte(leaf)) % 32
			if buckets[b] == nil {
				buckets[b] = map[string]bool{}
			}
			buckets[b][leaf] = true
		}
	}
	for bucket, leaves := range buckets {
		err := scanRH(fmt.Sprintf("names-%02d", bucket), func(f []string) error {
			if len(f) == 3 && leaves[f[0]] {
				line, _ := strconv.Atoi(f[2])
				for _, name := range q.Names {
					if readerLeaf(name) == f[0] && len(matches[name]) < 80 {
						matches[name] = append(matches[name], readerHit{f[1], f[0], line})
					}
				}
			}
			return ctx.Err()
		})
		if err != nil {
			return nil, err
		}
	}
	for name, hits := range matches {
		sort.SliceStable(hits, func(i, j int) bool {
			a, b := hits[i], hits[j]
			if (a.Name == name) != (b.Name == name) {
				return a.Name == name
			}
			if (a.Module == q.Module) != (b.Module == q.Module) {
				return a.Module == q.Module
			}
			if a.Module != b.Module {
				return a.Module < b.Module
			}
			return a.Line < b.Line
		})
		matches[name] = hits[:min(40, len(hits))]
	}
	return matches, nil
}

func (p *projectReader) findProofs(ctx context.Context, q readerQuery) ([]readerHit, error) {
	term := strings.ToLower(strings.TrimSpace(q.Search))
	if len(term) < 2 || len(term) > 512 {
		return []readerHit{}, nil
	}
	hits := []readerHit{}
	for _, rows := range p.byName {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		for _, h := range rows {
			if strings.Contains(strings.ToLower(h.Name), term) {
				hits = append(hits, h)
			}
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		a, b := hits[i], hits[j]
		if len(a.Name) != len(b.Name) {
			return len(a.Name) < len(b.Name)
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		if a.Module != b.Module {
			return a.Module < b.Module
		}
		return a.Line < b.Line
	})
	return hits[:min(40, len(hits))], nil
}
