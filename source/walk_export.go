package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync/atomic"

	"github.com/klauspost/compress/zstd"
	"github.com/ncruces/zenity"
)

// IDs in the Lean export refer to earlier expressions. Positive links below are
// expression offsets plus one, negative links are constant name IDs, zero is empty.
type exportExpr struct {
	edges   [3]int32
	visited uint32
}

const exprBlock = 1 << 16

type exportState struct {
	names    []string
	ids      map[string]int32
	blocks   [][]exportExpr
	exprs    int32
	epoch    uint32
	declared map[int32]int
	nodes    []walkNode
}
type exportBinder struct{ Type, Body, Value int32 }
type exportDecl struct {
	Name       int32
	Type       int32
	Value      *int32
	All, Ctors []int32
	Induct     int32
	Rules      []struct{ Ctor, Rhs int32 }
}
type exportRecord struct {
	In, Ie, Il *int32
	Str        *struct {
		Pre int32
		Str string
	}
	Num *struct {
		Pre int32
		I   uint64
	}
	Const                         *struct{ Name int32 }
	App                           *struct{ Fn, Arg int32 }
	Lam, ForallE, LetE            *exportBinder
	Proj                          *struct{ TypeName, Struct int32 }
	MData                         *struct{ Expr int32 }
	BVar, Sort                    *int32
	NatVal, StrVal                *string
	Thm, Def, Opaque, Axiom, Quot *exportDecl
	Inductive                     *struct{ Types, Ctors, Recs []exportDecl }
	Meta                          *struct{ Format struct{ Version string } }
}

