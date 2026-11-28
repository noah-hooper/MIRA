"""Build the offline readable GRH edition from its pinned source and MIT file manifest."""
import argparse
import collections
import gzip
import hashlib
import json
from pathlib import Path
import re
import tarfile
import zipfile

REVISION = "72fead102f663d5c7a407964a13dc0cf9d977207"
IDENT = r"[^\W\d][\w'’!?₀-₉]*(?:\.[^\W\d][\w'’!?₀-₉]*)*"
DECL = re.compile(r"^(?:@\[[^\]]*\]\s*)*(?:(?:private|public|protected|noncomputable|nonrec|unsafe|partial|local|scoped|mutual)\s+)*(theorem|lemma|def|abbrev|structure|class|inductive|instance|axiom|opaque)\s+("+IDENT+r")")
WORD = re.compile(IDENT)
COMMENT = re.compile(r'/-|-/|--[^\n]*|"(?:\\.|[^"\\])*"', re.S)
BLOCK = re.compile(r'/-|-/')
COMMAND = re.compile(r'^(?:namespace|section|end|open|variable|include|omit|attribute|set_option|noncomputable section|notation|macro|syntax|example|export|initialize|private instance|instance|#\w+)\b')
ROOTS = ["riemannHypothesis","riemannZeta_eq_zero_re","LFunction_ne_zero_of_half_lt_re","LFunction_eq_zero_re","LFunction_eq_zero_re_of_isPrimitive"]
GUIDE = [
 ("span_short_integralRamified_eq_top","A · Short forms span","New.Reduction.ShortAndEnough"),
 ("indexLe_normalizedPoincare","A · Bound the index","New.Reduction.ShortAndEnough"),
 ("enough_forms","B · Enough forms","New.Reduction.ShortAndEnough"),
 ("integral_forms_long","C · Integral forms are long","New.Determinant.Twist.LongForms"),
 ("star_inequality","The main inequality","New.Reduction.MainInequality"),
 ("eventually_abs_primeRemainder_le","Bound the prime remainder","New.Reduction.Zeros.PrimeNumberTheorem"),
 ("eventually_primeRemainder_le_rpow","The one-sided estimate","New.Reduction.OneSidedBound"),
 ("LFunction_ne_zero_of_primeRemainder_le","The nonvanishing criterion","New.Reduction.Zeros.Criterion"),
 ("grh","Nonvanishing in the half-plane","New.Reduction.OneSidedBound"),
 ("zeta_zeros_on_line","Reflect the zeta zeros","New.Main"),
 ("zeros_on_line","Reflect the character zeros","New.Main"),
]
def mask(text):
    """Keep offsets and newlines while dropping nested Lean comments and quoted strings."""
    chars = list(text)
    pos = 0
    while match := COMMENT.search(text,pos):
        start,stop = match.span()
        if match[0] == "/-":
            depth = 1
            while depth and (part := BLOCK.search(text,stop)):
                depth += 1 if part[0] == "/-" else -1
                stop = part.end()
            if depth:
                stop = len(text)
        chars[start:stop] = ["\n" if c == "\n" else " " for c in text[start:stop]]
        pos = stop
    return "".join(chars)

def declarations(source, module):
    original = source.splitlines()
    lines = mask(source).splitlines()
    stack, found, boundaries = [], [], []
    for i,line in enumerate(lines):
        cmd = line.rstrip()
        decl = DECL.match(cmd)
        if decl or COMMAND.match(cmd):
            boundaries.append(i)
        if cmd.startswith("namespace "):
            stack.append(cmd.split()[1])
        elif re.match(r"^(?:noncomputable )?section(?:\s|$)",cmd):
            stack.append("")
        elif re.match(r"^end(?:\s|$)",cmd):
            if stack:
                stack.pop()
        if decl:
            kind, name = decl.groups()
            if kind == "instance" and cmd[decl.end():].lstrip().startswith(("→","where")):
                continue
            prefix = ".".join(x for x in stack if x)
            name = name.removeprefix("_root_.") if name.startswith("_root_.") else ".".join(x for x in (prefix,name) if x)
            found.append((i,name,kind))
    import bisect
    for i,name,kind in found:
        end = (boundaries+[len(lines)])[bisect.bisect_right(boundaries,i)]
        while end>i+1 and not lines[end-1].strip():
            end-=1
        text = "\n".join(lines[i:end])
        depth, start = 0,len(text)
        for m in re.finditer(r":=|[()\[\]{}⦃⦄]",text):
            c=m[0]
            if c==":=" and not depth:
                start=m.end(); break
            if c!=":=":
                depth=max(0,depth+(1 if c in "([{⦃" else -1))
        node={"name":name,"kind":kind,"module":module,"line":i+1,"end":end}
        if i and original[i-1].rstrip().endswith("-/"):
            pos=i-1
            while pos>max(0,i-12) and "/-" not in original[pos] and not original[pos-1].rstrip().endswith("-/"):pos-=1
            if original[pos].lstrip().startswith("/--"):
                node["summary"]=" ".join(x.strip() for x in original[pos:i]).strip()[3:-2].strip()[:850]
        yield node,text[start:]

