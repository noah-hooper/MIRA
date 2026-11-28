"""Build MIЯA's search index from the pinned mathlib compiler output and Reservoir data.

Usage: python3 packaging/proof_catalog.py MATHLIB_DIR RESERVOIR_INDEX_TARBALL
Compile Mathlib, Archive and Counterexamples (including .ilean files) first.
"""
import argparse
import gzip
import json
import re
import tarfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
identifier = re.compile(r"(?:[^\W\d]|_)[\w'!?]*(?:\.(?:[^\W\d]|_)[\w'!?]*)*\Z")
declaration = re.compile(r"\b(?:theorem|lemma)\s+(?:«[^»]+»\.)?$")
field_space = re.compile(r"\s+")


def compact(text, limit):
    return field_space.sub(" ", text).strip()[:limit]


def proof_records(mathlib):
    compiled = mathlib / ".lake/build/lib/lean"
    for family in ["Mathlib", "Archive", "Counterexamples"]:
        for path in sorted([mathlib / (family + ".lean"), *(mathlib / family).rglob("*.lean")]):
            rel = path.relative_to(mathlib)
            record = json.loads((compiled / rel.with_suffix(".ilean")).read_bytes())
            module = ".".join(rel.with_suffix("").parts)
            if record["module"] != module:
                raise ValueError(module)
            yield ["M", module]
            lines = path.read_text().split("\n")
            for name, pos in sorted(record["decls"].items()):
                if not identifier.fullmatch(name) or name.startswith(("_private.", "_aux.")):
                    continue
                start, _, end, _, line, column, _, _ = pos
                if not 0 <= start <= line <= end < len(lines):
                    continue  # Compiler-generated declarations may point into another file.
                # LSP columns count UTF-16 code units even when astral symbols precede the name.
                before = lines[line].encode("utf-16-le")[:column * 2].decode("utf-16-le")
                head = "\n".join([*lines[max(start, line - 3):line], before])
                if not declaration.search(head):
                    continue
                comment = "\n".join(lines[start:line+1]).strip()
                doc = comment.split("-/", 1)[0][3:] if comment.startswith("/--") else ""
                yield ["T", name, str(start+1), str(line+1), str(end+1), compact(doc, 155)]


def registry_rows(archive):
    metadata, builds = {}, {}
    with tarfile.open(archive, "r|gz") as stream:
        for file in stream:
            parts = file.name.split("/")
            if len(parts) != 4 or not file.isfile():
                continue
            key = tuple(parts[1:3])
            if parts[3] == "metadata.json":
                metadata[key] = json.load(stream.extractfile(file))
            elif parts[3] == "builds.json":
                records = json.load(stream.extractfile(file))
                builds[key] = records.get("data", []) if isinstance(records, dict) else records
    for key, package in sorted(metadata.items()):
        source = next((s for s in package.get("sources", []) if s.get("host") == "github"), {})
        repo = source.get("gitUrl", "")
        if not re.fullmatch(r"https://github\.com/[\w.-]+/[\w.-]+(?:\.git)?", repo):
            continue
        # One witnessed success per toolchain, most recent first. Use the exact revision.
        seen = {}
        for build in sorted(builds.get(key, []), key=lambda b:b.get("runAt",""), reverse=True):
            tc, revision = build.get("toolchain", ""), build.get("revision", "")
            if build.get("built") is True and re.fullmatch(r"[0-9a-f]{40}", revision):
                seen.setdefault(tc, revision)
        yield dict(owner=package["owner"], name=package["name"], description=compact(package.get("description") or "", 270),
                   repository=repo, defaultToolchain=next(iter(seen), ""), builds=seen)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mathlib", type=Path)
    parser.add_argument("registry", type=Path)
    args = parser.parse_args()
    out = ROOT / "offline"
    with (out / "proof-catalog.tsv.gz").open("wb") as raw, gzip.GzipFile(fileobj=raw, mode="wb", mtime=0, compresslevel=8) as z:
        total = 0
        for row in proof_records(args.mathlib):
            z.write(("\t".join(row) + "\n").encode())
            total += row[0] == "T"
    packages = list(registry_rows(args.registry))
    data = json.dumps(packages, ensure_ascii=False, separators=(",", ":")).encode()
    (out / "proof-packages.json.gz").write_bytes(gzip.compress(data, compresslevel=8, mtime=0))
    print(f"{total:,} theorems and lemmas, {len(packages):,} packages")


if __name__ == "__main__":
    main()
