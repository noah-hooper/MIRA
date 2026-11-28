"""Build MIRA's read-only Riemann project index from the pinned source tarball.
The output contains names, locations, byte counts and imports only.
Usage: python packaging/reader-index.py <archive.tar.gz> <output-directory>
"""
import gzip
import json
from pathlib import Path
import re
import sys
import tarfile
import zlib

PIN = "6193bb5ef61846c045c70c51ee05824f910d50cc"
PREFIX = "riemann-hypothesis-solved-" + PIN + "/extracted/lean/src/"
dest = Path(sys.argv[2])
dest.mkdir(parents=True, exist_ok=True)
topics = json.loads((Path(__file__).resolve().parents[1] / "frontend/web/subjects.json").read_text())
terms = {w.replace("-", "") for area in topics for row in [area, *area["children"]] for w in row["terms"].split()}
# This is a source index. Every symbol result is shown with its declaration line.
declaration = re.compile(r"^\s*(?:@\[[^]]*\]\s*)*(?:(?:private|noncomputable|protected|public|unsafe|partial|local)\s+)*(?:theorem|lemma|def|abbrev|structure|class|inductive|axiom|opaque)\s+([\w'!?.]+)", re.M)
word_pat = re.compile(r"[A-Z]?[a-z]+|[A-Z]+(?=[A-Z]|$)")
imports = re.compile(r"^[ \t]*(?:(?:public|meta|all)\s+)*import\s+([^\r\n]+)", re.M)
comments = re.compile(r"/-(?:[^/]|/(?!-))*?-/|--[^\n]*",re.S)
topic_specs = json.loads((Path(__file__).resolve().parents[1] / "frontend/web/map-topics.json").read_text(encoding="utf8"))
topic_patterns = [re.compile(spec[1]) for spec in topic_specs]
rows = []
buckets = [[] for _ in range(32)]
with tarfile.open(sys.argv[1], "r|gz") as archive:
    for item in archive:
        if not item.isfile() or not item.name.startswith(PREFIX) or not item.name.endswith(".lean"):
            continue
        path = item.name[len(PREFIX):]
        text = archive.extractfile(item).read().decode("utf-8")
        # Preserve line numbers while omitting comments from declaration matching.
        if "--" in text or "/-" in text:
            text = comments.sub(lambda m: "\n"*m.group().count("\n"), text)
        mod = path[:-5].replace("/", ".")
        referenced = list(dict.fromkeys(name for match in imports.finditer(text) for name in match[1].split() if re.fullmatch(r"[\w'.]+",name)))
        hints = {}
        last, line = 0, 1
        for m in declaration.finditer(text):
            name = m[1]
            pos = m.start(1)
            line += text.count("\n", last, pos)
            last = pos
            leaf = name.split(".")[-1]
            bucket = zlib.crc32(leaf.encode()) % len(buckets)
            buckets[bucket].append(f"{leaf}\t{mod}\t{line}\n")
            if len(hints)<12:
                parts=[s.lower() for s in word_pat.findall(name)]
                if any(s in terms for s in parts) or any(a+b in terms for a,b in zip(parts,parts[1:])):
                    hints[name]=None
        identifiers = imports.sub("",text).lower().replace("_","")
        topic_mask = sum(1 << i for i, pattern in enumerate(topic_patterns) if pattern.search(identifiers))
        lines = text.count("\n") + int(bool(text) and not text.endswith("\n"))
        rows.append((mod,item.size," ".join(referenced)," ".join(hints),lines,len(list(declaration.finditer(text))),topic_mask))
if len(rows)!=175187:
    raise ValueError(f"unexpected module count: {len(rows)}")
def save(path,lines):
    with path.open("wb") as file, gzip.GzipFile(fileobj=file,mode="wb",mtime=0,compresslevel=6) as out:
        for line in lines:
            out.write(line.encode())
save(dest/"modules.gz",("\t".join(map(str,r))+"\n" for r in sorted(rows)))
for i,lines in enumerate(buckets):
    save(dest/f"names-{i:02}.gz",sorted(lines))
print(len(rows), "modules;",sum(map(len,buckets)),"declaration locations")
