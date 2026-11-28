package main

import (
	"bytes"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"
)

const mathlibDocs = "https://leanprover-community.github.io/mathlib4_docs/"

// doc-gen4 puts its navigation tree in a child iframe. A sandboxed child
// cannot navigate an ancestor. Relay the selected link to the page that owns
// the sidebar, on a separate loopback origin with no editor API or files.
type mathlibPreview struct {
	mu     sync.Mutex
	server *http.Server
	base   string
}

func (p *mathlibPreview) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.server != nil {
		_ = p.server.Close()
		p.server = nil
		p.base = ""
	}
}

func (p *mathlibPreview) start(editorHost string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.server != nil {
		return p.base, nil
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	host := ln.Addr().String()
	prefix := "/" + randomID() + "/mathlib4_docs/"
	p.base = "http://" + host + prefix
	p.server = &http.Server{Handler: mathlibPages(host, editorHost, prefix, http.DefaultTransport), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 45 * time.Second}
	go p.server.Serve(ln)
	return p.base, nil
}

func mathlibPages(host, editorHost, prefix string, transport http.RoundTripper) http.Handler {
	client := http.Client{Transport: transport, Timeout: 30 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 4 || !strings.HasPrefix(req.URL.String(), mathlibDocs) {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rel, ok := strings.CutPrefix(r.URL.Path, prefix)
		// Some generated asset URLs contain a repeated slash before declarations/.
		rel = strings.TrimLeft(rel, "/")
		if r.Host != host || !ok || (r.Method != "GET" && r.Method != "HEAD") || strings.ContainsAny(rel, "\\%\x00\r\n") || (rel != "" && path.Clean(rel) != rel) || strings.HasPrefix(rel, "/") || rel == ".." || strings.HasPrefix(rel, "../") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if rel == "mira-navigation.js" {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			io.WriteString(w, mathlibNavigation)
			return
		}
		dest, _ := url.Parse(mathlibDocs)
		dest.Path += rel
		dest.RawQuery = r.URL.RawQuery
		if rel != "" && !strings.HasSuffix(rel, ".html") {
			http.Redirect(w, r, dest.String(), http.StatusTemporaryRedirect)
			return
		}
		req, err := http.NewRequestWithContext(r.Context(), r.Method, dest.String(), nil)
		if err != nil {
			http.Error(w, "Invalid documentation page.", 400)
			return
		}
		resp, err := client.Do(req)
		if err != nil {
			http.Error(w, "Could not reach Mathlib documentation. Reload to try again.", 502)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			http.Error(w, resp.Status, resp.StatusCode)
			return
		}
		typ, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		if typ != "text/html" || resp.Header.Get("X-Frame-Options") != "" || strings.Contains(strings.ToLower(strings.Join(resp.Header.Values("Content-Security-Policy"), ";")), "frame-ancestors") {
			http.Error(w, "This page must be opened at the publisher.", 403)
			return
		}
		const limit = 32 << 20
		body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if err != nil || len(body) > limit {
			http.Error(w, "Could not load this documentation page.", 502)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'self' https://leanprover-community.github.io; script-src 'self' 'unsafe-inline' https://leanprover-community.github.io https://cdn.jsdelivr.net https://cdnjs.cloudflare.com; style-src 'self' 'unsafe-inline' https://leanprover-community.github.io https://cdnjs.cloudflare.com; font-src 'self' data: https://cdnjs.cloudflare.com https://cdn.jsdelivr.net https://leanprover-community.github.io; img-src 'self' data: https:; frame-src 'self'; frame-ancestors 'self' http://"+editorHost+"; object-src 'none'; base-uri 'self'; form-action 'self'")
		if rel == "navbar.html" {
			w.Header().Set("Cache-Control", "private, max-age=300")
		}
		if r.Method == "HEAD" {
			return
		}
		script := []byte("<script src=\"" + prefix + "mira-navigation.js\"></script>")
		if i := bytes.Index(body, []byte("<head>")); i >= 0 {
			i += len("<head>")
			w.Write(body[:i])
			w.Write(script)
			w.Write(body[i:])
		} else {
			w.Write(body)
			w.Write(script)
		}
	})
}

const mathlibNavigation = `(() => {
 const base = new URL(".",document.currentScript.src).href;
 if (location.pathname === new URL("navbar.html",base).pathname) {
   document.addEventListener("click", event => {
     const link=event.target.closest?.("a[href]");
     if(!link || event.button!==0 || !link.href.startsWith(base))return;
     event.preventDefault();
     parent.postMessage({type:"mathlib-sidebar",href:link.href}, location.origin);
   });
   return;
 }
 document.addEventListener("click",event=>{
   const link=event.target.closest?.("a[href]");
   if(event.defaultPrevented || !link || link.protocol!=="https:")return;
   const published="https://leanprover-community.github.io/mathlib4_docs/";
   if(link.href.startsWith(published)){
     event.preventDefault();location.assign(base+link.href.slice(published.length));return;
   }
   if(event.isTrusted && event.button===0){
     event.preventDefault();parent.postMessage({type:"mathlib-link",href:link.href},"*");
   }
 });
 window.addEventListener("message",event=>{
   const sidebar=document.querySelector("iframe.navframe");
   if(event.origin===location.origin && sidebar && event.source===sidebar.contentWindow &&
      event.data?.type==="mathlib-sidebar" && typeof event.data.href==="string" && event.data.href.startsWith(base)){
     location.assign(event.data.href);
   }
 });
 const report=()=>parent.postMessage({type:"mathlib-page",path:location.href.slice(base.length),title:document.title,
   passage:(document.querySelector("main")?.innerText||"").slice(0,12500)},"*");
 document.addEventListener("DOMContentLoaded",report,{once:true});
 window.addEventListener("hashchange",report);
 report();
})();`

func (a *app) publishedPage(r *http.Request) (any, error) {
	value, err := checkPublishedPage(r)
	if err != nil {
		return nil, err
	}
	info, ok := value.(map[string]any)
	if !ok {
		return value, nil
	}
	address, _ := info["url"].(string)
	if strings.HasPrefix(address, mathlibDocs) && info["browserOnly"] != true {
		base, err := a.mathlibDocs.start(r.Host)
		if err != nil {
			return nil, errors.New("Could not open the Mathlib documentation preview.")
		}
		info["frameURL"] = base + strings.TrimPrefix(address, mathlibDocs)
	}
	return value, nil
}
