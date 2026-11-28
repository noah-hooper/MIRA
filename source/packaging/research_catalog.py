"""Create the three discovery collections from their public source records.

Arguments: site_papers.json, the community Lean projects page, the Reservoir mathlib
dependents page, and mathlib's scripts/downstream_repos.yml. Reservoir publishes the
full paginated list inside the site's module-preload data; read its literal array.
"""
import argparse
import gzip
from html.parser import HTMLParser
import json
from pathlib import Path
import re
from urllib.parse import urljoin
from urllib.request import Request, urlopen

class ProjectCards(HTMLParser):
    def __init__(self):
        super().__init__()
        self.heading = False
        self.name = ""
        self.rows = []
    def handle_starttag(self, tag, attrs):
        a = dict(attrs)
        if tag == "h5" and "card-title" in a.get("class",""):
            self.heading = True
            self.name = ""
        if tag == "a" and self.name and "card-link" in a.get("class",""):
            self.rows.append((self.name.strip(), a["href"]))
            self.name = ""
    def handle_endtag(self, tag):
        if tag == "h5":
            self.heading = False
    def handle_data(self, data):
        if self.heading:
            self.name += data

def live_dependents(page):
    bundles = dict.fromkeys(re.findall(r'href="(/_nuxt/[^"]+\.js)"', page))
    for url in bundles:
        try:
            req = Request(urljoin("https://reservoir.lean-lang.org",url),headers={"User-Agent":"MIRA Lean directory builder"})
            data = urlopen(req,timeout=30).read(8 << 20).decode(errors="ignore")
        except OSError:
            continue
        base = data.find('owner:"leanprover-community",fullName:"leanprover-community/mathlib"')
        if base < 0:
            continue
        start = data.index("dependents:[",base)+len("dependents:[")
        deps = re.findall(r'fullName:"([^"]+)"',data[start:data.index("]",start)])
        if deps: return deps
    raise RuntimeError("The Reservoir dependents data format changed.")

def main():
    parser=argparse.ArgumentParser(description=__doc__)
    for arg in ["papers","community","reservoir","downstream"]:
        parser.add_argument(arg,type=Path)
    parser.add_argument("--dependent-list",type=Path,help="Use an already extracted complete set from this snapshot")
    args=parser.parse_args();d=json.loads(args.papers.read_bytes());records=[]
    for p in d["papers"]:
        records.append(dict(id="paper:"+p["id"],family="Papers",title=p["title"],authors=", ".join(p["authors"]),tags=", ".join(p.get("tags",[])),url=p["abs_url"],code=p.get("repo") or "",date=p.get("published","")))
    cards=ProjectCards();cards.feed(args.community.read_text())
    paths={}
    for item in re.split(r"(?m)^- github: ",args.downstream.read_text())[1:]:
        sub=re.search(r"(?m)^  path: (.+)$",item)
        if sub: paths[item.splitlines()[0].strip().lower()]=sub[1].strip()
    for title,repo in cards.rows:
        records.append(dict(id="community:"+repo.split("github.com/")[-1].lower(),family="Community",title=title,url="https://leanprover-community.github.io/lean_projects.html",code=repo,subdir=paths.get(repo.lower(),"")))
    deps=json.loads(args.dependent_list.read_bytes()) if args.dependent_list else live_dependents(args.reservoir.read_text())
    source={"date":d["generated"],"records":records,"dependents":deps}
    target=Path(__file__).resolve().parents[1]/"offline"/"proof-directories.json.gz"
    target.write_bytes(gzip.compress(json.dumps(source,separators=(",",":"),ensure_ascii=False).encode(),mtime=0))
    print(f"{len(d['papers'])} papers, {len(cards.rows)} community projects, {len(deps)} mathlib dependents")

if __name__=="__main__":main()