COMPACT_GUIDE = [
 ("short_forms","A · Short forms","New.Endgame.ShortAndEnough"),
 ("enough_forms","B · Enough forms","New.Endgame.ShortAndEnough"),
 ("integral_forms_long","C · Integral forms are long","New.Endgame.LongForms"),
 ("star_inequality","The main inequality","New.Main"),
 ("eventually_primeError_le_rpow","The one-sided estimate","New.Main"),
 ("grh","Nonvanishing in the half-plane","New.Main"),
 ("zeta_zeros_on_line","Reflect the zeta zeros","New.Main"),
 ("zeros_on_line","Reflect the character zeros","New.Main"),
]

def build(archive,manifest,dest,edition):
    directory = "grh" if edition=="readable" else "grh-compact"
    prefix = directory+"/src/"
    hashes={path:sha for sha,path in (l.strip().split(None,1) for l in manifest.read_text().splitlines())}
    files, nodes, bodies, sources = [],[],[],{}
    dest.mkdir(exist_ok=True,parents=True)
    with tarfile.open(archive) as tar, zipfile.ZipFile(dest/f"grh-{edition}.zip","w",zipfile.ZIP_DEFLATED,compresslevel=8) as z:
        for member in tar:
            if not member.isfile() or '/' not in member.name: continue
            _,p=member.name.split('/',1)
            if not (p.startswith(prefix) and p.endswith(".lean") or p in {directory+"/"+s for s in ("GUIDE.md","INDEX.md","CONTENTS.md","REFERENCES.md","NOTICE","LICENSE","ATTRIBUTION.md","README.md")}): continue
            data=tar.extractfile(member).read()
            if hashlib.sha256(data).hexdigest()!=hashes.get(p):raise ValueError("Source hash mismatch: "+p)
            entry=zipfile.ZipInfo(p,(2026,11,25,0,0,0));z.writestr(entry,data,compress_type=zipfile.ZIP_DEFLATED,compresslevel=8)
            if not p.startswith(prefix):continue
            text=data.decode(); module=p[len(prefix):-5].replace("/",".");sources[module]=text
            imports=re.findall(r"^(?:(?:public|meta|private|all)\s+)*import\s+("+IDENT+")",mask(text),re.M)
            decls=list(declarations(text,module));files.append(dict(name=module,file=p,lines=len(text.splitlines()),size=len(data),imports=imports,declarations=len(decls)))
            for node,body in decls:nodes.append(node);bodies.append(body)
    if len(files)!=(803 if edition=="readable" else 794):raise ValueError("Incomplete readable edition")
    import functools
    imports={f["name"]:f["imports"] for f in files}
    @functools.cache
    def reachable(m):
        ans={m}
        for dep in imports[m]:
            if dep in imports:ans.update(reachable(dep))
        return ans
    by_full=collections.defaultdict(list);by_leaf=collections.defaultdict(list)
    for i,n in enumerate(nodes):
        by_full[n["name"]].append(i);by_leaf[n["name"].split(".")[-1]].append(i)
    for i,(n,body) in enumerate(zip(nodes,bodies)):
        allowed=reachable(n["module"]);refs=set()
        ns=n["name"].split(".")[:-1]
        tokens=set(WORD.findall(body))
        # A projection can follow another declaration, as in D.some_lemma.elim.
        for chain in list(tokens):
            parts=chain.split(".")
            for end in range(2,len(parts)):
                member=parts[end-1]
                if "_" in member or any(c.isupper() for c in member[1:]):
                    tokens.add(".".join(parts[:end]))
        for tok in tokens:
            leaf=tok.rsplit(".",1)[-1]
            if leaf not in by_leaf: continue
            candidates=[]
            for prefix in range(len(ns),-1,-1):
                matches=by_full.get(".".join([*ns[:prefix],tok]),())
                candidates=[j for j in matches if nodes[j]["module"] in allowed and (nodes[j]["module"]!=n["module"] or nodes[j]["line"]<n["line"])]
                if candidates:break
            if not candidates and (len(leaf)>3 and ("_" in leaf or "." in tok or any(c.isupper() for c in leaf[1:]))):
                candidates=[j for j in by_leaf[leaf] if nodes[j]["module"] in allowed and (nodes[j]["module"]!=n["module"] or nodes[j]["line"]<n["line"])]
            if len(candidates)==1:refs.add(candidates[0])
        n["refs"]=sorted(refs)
    guide=[]
    for leaf,title,module in (GUIDE if edition=="readable" else COMPACT_GUIDE)+[(r,r,"Main") for r in ROOTS]:
        hits=[j for j in by_leaf[leaf] if nodes[j]["module"]==module]
        if len(hits)!=1:raise ValueError((module,leaf,hits))
        guide.append(dict(node=hits[0],title=title))
    graph=dict(revision=REVISION,files=files,nodes=nodes,roots=[by_full[r][0] for r in ROOTS],guide=guide)
    with gzip.GzipFile(str(dest/f"grh-{edition}-walk.json.gz"),mode="wb",mtime=0) as gz:
        gz.write(json.dumps(graph,ensure_ascii=False,separators=(",",":")).encode())
    print(f"{len(files)} pinned sources, {len(nodes)} named declarations, {sum(len(n['refs']) for n in nodes)} source-reference candidates")

if __name__=="__main__":
    p=argparse.ArgumentParser();p.add_argument("archive",type=Path);p.add_argument("manifest",type=Path);p.add_argument("destination",type=Path)
    opts=p.parse_args()
    for edition in ("readable","compact"):build(opts.archive,opts.manifest,opts.destination,edition)
