"""Build MIRA for the current desktop platform using pinned, verified dependencies."""
import argparse
import hashlib
import io
from pathlib import Path
import platform
import shutil
import struct
import subprocess
import sys
import tarfile
import tempfile
from urllib.request import Request, urlopen
import zipfile

ROOT = Path(__file__).resolve().parent
SRC = ROOT / "source"
FRONT = SRC / "frontend"
sys.dont_write_bytecode = True
sys.path.insert(0, str(SRC / "packaging"))
from bundle_mathlib import build_bundle
from grh_explorer import prepare as prepare_explorer

ELAN = {
    ("Windows","amd64"): ("x86_64-pc-windows-msvc.zip","63f50605424284927799702347e2bdbd99d017b9d80ae083c65ee2189c4caf75"),
    ("Linux","amd64"): ("x86_64-unknown-linux-gnu.tar.gz","0e8250aa2be86c7af929ade68db617af9edc8b9ccf6eaf5ece228250d0d032e2"),
    ("Linux","arm64"): ("aarch64-unknown-linux-gnu.tar.gz","45cde3006f82f98804c94cf2ca4949d117060a5f3cc8afa62f523759947ee21f"),
    ("Darwin","amd64"): ("x86_64-apple-darwin.tar.gz","a5123096d662216ceaf69d68d6bbabb118c024d20d270bf0d639a830dd4ff97e"),
    ("Darwin","arm64"): ("aarch64-apple-darwin.tar.gz","27af24edeace839730e8c9119783f12d5f694327d4771605021ca09db1ab0a87"),
}

def command(*args, cwd=SRC):
    subprocess.run(list(map(str,args)), cwd=cwd, check=True)

def elan_binary(cache, system, arch, offline):
    suffix, digest = ELAN[system,arch]
    name = "elan-" + suffix
    target = cache / name
    if target.is_file():
        data = target.read_bytes()
    else:
        if offline:
            raise FileNotFoundError("Missing cached Elan archive: " + name)
        req = Request("https://github.com/leanprover/elan/releases/download/v4.4.0/" + name,
                      headers={"User-Agent":"MIRA-source-build"})
        with urlopen(req, timeout=90) as response:
            data = response.read(20_000_001)
    if hashlib.sha256(data).hexdigest() != digest:
        raise ValueError("Elan archive checksum mismatch.")
    if not target.is_file():
        with tempfile.NamedTemporaryFile(dir=cache,delete=False) as tmp:
            tmp.write(data)
        Path(tmp.name).replace(target)
    if system == "Windows":
        with zipfile.ZipFile(io.BytesIO(data)) as archive:
            return archive.read("elan-init.exe")
    with tarfile.open(fileobj=io.BytesIO(data), mode="r:gz") as archive:
        item = next(m for m in archive if m.isfile() and m.name in ("elan-init","./elan-init"))
        return archive.extractfile(item).read()

def windows_icon(cache, arch):
    png = (FRONT / "web/icon.png").read_bytes()
    width,height = struct.unpack(">II",png[16:24])
    assert (width,height)==(256,256)
    ico = cache / "mira.ico"
    ico.write_bytes(struct.pack("<HHHBBBBHHII",0,1,1,0,0,0,0,1,32,len(png),22)+png)
    command("go","run","-mod=readonly","github.com/akavel/rsrc","-arch",arch,"-ico",ico,
            "-o",SRC/f"mira_windows_{arch}.syso")

def build(args):
    system=platform.system()
    arch={"x86_64":"amd64","amd64":"amd64","arm64":"arm64","aarch64":"arm64"}.get(platform.machine().lower())
    if (system,arch) not in ELAN:
        raise SystemExit("Supported builds are Windows x64, macOS x64/arm64 and Linux x64/arm64.")
    npm=shutil.which("npm.cmd" if system=="Windows" else "npm")
    if not npm or not shutil.which("go"):
        raise SystemExit("Install Go and Node.js with npm, then run the build again.")
    cache=args.cache.expanduser().resolve()
    cache.mkdir(parents=True,exist_ok=True)
    prepare_explorer(args.explorer_cache or cache/"explorer",args.offline)
    archive=cache/"mathlib.zip"
    digest=build_bundle(cache/"packages",archive,args.offline)
    elan=elan_binary(cache,system,arch,args.offline)
    command(npm,"ci","--ignore-scripts","--no-audit","--no-fund",*(["--offline"] if args.offline else []),cwd=FRONT)
    command(npm,"test",cwd=FRONT)
    command(npm,"run","build",cwd=FRONT)
    command("go","mod","verify")
    if system=="Windows":
        windows_icon(cache,arch)
    if args.test:
        command("go","test","-mod=readonly","-trimpath","-buildvcs=false","./...")
    dist=ROOT/"dist"
    dist.mkdir(exist_ok=True)
    suffix=".exe" if system=="Windows" else ""
    with tempfile.TemporaryDirectory(prefix=".mira-",dir=dist) as tmp:
        stage=Path(tmp)
        tool_dir=stage/"tools";tool_dir.mkdir()
        flags="-s -w -X main.bundleSHA="+digest+(" -H=windowsgui" if system=="Windows" else "")
        command("go","build","-mod=readonly","-trimpath","-buildvcs=false","-ldflags",flags,"-o",stage/("MIRA"+suffix),".")
        (tool_dir/("elan"+suffix)).write_bytes(elan)
        (tool_dir/("elan"+suffix)).chmod(0o755)
        shutil.copyfile(archive,tool_dir/"mathlib.zip")
        for name in ("LICENSE","THIRD_PARTY.md","SECURITY.md"):
            shutil.copyfile(ROOT/name,stage/name)
        license_dir=stage/"licenses"
        shutil.copytree(SRC/"notices",license_dir/"notices")
        shutil.copytree(SRC/"web/licenses",license_dir/"web")
        infoview=SRC/"web/vendor/lean-infoview"
        for name in ("LICENSE-Apache-2.0.txt","NOTICE.txt","Third-party-licenses.txt"):
            shutil.copyfile(infoview/name,license_dir/("lean-infoview-"+name))
        dest=dist/"MIRA"
        # Publish each file only after the executable, assets and notices have built successfully.
        for f in stage.rglob("*"):
            if f.is_file():
                out=dest/f.relative_to(stage);out.parent.mkdir(parents=True,exist_ok=True);f.replace(out)
    print("Built",dest/("MIRA"+suffix))

if __name__=="__main__":
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cache",type=Path,default=ROOT/".build",help="Directory for verified build downloads.")
    parser.add_argument("--explorer-cache",type=Path,help="Use an existing upstream GRH data cache.")
    parser.add_argument("--offline",action="store_true",help="Reuse a prepared data cache, npm cache and Go modules.")
    parser.add_argument("--test",action="store_true",help="Also run the Go unit and available integration tests.")
    args=parser.parse_args()
    if args.offline:
        import os
        os.environ["GOPROXY"]="off"
        os.environ["GOTOOLCHAIN"]="local"
    build(args)