func (s *exportState) cell(id int32) *exportExpr { return &s.blocks[id/exprBlock][id%exprBlock] }
func (s *exportState) expr(r *exportRecord) error {
	var e [3]int32
	switch {
	case r.Const != nil:
		e[0] = -r.Const.Name
	case r.App != nil:
		e = [3]int32{r.App.Fn + 1, r.App.Arg + 1, 0}
	case r.Lam != nil:
		e = [3]int32{r.Lam.Type + 1, r.Lam.Body + 1, 0}
	case r.ForallE != nil:
		e = [3]int32{r.ForallE.Type + 1, r.ForallE.Body + 1, 0}
	case r.LetE != nil:
		e = [3]int32{r.LetE.Type + 1, r.LetE.Value + 1, r.LetE.Body + 1}
	case r.Proj != nil:
		e = [3]int32{-r.Proj.TypeName, r.Proj.Struct + 1, 0}
	case r.MData != nil:
		e[0] = r.MData.Expr + 1
	case r.NatVal != nil:
		e[0] = -s.ids["Nat"]
	case r.StrVal != nil:
		e = [3]int32{-s.ids["Char.ofNat"], -s.ids["String.ofList"], 0}
	case r.BVar != nil || r.Sort != nil:
	default:
		return errors.New("Unknown Lean expression")
	}
	if *r.Ie != s.exprs {
		return errors.New("Non-sequential Lean expression ID")
	}
	for _, v := range e {
		if v > s.exprs || int64(v) <= -int64(len(s.names)) {
			return errors.New("Invalid Lean expression reference")
		}
	}
	if s.exprs%exprBlock == 0 {
		s.blocks = append(s.blocks, make([]exportExpr, exprBlock))
	}
	s.cell(s.exprs).edges = e
	s.exprs++
	return nil
}
func (s *exportState) refs(ctx context.Context, exprs []int32, extra []int32, self int32) ([]int, error) {
	seen := make(map[int32]struct{}, len(extra))
	for _, v := range extra {
		if v > 0 {
			seen[v] = struct{}{}
		}
	}
	s.epoch++
	for len(exprs) > 0 {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		i := exprs[len(exprs)-1]
		exprs = exprs[:len(exprs)-1]
		if i < 0 || i >= s.exprs {
			return nil, errors.New("Invalid expression index in declaration")
		}
		c := s.cell(i)
		if c.visited == s.epoch {
			continue
		}
		c.visited = s.epoch
		for _, v := range c.edges {
			if v < 0 {
				seen[-v] = struct{}{}
			} else if v > 0 {
				exprs = append(exprs, v-1)
			}
		}
	}
	delete(seen, self)
	out := make([]int, 0, len(seen))
	for n := range seen {
		out = append(out, int(n))
	}
	sort.Ints(out)
	return out, nil
}
func (s *exportState) decl(ctx context.Context, kind string, d exportDecl) error {
	if d.Name <= 0 || int(d.Name) >= len(s.names) {
		return errors.New("Unknown declaration name")
	}
	if _, ok := s.declared[d.Name]; ok {
		return errors.New("Repeated declaration in export")
	}
	n := walkNode{Name: s.names[d.Name], Kind: kind}
	var err error
	n.Types, err = s.refs(ctx, []int32{d.Type}, nil, d.Name)
	if err != nil {
		return err
	}
	var body []int32
	if d.Value != nil {
		body = append(body, *d.Value)
	}
	related := append(d.All, d.Ctors...)
	if d.Induct > 0 {
		related = append(related, d.Induct)
	}
	for _, r := range d.Rules {
		body = append(body, r.Rhs)
		related = append(related, r.Ctor)
	}
	n.Refs, err = s.refs(ctx, body, related, d.Name)
	if err != nil {
		return err
	}
	s.declared[d.Name] = len(s.nodes)
	s.nodes = append(s.nodes, n)
	return nil
}
func (s *exportState) consume(ctx context.Context, r *exportRecord) error {
	switch {
	case r.In != nil:
		var pre int32
		var part string
		if r.Str != nil {
			pre, part = r.Str.Pre, r.Str.Str
		} else if r.Num != nil {
			pre, part = r.Num.Pre, strconv.FormatUint(r.Num.I, 10)
		} else {
			return errors.New("Unknown Lean name constructor")
		}
		if int(*r.In) != len(s.names) || pre < 0 || int(pre) >= len(s.names) {
			return errors.New("Invalid Lean name reference")
		}
		if pre > 0 {
			part = s.names[pre] + "." + part
		}
		s.ids[part] = *r.In
		s.names = append(s.names, part)
	case r.Ie != nil:
		return s.expr(r)
	case r.Il != nil:
	case r.Thm != nil:
		return s.decl(ctx, "theorem", *r.Thm)
	case r.Def != nil:
		return s.decl(ctx, "definition", *r.Def)
	case r.Opaque != nil:
		return s.decl(ctx, "opaque", *r.Opaque)
	case r.Axiom != nil:
		return s.decl(ctx, "axiom", *r.Axiom)
	case r.Quot != nil:
		return s.decl(ctx, "quotient", *r.Quot)
	case r.Inductive != nil:
		for _, group := range []struct {
			kind  string
			decls []exportDecl
		}{{"inductive", r.Inductive.Types}, {"constructor", r.Inductive.Ctors}, {"recursor", r.Inductive.Recs}} {
			for _, d := range group.decls {
				if err := s.decl(ctx, group.kind, d); err != nil {
					return err
				}
			}
		}
	default:
		return errors.New("Unknown record in Lean export")
	}
	return nil
}
func parseWalkExport(ctx context.Context, src io.Reader, source *walkData, digest string) (*walkData, error) {
	s := exportState{names: []string{""}, ids: map[string]int32{}, declared: map[int32]int{}}
	lines := bufio.NewScanner(src)
	lines.Buffer(make([]byte, 65536), 64<<20)
	first := true
	for lines.Scan() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var r exportRecord
		if err := json.Unmarshal(lines.Bytes(), &r); err != nil {
			return nil, err
		}
		if first {
			first = false
			if r.Meta == nil || r.Meta.Format.Version != "3.1.0" {
				return nil, errors.New("Expected Lean export format 3.1.0")
			}
			continue
		}
		if err := s.consume(ctx, &r); err != nil {
			return nil, err
		}
	}
	if err := lines.Err(); err != nil {
		return nil, err
	}
	lookup := map[string]int{}
	for i, n := range source.Nodes {
		if _, ok := lookup[n.Name]; ok {
			lookup[n.Name] = -1
		} else {
			lookup[n.Name] = i
		}
		lookup["_private."+n.Module+".0."+n.Name] = i
	}
	result := &walkData{Nodes: s.nodes, Revision: source.Revision, Digest: digest}
	for i := range result.Nodes {
		n := &result.Nodes[i]
		if j, ok := lookup[n.Name]; ok && j >= 0 {
			original := source.Nodes[j]
			n.Module, n.Line, n.End, n.Summary = original.Module, original.Line, original.End, original.Summary
		}
		for _, list := range [][]int{n.Refs, n.Types} {
			for j, id := range list {
				pos, ok := s.declared[int32(id)]
				if !ok {
					return nil, fmt.Errorf("Missing exported constant %d", id)
				}
				list[j] = pos
			}
		}
	}
	for _, root := range source.Roots {
		name := source.Nodes[root].Name
		pos, ok := s.declared[s.ids[name]]
		if !ok {
			return nil, fmt.Errorf("Missing headline theorem %s", name)
		}
		result.Roots = append(result.Roots, pos)
	}
	for _, stage := range source.Guide {
		if pos, ok := s.declared[s.ids[source.Nodes[stage.Node].Name]]; ok {
			result.Guide = append(result.Guide, walkMilestone{pos, stage.Title})
		}
	}
	return result, nil
}

