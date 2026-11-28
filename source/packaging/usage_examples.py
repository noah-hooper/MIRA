"""Index up to three proved use sites per bundled theorem from Lean's .ilean references.

Run with a mathlib source tree and a directory containing the matching .ileans.
The theorem ordinals refer to the exact proof-catalog.tsv.gz alongside the output.
"""
import argparse
import gzip
import hashlib
import json
from pathlib import Path

offline = Path(__file__).resolve().parents[1] / "offline"

def build(source, indexes):
    catalog = (offline / "proof-catalog.tsv.gz").read_bytes()
    proofs, by_name, by_module = [], {}, {}
    for line in gzip.decompress(catalog).decode().splitlines():
        fields = line.split("\t")
        if fields[0] == "M":
            module = fields[1]
            by_module[module] = []
            continue
        _, name, start, decl_line, end, _ = fields
        i = len(proofs)
        by_name[name] = i
        proofs.append((module, name, int(decl_line)-1, int(end)-1))
        by_module[module].append((int(decl_line)-1, i))
    picks, seen = {}, set()
    for path in sorted(indexes.rglob("*.ilean")):
        record = json.loads(path.read_bytes())
        module = record.get("module")
        if module not in by_module or module in seen:
            continue
        seen.add(module)
        if not by_module[module]:
            continue
        local = dict((proofs[i][1],i) for _,i in by_module[module])
        for ident, refs in record["references"].items():
            key = json.loads(ident).get("c",{})
            target = by_name.get(key.get("n"))
            if target is None or key.get("m") != proofs[target][0]:
                continue
            for use in refs.get("usages", []):
                if len(use)<5 or use[0]!=use[2] or use[3]<=use[1]:
                    continue
                owner = local.get(use[4])
                if owner is None:
                    continue
                _, name, start, end = proofs[owner]
                if owner==target or not start<=use[0]<=end:
                    continue
                rank=(module==proofs[target][0], max(0,end-start-24), abs(end-start-5), owner, use[0], use[1])
                choices=picks.setdefault(target,[])
                if any(v[1]==owner for v in choices):continue
                if len(choices)<3 or rank<choices[-1][0]:
                    choices.append((rank,owner,use[0],use[1],use[3]))
                    choices.sort()
                    del choices[3:]
    missing=set(by_module)-seen
    if missing:
        raise RuntimeError(f"Missing {len(missing)} module indexes, including {sorted(missing)[:5]}")
    modules={proofs[i][0] for i in picks}
    modules.update(proofs[c[1]][0] for group in picks.values() for c in group)
    with gzip.GzipFile(str(offline/"usage-examples.tsv.gz"),"wb",mtime=0) as out:
        out.write(("index\t"+hashlib.sha256(catalog).hexdigest()+"\n").encode())
        for module in sorted(modules):
            code=(source/(module.replace(".","/")+".lean")).read_bytes().replace(b"\r\n",b"\n")
            out.write(f"M\t{module}\t{hashlib.sha256(code).hexdigest()}\n".encode())
        for i, choices in sorted(picks.items()):
            for _,owner,line,column,end in choices:
                out.write(f"{i}\t{owner}\t{line}\t{column}\t{end}\n".encode())
    print(f"{sum(map(len,picks.values()))} Lean reference locations for {len(picks)} theorem names across {len(seen)} modules.")

if __name__=="__main__":
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source",type=Path)
    parser.add_argument("indexes",type=Path)
    args=parser.parse_args()
    build(args.source,args.indexes)
