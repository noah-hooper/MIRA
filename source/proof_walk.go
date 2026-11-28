package main

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const shortGRHRepo = "https://github.com/lsernau/grh-lean"
const shortGRHRev = "72fead102f663d5c7a407964a13dc0cf9d977207"
const shortMathlib = "56a005855ea17e0b0958f73ec801ae140b0a1679"
const readableExportSHA = "baf221c81749bf4bcbd6cd56238adfb4e8e780c38ef92d6a7ab458d57df36fc1"

const compactExportSHA = "ab7b4223b9bd748a1aa68bdb63afb6d6264121fc834aadba7ba3d3796c32115b"

//go:embed offline/grh-readable.zip offline/grh-compact.zip offline/grh-*-walk.json.gz
var shortAssets embed.FS

type shortEdition struct {
	slug, directory, label, digest, compressed string
	sources                                    func() (*zip.Reader, error)
	graph                                      func() (*walkData, error)
}

func makeEdition(slug, directory, label, digest, compressed string) *shortEdition {
	base := "offline/grh-" + slug
	return &shortEdition{slug, directory, label, digest, compressed,
		sync.OnceValues(func() (*zip.Reader, error) {
			b, e := shortAssets.ReadFile(base + ".zip")
			if e != nil {
				return nil, e
			}
			return zip.NewReader(bytes.NewReader(b), int64(len(b)))
		}),
		sync.OnceValues(func() (*walkData, error) {
			f, e := shortAssets.Open(base + "-walk.json.gz")
			if e != nil {
				return nil, e
			}
			defer f.Close()
			return decodeWalk(f)
		}),
	}
}

var readableEdition = makeEdition("readable", "grh", "Readable", readableExportSHA, "7e99e474ecb7351f8ae2dbca76acab33eb5bfe5e626af34a4f298306762ac09d")
var compactEdition = makeEdition("compact", "grh-compact", "Compact", compactExportSHA, "d558294b0c2c659b76118cc8af8aa24c42464a22e1c0180440fa46997a4518c3")

type walkFile struct {
	Name, File                string
	Lines, Size, Declarations int
	Imports                   []string
}
type walkNode struct {
	Name    string `json:"name"`
	Kind    string `json:"kind,omitempty"`
	Module  string `json:"module,omitempty"`
	Line    int    `json:"line,omitempty"`
	End     int    `json:"end,omitempty"`
	Summary string `json:"summary,omitempty"`
	Excerpt string `json:"excerpt,omitempty"`
	Refs    []int  `json:"refs,omitempty"`
	Types   []int  `json:"types,omitempty"`
}
type walkMilestone struct {
	Node  int    `json:"node"`
	Title string `json:"title"`
}
type walkData struct {
	Revision, Digest string
	Files            []walkFile
	Nodes            []walkNode
	Roots            []int
	Guide            []walkMilestone
}
type proofWalk struct {
	edition *shortEdition
	data    *walkData
	mode    string
	target  int
	route   []int
	pos     map[int]int
	uses    map[int][]int
	stages  []map[string]any
}

func decodeWalk(src io.Reader) (*walkData, error) {
	gz, err := gzip.NewReader(src)
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	var d walkData
	err = json.NewDecoder(gz).Decode(&d)
	return &d, err
}
func readableText(file string) (string, error) {
	e := readableEdition
	if strings.HasPrefix(file, "grh-compact/") {
		e = compactEdition
	}
	archive, err := e.sources()
	if err != nil {
		return "", err
	}
	f, err := archive.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	return string(b), err
}
func (ed *shortEdition) exportCachePath() (string, error) {
	dir, e := os.UserCacheDir()
	if e != nil {
		return "", e
	}
	return filepath.Join(dir, "MIRA", "walkthroughs", "v1", shortGRHRev+"-"+ed.digest+".json.gz"), nil
}
func loadShortEdition(p *projectReader, q readerQuery) error {
	ed := readableEdition
	if q.Edition == "grh-compact" || (q.Edition == "" && (strings.HasPrefix(q.File, "grh-compact/") || strings.HasPrefix(p.entry, "grh-compact.src."))) {
		ed = compactEdition
	}
	if q.Edition != "" && q.Edition != ed.directory {
		return errors.New("Unknown GRH edition.")
	}
	p.edition = ed.directory
	d, err := ed.graph()
	if err != nil {
		return err
	}
	p.repo, p.rev, p.mathlibRevision, p.title = shortGRHRepo, shortGRHRev, shortMathlib, "Riemann Hypothesis · "+ed.label+" edition"
	walk := &proofWalk{edition: ed, data: d, mode: "source", target: -1}
	if path, e := ed.exportCachePath(); e == nil {
		if f, e := os.Open(path); e == nil {
			saved, e := decodeWalk(f)
			f.Close()
			if e == nil && saved.validExport(ed) {
				walk = &proofWalk{edition: ed, data: saved, mode: "export", target: -1}
			}
		}
	}
	p.walkthrough = walk
	for _, f := range d.Files {
		p.add(&readerModule{Name: f.Name, File: f.File, Size: f.Size, Lines: f.Lines, Declarations: f.Declarations, Imports: f.Imports, Known: true})
	}
	for _, n := range d.Nodes {
		p.addHit(readerHit{n.Module, n.Name, n.Line})
	}
	for _, prefix := range []string{ed.directory + ".src.", ed.directory + "/src/"} {
		p.entry = strings.TrimPrefix(p.entry, prefix)
	}
	return nil
}
func (d *walkData) validExport(ed *shortEdition) bool {
	if d.Revision != shortGRHRev || d.Digest != ed.digest || len(d.Roots) != 5 || len(d.Nodes) == 0 {
		return false
	}
	for _, n := range d.Roots {
		if n < 0 || n >= len(d.Nodes) {
			return false
		}
	}
	for _, g := range d.Guide {
		if g.Node < 0 || g.Node >= len(d.Nodes) {
			return false
		}
	}
	for _, n := range d.Nodes {
		for _, refs := range [][]int{n.Refs, n.Types} {
			for _, j := range refs {
				if j < 0 || j >= len(d.Nodes) {
					return false
				}
			}
		}
	}
	return true
}

