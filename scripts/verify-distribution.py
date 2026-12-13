"""Check a private release directory, optionally signing its complete inventory."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile

parser = argparse.ArgumentParser()
parser.add_argument("directory", type=Path)
parser.add_argument("--sign", action="store_true", help="Use OUTPOST_SIGNING_KEY after all package checks")
args = parser.parse_args()
root = args.directory.resolve()
downloads = root / "downloads"
scripts = Path(__file__).resolve().parent


def check(condition, message):
    if not condition:
        parser.error(message)


def read(path):
    check(path.is_file() and not path.is_symlink(), f"Invalid release file {path.name}")
    return path.read_bytes()


def digest(path):
    return hashlib.sha256(read(path)).hexdigest()


check(not downloads.is_symlink(), "Unexpected downloads link")
pub = root / "release.pub"
channel = (scripts.parent / "internal/updater/channel.go").read_text()
pinned = re.search(r"-----BEGIN PUBLIC KEY-----.*?-----END PUBLIC KEY-----", channel, re.S).group()
check(read(pub).decode().strip() == pinned, "Wrong release key")
check(pinned in read(root / "install.sh").decode(), "Missing installer key")
check(read(root / "uninstall.sh") == read(scripts / "uninstall.sh"), "Unexpected uninstaller")
with tempfile.TemporaryDirectory() as temp:
    rebuilt = Path(temp) / "cask"
    subprocess.run([sys.executable, scripts / "package-homebrew.py", downloads / "preview.txt", rebuilt], check=True)
    check(read(root / "outpost.rb") == read(rebuilt / "outpost.rb"), "Cask mismatch")
    check(read(downloads / "homebrew.json") == read(rebuilt / "homebrew.json"), "Homebrew metadata mismatch")

version = read(downloads / "preview.txt").decode().splitlines()[0].split()[2]
windows = json.loads(read(downloads / "windows.json"))
exe = f"Gaksch-Outpost-Setup-{version}.exe"
check(windows.get("tag_name") == version and windows.get("file") == exe, "Windows version mismatch")
check(digest(downloads / exe) == windows.get("sha256"), "Setup checksum mismatch")
names = {exe, "windows.json", "homebrew.json", "preview.txt", "preview.txt.sig", "images.txt"}
for filename, checksum in json.loads(read(downloads / "homebrew.json")).items():
    check(digest(downloads / filename) == checksum, "Cask checksum mismatch")
    names.add(filename)
for index in ("images.txt", "preview.txt"):
    rows = read(downloads / index).decode().splitlines()
    if index == "preview.txt":
        rows = rows[1:]
    check(len(rows) == 2 and {row.split()[0] for row in rows} == {"amd64", "arm64"}, "Invalid architecture set")
    for row in rows:
        arch, build, checksum = row.split()
        check(re.fullmatch("[0-9a-f]{7,40}", build), "Invalid image build")
        filename = f"outpost-{build}-{arch}.tar.gz"
        check(digest(downloads / filename) == checksum, f"Image checksum mismatch {filename}")
        names.add(filename)
check(names == {file.name for file in downloads.iterdir()}, "Unexpected downloads")
files = [downloads / name for name in names] + [root / name for name in
                                               ("install.sh", "uninstall.sh", "outpost.rb", "release.pub")]
inventory = "".join(f"{digest(file)}  {file.relative_to(root).as_posix()}\n" for file in sorted(files)).encode()
manifest = root / "SHA256SUMS"
sig = root / "SHA256SUMS.sig"
if args.sign:
    key = Path(os.environ["OUTPOST_SIGNING_KEY"]).resolve()
    check(root not in key.parents, "Store the signing key outside the release directory")
    check(not manifest.exists() and not sig.exists(), "Refusing to overwrite an existing signature")
    signature = subprocess.check_output(["openssl", "dgst", "-sha256", "-sign", key], input=inventory)
    with manifest.open("xb") as output:
        output.write(inventory)
    with sig.open("xb") as output:
        output.write(signature)
check(inventory == read(manifest), "Release inventory mismatch")
subprocess.run(["openssl", "dgst", "-sha256", "-verify", pub, "-signature", sig], input=inventory, check=True)
print(f"PASS {version}: {len(files)} files, pinned release key, preview and inventory signatures")
