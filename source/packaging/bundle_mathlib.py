"""Reconstruct MIRA's mathlib source bundle from the nine locked upstream repositories."""
from concurrent.futures import ThreadPoolExecutor
import hashlib
import json
from pathlib import Path, PurePosixPath
import re
import shutil
import tarfile
from tempfile import NamedTemporaryFile
from urllib.request import Request, urlopen
import zipfile

ROOT = Path(__file__).resolve().parents[1]
TREE = "3c3b9078afe6da57e9188657c6903955b5397aa240e43c4356e89064cc1b771f"
COUNT = 10383
EXPANDED = 118153258


def bundle_digest(path):
    tree = hashlib.sha256()
    with zipfile.ZipFile(path) as archive:
        entries = archive.infolist()
        if len(entries) != COUNT or sum(e.file_size for e in entries) != EXPANDED:
            raise ValueError("Unexpected mathlib bundle size or file count.")
        for item in sorted(entries, key=lambda item: item.filename):
            if item.file_size > 3_000_000:
                raise ValueError("Unexpected mathlib member size.")
            tree.update(item.filename.encode() + b"\0" + hashlib.sha256(archive.read(item)).digest())
    if tree.hexdigest() != TREE:
        raise ValueError("The bundled mathlib contents do not match the pinned source tree.")
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def build_bundle(cache, output, offline=False):
    if output.is_file():
        return bundle_digest(output)
    packages = json.loads((ROOT / "offline/lake-manifest.json").read_text(encoding="utf-8"))["packages"]
    cache.mkdir(parents=True, exist_ok=True)
    def download(pkg):
        name, url, rev = (pkg[k] for k in ("name", "url", "rev"))
        if not re.fullmatch(r"[A-Za-z0-9_.-]+", name) or not re.fullmatch(r"[0-9a-f]{40}", rev):
            raise ValueError("Invalid package identity in lockfile.")
        repo = re.fullmatch(r"https://github\.com/([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+?)(?:\.git)?",url)
        if not repo:
            raise ValueError("Unexpected package host in lockfile.")
        target = cache / (name + "-" + rev + ".tar.gz")
        if not target.is_file():
            if offline:
                raise FileNotFoundError("Missing cached package: " + name)
            req = Request("https://codeload.github.com/" + repo[1] + "/tar.gz/" + rev, headers={"User-Agent":"MIRA-source-build"})
            with NamedTemporaryFile(dir=cache, delete=False) as temp:
                tmp = Path(temp.name)
                try:
                    with urlopen(req, timeout=100) as src:
                        shutil.copyfileobj(src, temp)
                    temp.close()
                    tmp.replace(target)
                finally:
                    temp.close()
                    tmp.unlink(missing_ok=True)
        return name, target
    with ThreadPoolExecutor(max_workers=4) as pool:
        sources = list(pool.map(download, packages))
    output.parent.mkdir(parents=True, exist_ok=True)
    with NamedTemporaryFile(dir=output.parent, delete=False) as temp:
        stage = Path(temp.name)
    try:
        with zipfile.ZipFile(stage, "w") as archive:
            for name, path in sources:
                with tarfile.open(path, "r:gz") as tar:
                    for item in tar:
                        if not item.isfile():
                            continue
                        _, sep, rel = item.name.partition("/")
                        if not sep or not rel or ".." in PurePosixPath(rel).parts or "\\" in rel or rel.startswith("/"):
                            raise ValueError("Invalid upstream source path.")
                        data = tar.extractfile(item)
                        with data:
                            entry = zipfile.ZipInfo(name + "/" + rel)
                            entry.create_system = 3
                            entry.external_attr = (item.mode | 0o100000) << 16
                            archive.writestr(entry, data.read(), zipfile.ZIP_DEFLATED, 6)
        digest = bundle_digest(stage)
        stage.replace(output)
        return digest
    finally:
        stage.unlink(missing_ok=True)