// A stable dependency-first traversal visits shared prerequisites once. Mutual
// declarations in an export form a group; a back edge never restarts the walk.
func (w *proofWalk) selectRoot(ctx context.Context, root int) error {
	if w.target == root && w.pos != nil {
		return nil
	}
	if root < 0 || root >= len(w.data.Roots) {
		return errors.New("Unknown walkthrough theorem.")
	}
	seen := make([]bool, len(w.data.Nodes))
	order := make([]int, 0)
	uses := make(map[int][]int)
	type frame struct {
		node   int
		finish bool
	}
	stack := []frame{{w.data.Roots[root], false}}
	for len(stack) > 0 {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if f.finish {
			order = append(order, f.node)
			continue
		}
		if seen[f.node] {
			continue
		}
		seen[f.node] = true
		stack = append(stack, frame{f.node, true})
		n := w.data.Nodes[f.node]
		for _, edges := range [][]int{n.Types, n.Refs} {
			for i := len(edges) - 1; i >= 0; i-- {
				dep := edges[i]
				if dep == f.node {
					continue
				}
				users := uses[dep]
				if len(users) == 0 || users[len(users)-1] != f.node {
					uses[dep] = append(users, f.node)
				}
				if !seen[dep] {
					stack = append(stack, frame{dep, false})
				}
			}
		}
	}
	positions := make(map[int]int, len(order))
	for i, id := range order {
		positions[id] = i
	}
	w.target, w.route, w.pos, w.uses = root, order, positions, uses
	// Each bit represents the nearest preceding milestone on a dependency path.
	// Hide intermediate declarations on the overview only; all remain in the route.
	masks := make([]uint32, len(seen))
	guide := map[int]walkMilestone{}
	for _, g := range w.data.Guide {
		if _, ok := positions[g.Node]; ok {
			guide[g.Node] = g
		}
	}
	w.stages = nil
	for _, id := range order {
		node := w.data.Nodes[id]
		var mask uint32
		for _, dep := range node.Refs {
			mask |= masks[dep]
		}
		g, ok := guide[id]
		if !ok {
			masks[id] = mask
			continue
		}
		var inputs []int
		for i := range w.stages {
			if mask&(1<<i) != 0 {
				inputs = append(inputs, i)
			}
		}
		w.stages = append(w.stages, map[string]any{"name": node.Name, "title": g.Title, "offset": positions[id], "inputs": inputs})
		masks[id] = 1 << (len(w.stages) - 1)
	}
	return nil
}
func (w *proofWalk) item(id int) map[string]any {
	n := w.data.Nodes[id]
	return map[string]any{"name": n.Name, "kind": n.Kind, "offset": w.pos[id], "module": n.Module, "line": n.Line}
}

