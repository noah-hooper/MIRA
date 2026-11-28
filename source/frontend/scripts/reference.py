"""Refresh the readable offline edition of the official, versioned Lean manual."""
import concurrent.futures
import gzip
import json
import base64
from functools import lru_cache
from html import escape
from urllib.parse import urlencode
import re
import sys
import time
import urllib.request
from pathlib import Path
from urllib.parse import urljoin, urlsplit
from lxml import html

VERSION = "4.36.0"
BASE = "https://lean-lang.org/doc/reference/" + VERSION + "/"
OUT = Path(__file__).resolve().parents[1] / "web"
CACHE = Path(sys.argv[1]) if len(sys.argv) > 1 else Path("/tmp/mira-reference-" + VERSION)
CACHE.mkdir(parents=True, exist_ok=True)

def fetch(url):
    dest = CACHE / (url[len(BASE):].strip('/').replace('/', '__') + ".html")
    if dest.exists():
        return dest.read_bytes()
    for i in range(3):
        try:
            with urllib.request.urlopen(url, timeout=40) as f:
                data = f.read()
            dest.write_bytes(data)
            return data
        except OSError:
            if i == 2:
                raise
            time.sleep(i + 1)

HIDDEN = {"hover-info","permalink-widget","local-contents","tactic-state","narrow-only","error-example-tab-list"}
TAGS = set("section div span a h1 h2 h3 h4 h5 h6 p pre code ul ol li dl dt dd table thead tbody tr td th strong em i b sub sup blockquote figure figcaption details summary".split())
INDEX_TAGS = set("h1 h2 h3 h4 h5 h6 p pre dt td figcaption summary".split())
EXTERNAL_SECTIONS = {"releases","find","the-index","search","static","-verso-data"}

@lru_cache(maxsize=8)
def image_resource(url):
    # These three screenshots are part of the pinned official manual.
    data=fetch(url)
    if not data.startswith(b"\x89PNG\r\n\x1a\n"):
        raise ValueError("Invalid manual screenshot")
    return base64.b64encode(data).decode("ascii")

def screenshot(base,e):
    url=urljoin(base,e.get("src",""))
    if not re.fullmatch(re.escape(BASE)+r"static/screenshots/[a-z0-9-]+\.png",url):
        return escape(e.get("alt",""))
    return '<img alt="'+escape(e.get("alt",""),quote=True)+'" src="data:image/png;base64,'+image_resource(url)+'">'

def diagram(e):
    # Rebuild a static image from the graphic primitives in the archived figure.
    from lxml import etree
    allowed={"svg","g","path","text","tspan"}
    attrs={"d","x","y","dx","dy","fill","stroke","stroke-width","stroke-linejoin","stroke-linecap","transform","font-family","font-size","text-anchor","dominant-baseline","viewbox"}
    def copy(n):
        if n.tag not in allowed: return None
        out=etree.Element(n.tag)
        for k,v in n.attrib.items():
            if k in attrs and "url(" not in v:
                out.set("viewBox" if k=="viewbox" else k,v)
        out.text=n.text
        for child in n:
            c=copy(child)
            if c is not None: out.append(c)
        return out
    root=copy(e)
    root.set("xmlns","http://www.w3.org/2000/svg")
    return '<img alt="Diagram from the Lean reference" src="data:image/svg+xml;base64,'+base64.b64encode(etree.tostring(root)).decode("ascii")+'">'

