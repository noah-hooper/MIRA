package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"regexp"
	"sort"
	"strings"
)

//go:embed frontend/web/map-topics.json
var topicSpec []byte
var atlasTerms = func() []*regexp.Regexp {
	var specs [][2]string
	if err := json.Unmarshal(topicSpec, &specs); err != nil {
		panic(err)
	}
	var terms []*regexp.Regexp
	for _, s := range specs {
		terms = append(terms, regexp.MustCompile(s[1]))
	}
	return terms
}()

func sourceFacts(m *readerModule, body string, decls int) {
	m.Lines = strings.Count(body, "\n")
	if body != "" && !strings.HasSuffix(body, "\n") {
		m.Lines++
	}
	m.Declarations = decls
	var identifiers strings.Builder
	for _, line := range strings.Split(body, "\n") {
		if importHeader.MatchString(strings.TrimSpace(line)) {
			continue
		}
		line, _, _ = strings.Cut(line, "--")
		identifiers.WriteString(strings.ToLower(strings.ReplaceAll(line, "_", "")))
		identifiers.WriteByte('\n')
	}
	s := identifiers.String()
	for i, term := range atlasTerms {
		if term.MatchString(s) {
			m.Topics |= 1 << i
		}
	}
}

type atlasFacts struct {
	Dirs   []string
	Names  []string
	Values [][8]int
	Labels [][]string
	Groups []string
	Links  []atlasLink
	Order  []int
	Known  int
	Unread []int `json:"Unread,omitempty"`
	Cyclic bool
}
type atlasLink struct{ From, To, Count int }

func parentDir(name string) string {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		return name[:i]
	}
	return ""
}
func graphGroup(name string, groups map[string]int) int {
	for n := name; n != ""; n = parentDir(n) {
		if g, ok := groups[n]; ok {
			return g
		}
	}
	return -1
}
func (p *projectReader) atlas(ctx context.Context) (atlasFacts, error) {
	var v atlasFacts
	names := make([]string, 0, len(p.modules))
	for name := range p.modules {
		names = append(names, name)
	}
	sort.Strings(names)
	positions := make(map[string]int, len(names))
	subtree := map[string]int{}
	for i, n := range names {
		positions[n] = i
		for d := parentDir(n); d != ""; d = parentDir(d) {
			subtree[d]++
		}
	}
	// Keep root files and top directories identifiable. Give large branches their
	// own nodes in the directory graph, including a shared package root.
	weights := map[string]int{}
	for _, name := range names {
		parts := strings.Split(name, ".")
		root := parts[0]
		// Split a dominant package root. Keep its immediate mathematical directories
		// together, even when one of those directories is itself very large.
		for j := 1; j < len(parts)-1 && subtree[root] > max(8, len(names)*2/3); j++ {
			root += "." + parts[j]
			if subtree[root] < len(names)*9/10 {
				break
			}
		}
		weights[root]++
	}
	candidates := make([]string, 0, len(weights))
	for n := range weights {
		candidates = append(candidates, n)
	}
	sort.Slice(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if a == p.entry {
			return b != p.entry
		}
		if b == p.entry {
			return false
		}
		if weights[a] != weights[b] {
			return weights[a] > weights[b]
		}
		return a < b
	})
	for _, n := range candidates[:min(32, len(candidates))] {
		v.Groups = append(v.Groups, n)
	}
	groups := map[string]int{}
	for i, n := range v.Groups {
		groups[n] = i
	}
	p.graphGroups = groups
	p.baseGroups = append([]string{}, v.Groups...)
	dirs := map[string]int{}
	tagIndex := map[subjects]int{}
	unreadLabel := -1
	children := make([][]int, len(names))
	pending := make([]int, len(names))
	counts := map[[2]int]int{}
	for i, n := range names {
		if i%256 == 0 && ctx.Err() != nil {
			return v, ctx.Err()
		}
		m := p.modules[n]
		dir := parentDir(n)
		d, ok := dirs[dir]
		if !ok {
			d = len(v.Dirs)
			dirs[dir] = d
			v.Dirs = append(v.Dirs, dir)
		}
		tag, ok := tagIndex[m.Tags]
		if !ok {
			tag = len(v.Labels)
			tagIndex[m.Tags] = tag
			v.Labels = append(v.Labels, m.Tags.ids())
		}
		if !m.Known {
			v.Unread = append(v.Unread, i)
			if m.Tags == 0 {
				if unreadLabel < 0 {
					unreadLabel = len(v.Labels)
					v.Labels = append(v.Labels, []string{"unread"})
				}
				tag = unreadLabel
			}
		}
		v.Names = append(v.Names, readerLeaf(n))
		group := graphGroup(n, groups)
		v.Values = append(v.Values, [8]int{d, m.Size, m.Lines, m.Declarations, tag, m.Topics, 0, group})
		if m.Known {
			v.Known++
		}
		for _, imp := range m.Imports {
			j, ok := positions[imp]
			if !ok {
				continue
			}
			children[j] = append(children[j], i)
			pending[i]++
			g := graphGroup(imp, groups)
			if group >= 0 && g >= 0 && g != group {
				counts[[2]int{group, g}]++
			}
		}
	}
	queue := make([]int, 0, len(names))
	for i, n := range pending {
		if n == 0 {
			queue = append(queue, i)
		}
		v.Values[i][6] = len(children[i])
	}
	for k := 0; k < len(queue); k++ {
		i := queue[k]
		for _, j := range children[i] {
			pending[j]--
			if pending[j] == 0 {
				queue = append(queue, j)
			}
		}
	}
	v.Cyclic = len(queue) != len(names)
	v.Order = queue
	if v.Cyclic {
		for i, left := range pending {
			if left > 0 {
				v.Order = append(v.Order, i)
			}
		}
	}
	for pair, n := range counts {
		v.Links = append(v.Links, atlasLink{pair[0], pair[1], n})
	}
	sort.Slice(v.Links, func(i, j int) bool {
		a, b := v.Links[i], v.Links[j]
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		if a.From != b.From {
			return a.From < b.From
		}
		return a.To < b.To
	})
	return v, nil
}
func (p *projectReader) edgeFiles(ctx context.Context, from, to string, offset int) (any, error) {
	f, ok := p.graphGroups[from]
	t, valid := p.graphGroups[to]
	if !ok || !valid {
		return nil, nil
	}
	var rows []readerHit
	for name, m := range p.modules {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if graphGroup(name, p.graphGroups) != f {
			continue
		}
		for _, imp := range m.Imports {
			if p.modules[imp] != nil && graphGroup(imp, p.graphGroups) == t {
				rows = append(rows, readerHit{name, imp, 1})
			}
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Module == rows[j].Module {
			return rows[i].Name < rows[j].Name
		}
		return rows[i].Module < rows[j].Module
	})
	start := min(max(0, offset), len(rows))
	return map[string]any{"total": len(rows), "rows": rows[start:min(start+30, len(rows))]}, nil
}