// Place every reachable declaration in a column after its earlier prerequisites.
// Within a column, keep the source reading order. A packed adjacency list keeps
// the same endpoint IDs as walk-step, including backward edges in mutual groups.
func (w *proofWalk) layout(ctx context.Context) (any, error) {
	n := len(w.route)
	depth := make([]int, n)
	counts := []int{0}
	links := make([]byte, 0, n*4)
	direct := make([]int, 0, 32)
	marked := make([]int, n)
	for i, id := range w.route {
		if i%1024 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		step := w.data.Nodes[id]
		direct = direct[:0]
		for _, edges := range [][]int{step.Refs, step.Types} {
			for _, dep := range edges {
				j := w.pos[dep]
				if i == j || marked[j] == i+1 {
					continue
				}
				marked[j] = i + 1
				direct = append(direct, j)
				if j < i {
					depth[i] = max(depth[i], depth[j]+1)
				}
			}
		}
		if depth[i] == len(counts) {
			counts = append(counts, 0)
		}
		counts[depth[i]]++
		links = binary.AppendUvarint(links, uint64(len(direct)))
		for _, j := range direct {
			links = binary.AppendUvarint(links, uint64(j))
		}
	}
	ranks := make([]int, len(counts))
	points := make([]byte, 0, 4*n)
	for _, d := range depth {
		x := uint16(65535 * int64(d) / int64(max(1, len(counts)-1)))
		y := uint16(65535 * int64(2*ranks[d]+1) / int64(2*counts[d]))
		points = binary.LittleEndian.AppendUint16(points, x)
		points = binary.LittleEndian.AppendUint16(points, y)
		ranks[d]++
	}
	return map[string]any{"points": points, "links": links, "count": n}, nil
}
func (w *proofWalk) info() map[string]any {
	roots := make([]string, len(w.data.Roots))
	for i, id := range w.data.Roots {
		roots[i] = w.data.Nodes[id].Name
	}
	info := map[string]any{"mode": w.mode, "roots": roots, "count": len(w.route), "stages": w.stages, "revision": w.data.Revision}
	if ed := w.edition; ed != nil {
		info["sourceURL"] = shortGRHRepo + "/tree/" + shortGRHRev + "/" + ed.directory
		if ed == readableEdition {
			info["guideURL"] = shortGRHRepo + "/blob/" + shortGRHRev + "/grh/GUIDE.md"
		}
	}
	return info
}
func (w *proofWalk) list(ids []int, from int) []map[string]any {
	rows := []map[string]any{}
	if from < 0 || from >= len(ids) {
		return rows
	}
	for _, j := range ids[from:min(from+50, len(ids))] {
		rows = append(rows, w.item(j))
	}
	return rows
}
func (w *proofWalk) step(q readerQuery) (any, error) {
	at := q.Offset
	if at < 0 || at >= len(w.route) {
		return nil, errors.New("Unknown proof step.")
	}
	id := w.route[at]
	n := w.data.Nodes[id]
	out := w.item(id)
	out["end"] = n.End
	out["summary"] = n.Summary
	out["excerpt"] = n.Excerpt
	if n.Module != "" && n.Line > 0 {
		src, err := readableText(w.edition.directory + "/src/" + moduleFile(n.Module))
		if err != nil {
			return nil, err
		}
		lines := strings.Split(src, "\n")
		if n.Line <= len(lines) {
			end := min(max(n.Line, n.End), len(lines), n.Line+8)
			out["excerpt"] = strings.Join(lines[n.Line-1:end], "\n")
		}
	}
	uses := w.uses[id]
	for key, all := range map[string][]int{"refs": n.Refs, "types": n.Types, "uses": uses} {
		start := 0
		if q.Dir == key {
			start = q.WalkPage
		}
		out[key] = w.list(all, start)
		out[key+"Count"] = len(all)
	}
	return out, nil
}
func (w *proofWalk) search(ctx context.Context, query string, offset int) (any, error) {
	term := strings.ToLower(strings.TrimSpace(query))
	hits := []map[string]any{}
	total := 0
	for i, id := range w.route {
		if i%2048 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		n := w.data.Nodes[id]
		if term != "" && !strings.Contains(strings.ToLower(n.Name+" "+n.Module), term) {
			continue
		}
		if total >= offset && len(hits) < 60 {
			hits = append(hits, w.item(id))
		}
		total++
	}
	return map[string]any{"rows": hits, "total": total}, nil
}
func (w *proofWalk) answer(ctx context.Context, q readerQuery) (any, error) {
	if w == nil {
		return nil, fmt.Errorf("This edition has no prepared proof walkthrough.")
	}
	if e := w.selectRoot(ctx, q.WalkRoot); e != nil {
		return nil, e
	}
	switch q.Action {
	case "walk-map":
		return w.layout(ctx)
	case "walk-item":
		if q.Offset < 0 || q.Offset >= len(w.route) {
			return nil, errors.New("Unknown proof step.")
		}
		return w.item(w.route[q.Offset]), nil
	case "walk-info":
		return w.info(), nil
	case "walk-search":
		return w.search(ctx, q.Search, max(q.Offset, 0))
	default:
		return w.step(q)
	}
}
