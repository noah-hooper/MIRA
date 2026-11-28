"""Prepare the pinned public GRH explorer assets for a local MIRA build."""
import argparse
from concurrent.futures import ThreadPoolExecutor
import gzip
import hashlib
import json
from pathlib import Path
import tempfile
import time
from urllib.request import Request, urlopen
import zipfile

ROOT = Path(__file__).resolve().parents[1]
SITE = "https://math.mit.edu/~drew/grhexplorer/data/"
REVISION = "72fead1"
EDITION = {"compact": "grh-compact", "readable": "grh"}
INPUTS = ROOT / "packaging" / "grh"
GRAPH = ROOT / "frontend" / "web" / "grh"
INDEX = ROOT / "offline" / "grh-explorer-files.zip"


def atomic_write(target, data):
    target.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(dir=target.parent, delete=False) as handle:
        tmp = Path(handle.name)
        try:
            handle.write(data)
        finally:
            handle.close()
    try:
        tmp.replace(target)
    finally:
        tmp.unlink(missing_ok=True)


def get_part(cache, name, digest, offline):
    target = cache / name
    def checked(data):
        raw = gzip.decompress(data)
        if hashlib.sha256(raw).hexdigest() != digest:
            raise ValueError("The pinned upstream content has changed: " + name)
        return raw
    if target.is_file():
        return checked(target.read_bytes())
    if offline:
        raise FileNotFoundError("Missing verified download in offline cache: " + name)
    for attempt in range(3):
        try:
            req = Request(SITE + name, headers={"User-Agent": "MIRA-explorer-build"})
            with urlopen(req, timeout=45) as response:
                data = response.read(16_777_217)
            if len(data) > 16_777_216:
                raise ValueError("Oversized download: " + name)
            raw = checked(data)
            atomic_write(target, data)
            return raw
        except OSError:
            if attempt == 2:
                raise
            time.sleep(1 + attempt)


def member(archive, name, data):
    info = zipfile.ZipInfo(name, (1980, 1, 1, 0, 0, 0))
    info.external_attr = 0o100644 << 16
    archive.writestr(info, data, zipfile.ZIP_DEFLATED, 6)


def prepare(cache, offline=False):
    pins = {}
    for line in (INPUTS / "inputs.sha256").read_text(encoding="ascii").splitlines():
        digest, name = line.split("  ")
        pins[name] = digest
    def read(name):
        return get_part(cache, name, pins[name], offline)

    with tempfile.TemporaryDirectory(dir=INDEX.parent) as tmp:
        prepared = Path(tmp)
        with zipfile.ZipFile(prepared / INDEX.name, "w") as bundle:
            for path in sorted((INPUTS / "project").rglob("*")):
                if path.is_file():
                    member(bundle, path.relative_to(INPUTS).as_posix(), path.read_bytes())
            for edition, folder in EDITION.items():
                graph_bytes = read(edition + "/graph.json.gz")
                layout_bytes = read(edition + "/layout.json.gz")
                graph = json.loads(graph_bytes)
                if graph["commit"] != REVISION or graph["edition"] != edition:
                    raise ValueError("Unexpected GRH edition.")
                for kind, raw in (("graph", graph_bytes), ("layout", layout_bytes)):
                    (prepared / f"{edition}-{kind}.json.gz").write_bytes(gzip.compress(raw, mtime=0))
                def symbols(item):
                    i, file = item
                    raw = json.loads(read(f"{edition}/src/{i}.json.gz"))
                    relative = "src/" + file["path"] + ".json"
                    selected = {key: raw[key] for key in ("links", "ext")}
                    return edition + "/" + relative, json.dumps(selected, ensure_ascii=False, separators=(",", ":")).encode()
                with ThreadPoolExecutor(max_workers=5) as pool:
                    for name, data in pool.map(symbols, enumerate(graph["files"])):
                        member(bundle, name, data)
                print("Prepared", edition, "edition,", len(graph["files"]), "source files.", flush=True)
        GRAPH.mkdir(parents=True, exist_ok=True)
        for path in prepared.glob("*.gz"):
            path.replace(GRAPH / path.name)
        (prepared / INDEX.name).replace(INDEX)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cache", type=Path, required=True)
    parser.add_argument("--offline", action="store_true")
    args = parser.parse_args()
    prepare(args.cache, args.offline)