type walkInput struct {
	ctx    context.Context
	reader io.Reader
}

func (w walkInput) Read(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.reader.Read(p)
}
func readEditionExport(ctx context.Context, path string, ed *shortEdition) (*walkData, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !stat.Mode().IsRegular() || stat.Size() < 1 || stat.Size() > 6<<30 {
		return nil, errors.New("Choose the matching published solution export.")
	}
	var header [4]byte
	if _, err = f.ReadAt(header[:], 0); err != nil {
		return nil, err
	}
	compressed := bytes.Equal(header[:], []byte{0x28, 0xb5, 0x2f, 0xfd})
	expected := ed.digest
	if compressed {
		expected = ed.compressed
	}
	hash := sha256.New()
	if _, err = io.Copy(hash, walkInput{ctx, f}); err != nil {
		return nil, err
	}
	if fmt.Sprintf("%x", hash.Sum(nil)) != expected {
		return nil, fmt.Errorf("The selected file does not match the published %s solution export.", ed.label)
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	var input io.Reader = walkInput{ctx, f}
	if compressed {
		z, e := zstd.NewReader(input, zstd.WithDecoderConcurrency(1))
		if e != nil {
			return nil, e
		}
		defer z.Close()
		input = z
	}
	source, err := ed.graph()
	if err != nil {
		return nil, err
	}
	hash.Reset()
	d, err := parseWalkExport(ctx, io.TeeReader(input, hash), source, ed.digest)
	if err != nil {
		return nil, err
	}
	if fmt.Sprintf("%x", hash.Sum(nil)) != ed.digest || !d.validExport(ed) {
		return nil, errors.New("The export could not be validated for this edition.")
	}
	return d, nil
}

var indexingExport atomic.Bool

func (a *app) importWalk(ctx context.Context, q readerQuery) (any, error) {
	a.readerMu.Lock()
	p := a.reader
	if p == nil || p.id != q.ID || p.doc != q.Doc || p.walkthrough == nil || p.walkthrough.edition == nil {
		a.readerMu.Unlock()
		return nil, errors.New("Open a shorter Riemann edition before importing its export.")
	}
	ed := p.walkthrough.edition
	a.readerMu.Unlock()
	if !indexingExport.CompareAndSwap(false, true) {
		return nil, errors.New("An export is already being indexed.")
	}
	defer indexingExport.Store(false)
	path, err := zenity.SelectFile(zenity.Context(ctx), zenity.Title("Open "+ed.label+" solution export"), zenity.FileFilters{{Name: "Lean solution export", Patterns: []string{"*.ndjson.zst", "*.ndjson"}}})
	if errors.Is(err, zenity.ErrCanceled) {
		return map[string]bool{"cancelled": true}, nil
	}
	if err != nil {
		return nil, err
	}
	data, err := readEditionExport(ctx, path, ed)
	if err != nil {
		return nil, err
	}
	cache, err := ed.exportCachePath()
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(filepath.Dir(cache), 0700); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	if err = json.NewEncoder(gz).Encode(data); err != nil {
		return nil, err
	}
	if err = gz.Close(); err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if err = atomicPrivate(cache, b.Bytes()); err != nil {
		return nil, err
	}
	a.readerMu.Lock()
	defer a.readerMu.Unlock()
	if a.reader == p {
		p.walkthrough = &proofWalk{data: data, edition: ed, mode: "export", target: -1}
	}
	return map[string]bool{"imported": true}, nil
}
