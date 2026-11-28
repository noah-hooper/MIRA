package main

import (
	"errors"
	"net/http"
	"path/filepath"
	"strings"
)

type variationOrigin struct {
	Path   string
	Source string
	Name   string
	Sample bool
}

func (a *app) makeVariation(r *http.Request) (any, error) {
	var q struct{ Doc, Source string }
	if e := decode(r, &q); e != nil {
		return nil, e
	}
	if len(q.Source) > 4<<20 {
		return nil, errors.New("This variation exceeds the editor's file limit.")
	}
	d, e := a.document(q.Doc)
	if e != nil {
		return nil, e
	}
	origin := variationOrigin{Path: d.path, Source: q.Source, Name: d.name, Sample: d.originalSample}
	if d.variation != nil {
		origin.Path = d.variation.Path
		origin.Name = d.variation.Name
		origin.Sample = d.variation.Sample
	}
	token := randomID()
	n := newDocument(filepath.Join(filepath.Dir(a.draftDir), "Variations", token, origin.Name), q.Source, q.Source, false)
	n.name = "Variation · " + strings.TrimSuffix(origin.Name, ".lean")
	n.variation = &origin
	n.virtual = true
	n.workspace = d.workspace
	return a.replaceDocument(d, n)
}