def extract(url):
    tree = html.fromstring(fetch(url))
    main = tree.xpath('//div[@class="content-wrapper"]/section')
    if not main:
        raise ValueError("No manual content at " + url)
    main = main[0]
    links = set()
    base_tag = tree.xpath('//base/@href')
    base = urljoin(url, base_tag[0]) if base_tag else url
    for href in tree.xpath('//a/@href'):
        dest = urlsplit(urljoin(base, href))
        page = dest.scheme + "://" + dest.netloc + dest.path
        if not page.startswith(BASE) or not page.endswith("/") or dest.query:
            continue
        if page[len(BASE):].split('/')[0] in ('releases','find','the-index','search','static','-verso-data',''):
            continue
        links.add(page)
    # All HTML is rebuilt from a small vocabulary. Never carry event handlers,
    # inline styles, external scripts, or the interactive hover DOM into the book.
    for el in main.xpath('.//nav|.//script|.//style|.//button|.//input|.//*[@aria-hidden="true"]'):
        el.drop_tree()
    for el in list(main.iterdescendants()):
        if el.getparent() is not None and set((el.get("class") or "").split()) & HIDDEN:
            el.drop_tree()
    blocks = []
    def visit(e):
        if not isinstance(e.tag, str):
            return ""
        tag = e.tag
        css = set((e.get("class") or "").split())
        if tag == "img":
            return screenshot(base, e)
        if tag == "svg":
            return diagram(e)
        text = "".join(e.itertext()) if tag in INDEX_TAGS or "block" in css and tag=="code" else ""
        if text.strip():
            chunks = " ".join(text.split())
            category = "h" if tag.startswith("h") else "code" if tag in {"pre","code"} else "p"
            blocks.append([category, chunks])
        inside = escape(e.text or "") + "".join(visit(child) + escape(child.tail or "") for child in e)
        attrs = ""
        if tag == "a":
            url = urlsplit(urljoin(base,e.get("href","")))
            address = url.scheme+"://"+url.netloc+url.path
            category = address[len(BASE):].split("/")[0]
            if address.startswith(BASE) and address.endswith("/") and not url.query and category not in EXTERNAL_SECTIONS:
                href = "#"+urlencode({"page":address[len(BASE):],"at":url.fragment})
                attrs = ' href="'+escape(href, quote=True)+'"'
            elif url.scheme == "https" and url.netloc:
                attrs = ' href="'+escape(url.geturl(),quote=True)+'" target="_blank" rel="noopener noreferrer"'
            else:
                tag = "span"
        if "math" in css:
            tag = "span"
            attrs += ' class="formula"'
            if "display" in css or "block" in css:
                attrs+=' data-display="true"'
        elif tag == "code" and "block" in css:
            tag="pre"
            attrs+=' class="lean-code"'
        elif "namedocs" in css:
            attrs+=' class="declaration"'
        elif "signature" in css:
            attrs+=' class="signature"'
        elif "lean-output" in css:
            attrs+=' class="lean-output"'
        elif "label" in css and tag=="span":
            attrs+=' class="item-kind"'
        elif tag=="span":
            for family in ("comment","keyword","sort","string","literal","nonterminal"):
                if family in css:
                    attrs+=' class="tok-'+family+'"'
                    break
        if e.get("id"):
            attrs+=' id="ref-'+escape(e.get("id"),quote=True)+'"'
        if tag not in TAGS or tag in {"div","span","section"} and not attrs:
            return inside
        return "<"+tag+attrs+">"+inside+"</"+tag+">"
    content = visit(main)
    title = main.xpath('string((.//h1|.//h2)[1])').strip() or tree.findtext("head/title")
    return {'path':url[len(BASE):], 'title':' '.join(title.split()), 'blocks':blocks, 'html':content}, links

if __name__ == "__main__":
    pages, pending, visited = [], {BASE}, set()
    with concurrent.futures.ThreadPoolExecutor(max_workers=12) as pool:
        while pending:
            batch = sorted(pending)
            visited.update(batch)
            pending = set()
            for page, links in pool.map(extract, batch):
                pages.append(page)
                pending.update(links - visited)
            print("Indexed", len(pages), "pages.", flush=True)
    pages.sort(key=lambda page: page['path'])
    payload = json.dumps({'version':VERSION, 'base':BASE, 'pages':pages}, ensure_ascii=False, separators=(',',':')).encode()
    (OUT / "reference.json.gz").write_bytes(gzip.compress(payload, mtime=0))
    print(len(pages), "pages;",len(payload),"bytes")
