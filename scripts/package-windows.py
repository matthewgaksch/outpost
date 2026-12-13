"""Build private, offline Windows Setup from the signed preview. No network access."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
from tempfile import TemporaryDirectory

parser = argparse.ArgumentParser()
parser.add_argument("downloads", type=Path)
args = parser.parse_args()
downloads = args.downloads.resolve()
repo = Path(__file__).resolve().parents[1]
with TemporaryDirectory() as temp:
    root = Path(temp)
    # Stage the exact files used by NSIS before verifying their signatures and hashes.
    for name in ("preview.txt", "preview.txt.sig"):
        shutil.copyfile(downloads / name, root / name)
    manifest = (root / "preview.txt").read_bytes()
    rows = manifest.decode("ascii").splitlines()
    if len(rows) != 3 or not re.fullmatch(r"outpost preview (\d+\.\d+\.\d+)-rc\.(\d+) [1-9]\d*", rows[0]):
        parser.error("Expected an RC preview manifest")
    version = rows[0].split()[2]
    build = rows[1].split()[1]
    if not re.fullmatch("[0-9a-f]{7,40}", build):
        parser.error("Invalid build ID")
    for arch in ("amd64", "arm64"):
        name = f"outpost-{build}-{arch}.tar.gz"
        shutil.copyfile(downloads / name, root / name)
    subprocess.run([sys.executable, repo / "scripts/package-homebrew.py", root / "preview.txt",
                    root / "verified"], check=True)
    for name in ("LICENSE", "NOTICE", "scripts/install-windows.ps1", "scripts/windows/outpost.nsi",
                 "scripts/windows/outpost.ico", "scripts/windows/setup.ico", "scripts/windows/OutpostTray.exe"):
        target = root / name
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(repo / name, target)
    controller = root / "scripts/install-windows.ps1"
    script = controller.read_text()
    if script.count("OUTPOST_MANIFEST_SHA256") != 1:
        parser.error("Missing release pin")
    controller.write_text(script.replace("OUTPOST_MANIFEST_SHA256", hashlib.sha256(manifest).hexdigest()))
    setup = root / f"Gaksch-Outpost-Setup-{version}.exe"
    subprocess.run([os.environ.get("MAKENSIS", "makensis"), "-V2",
                    "-DOUTPOST_VERSION=" + version, "-DOUTPOST_WINDOWS_VERSION=" + version.replace("-rc.", "."),
                    "-DOUTPOST_IMAGE=outpost-bundled", "-DOUTPOST_BUILD=" + build,
                    "-DOUTPOST_BUNDLE=" + str(root), "-DOUTPOST_OUTPUT=" + str(setup),
                    root / "scripts/windows/outpost.nsi"], check=True)
    metadata = {"tag_name": version, "file": setup.name, "sha256": hashlib.sha256(setup.read_bytes()).hexdigest()}
    shutil.copyfile(setup, downloads / setup.name)
    (downloads / "windows.json").write_text(json.dumps(metadata, indent=2) + "\n")
    print(setup.name, metadata["sha256"])
