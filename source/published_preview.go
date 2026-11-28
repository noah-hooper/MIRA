package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

//go:embed frontend/web/published-guides.json
var publishedGuideData []byte

type publishedGuide struct{ URL, Base string }

var guideSites = func() []string {
	var guides map[string]publishedGuide
	if err := json.Unmarshal(publishedGuideData, &guides); err != nil {
		panic(err)
	}
	var sites []string
	for _, g := range guides {
		for _, s := range []string{g.URL, g.Base} {
			if s != "" && !slices.Contains(sites, s) {
				sites = append(sites, s)
			}
		}
	}
	slices.Sort(sites)
	return sites
}()

var publishedFrameSources = func() string {
	var sites []string
	for _, site := range guideSites {
		u, _ := url.Parse(site)
		origin := u.Scheme + "://" + u.Host
		if !slices.Contains(sites, origin) {
			sites = append(sites, origin)
		}
	}
	return strings.Join(sites, " ")
}()

func publishedURL(u *url.URL) bool {
	if u == nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.ForceQuery ||
		len(u.String()) > 3072 || strings.ContainsAny(u.Path, "\\%\x00\r\n") ||
		path.Clean(u.Path) != strings.TrimSuffix(u.Path, "/") {
		return false
	}
	for _, site := range guideSites {
		base, _ := url.Parse(site)
		if u.Host == base.Host && (strings.TrimSuffix(u.Path, "/") == strings.TrimSuffix(base.Path, "/") ||
			strings.HasSuffix(base.Path, "/") && strings.HasPrefix(u.Path, base.Path)) {
			return true
		}
	}
	return false
}

// The editor asks for publication metadata only when the preview is opened.
// A recorded catalog origin also works for downloaded archives without .git.
func (a *app) previewOptions(r *http.Request) (any, error) {
	var q struct{ Doc string }
	if err := decode(r, &q); err != nil {
		return nil, err
	}
	d, err := a.document(q.Doc)
	if err != nil {
		return nil, err
	}
	p := d.path
	if d.variation != nil {
		p = d.variation.Path
	}
	var repo, file string
	if d.originalSample {
		repo, file = "https://github.com/leanprover-community/mathlib4", workedProof.Path
	} else if p != "" {
		o, found := a.sourceOrigin(p)
		if !found {
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()
			o = gitRepository(ctx, filepath.Dir(p))
		}
		if rel, ok := relativeTo(o.Root, p); ok {
			repo, file = o.Repository, rel
		}
	}
	local, built := false, false
	if root := d.workspace; root != "" && !d.originalSample && configFile(root) != "" {
		for _, lib := range projectLibraries(root) {
			if strings.EqualFold(lib.Name, "verso") {
				local = true
				break
			}
		}
		if rel, ok := relativeTo(root, d.path); ok {
			module := strings.ReplaceAll(strings.TrimSuffix(rel, ".lean"), "/", ".")
			if site, _ := builtVersoPage(root, d.path, module); site != nil {
				site.Close()
				built = true
			}
		}
	}
	return map[string]any{"repository": repo, "file": file, "local": local, "built": built}, nil
}

// Browsers report iframe load even on a 404 or refused embed. Check the
// publisher's response before replacing a matching chapter with an empty frame.
func checkPublishedPage(r *http.Request) (any, error) {
	var q struct{ URL string }
	if err := decode(r, &q); err != nil {
		return nil, err
	}
	u, err := url.Parse(q.URL)
	if err != nil || !publishedURL(u) {
		return nil, errors.New("Unknown published guide.")
	}
	client := http.Client{Timeout: 10 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 4 || req.URL.Host != u.Host || !publishedURL(req.URL) {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("Couldn’t reach the publisher. Check your connection and retry.")
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 || resp.StatusCode == 410 {
		return map[string]bool{"missing": true}, nil
	}
	if resp.StatusCode != 200 {
		return nil, errors.New("The publisher returned " + resp.Status + ".")
	}
	typ, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	result := map[string]any{"url": u.String()}
	if typ == "application/pdf" && strings.HasSuffix(u.Path, ".pdf") {
		const limit = 12 << 20
		body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if err != nil || len(body) > limit || !bytes.HasPrefix(body, []byte("%PDF-")) {
			return nil, errors.New("Couldn’t read the published PDF.")
		}
		result["pdf"] = body
		return result, nil
	}
	if typ != "text/html" && typ != "application/xhtml+xml" {
		return nil, errors.New("The publisher did not return a reading page.")
	}
	xfo := strings.ToLower(resp.Header.Get("X-Frame-Options"))
	if xfo != "" && xfo != "allowall" {
		result["browserOnly"] = true
	}
	for _, policy := range resp.Header.Values("Content-Security-Policy") {
		for _, directive := range strings.Split(policy, ";") {
			tokens := strings.Fields(directive)
			if len(tokens) > 0 && strings.EqualFold(tokens[0], "frame-ancestors") && !slices.Contains(tokens[1:], "*") {
				result["browserOnly"] = true
			}
		}
	}
	const excerptLimit = 256 << 10
	limit := int64(excerptLimit)
	if u.Fragment != "" {
		limit = 4 << 20
	}
	html, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return nil, err
	}
	result["excerptHTML"] = string(html[:min(len(html), excerptLimit)])
	if u.Fragment != "" {
		if !bytes.Contains(html, []byte(`id="`+u.Fragment+`"`)) && !bytes.Contains(html, []byte("id='"+u.Fragment+"'")) {
			u.Fragment = ""
			result["url"] = u.String()
			result["chapter"] = true
		}
	}
	return result, nil
}
