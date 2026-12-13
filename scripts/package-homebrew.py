"""Build offline cask payloads from verified Cloudflare release archives. Never uploads."""
import argparse
import hashlib
import io
import json
import subprocess
import tempfile
from pathlib import Path
import re
import tarfile
import gzip

parser = argparse.ArgumentParser()
parser.add_argument("manifest", type=Path, help="preview.txt or legacy images.txt")
parser.add_argument("dest", type=Path)
parser.add_argument("--version", help="Required for a legacy manifest")
args = parser.parse_args()
root = Path(__file__).resolve().parent
raw_manifest = args.manifest.read_bytes()
rows = raw_manifest.decode("ascii").splitlines()
version = args.version
if not rows:
    parser.error("Empty release manifest")
if rows[0].startswith("outpost ") or args.manifest.name == "preview.txt":
    if version or not re.fullmatch(r"outpost preview [0-9][a-zA-Z0-9.-]* [1-9][0-9]*", rows[0]):
        parser.error("Invalid signed preview header")
    # Verify the exact bytes being parsed against the panel's pinned key.
    channel = (root.parent / "internal/updater/channel.go").read_text()
    key = re.search(r"-----BEGIN PUBLIC KEY-----.*?-----END PUBLIC KEY-----", channel, re.S)
    if not key:
        parser.error("Missing preview signing key")
    with tempfile.TemporaryDirectory() as tmp:
        pub = Path(tmp) / "release.pem"
        pub.write_text(key.group() + "\n")
        result = subprocess.run(["openssl", "dgst", "-sha256", "-verify", str(pub),
                                 "-signature", str(args.manifest) + ".sig"], input=raw_manifest)
        if result.returncode:
            parser.error("Invalid preview signature")
    version = rows.pop(0).split()[2]
elif not version:
    parser.error("Legacy manifests require --version")
if not re.fullmatch(r"[0-9][a-zA-Z0-9.-]+", version):
    parser.error("Invalid version")
if len(rows) != 2 or any(not re.fullmatch(r"(arm64|amd64) [0-9a-f]{7,40} [0-9a-f]{64}", row) for row in rows):
    parser.error("Expected exactly two architecture records")
records = [row.split() for row in rows]
if len({arch for arch, _, _ in records}) != 2 or len({build for _, build, _ in records}) != 1:
    parser.error("Expected ARM64 and AMD64 images of the same build")
images = {}
for arch, build, digest in records:
    image = (args.manifest.parent / f"outpost-{build}-{arch}.tar.gz").read_bytes()
    if hashlib.sha256(image).hexdigest() != digest:
        parser.error(f"Checksum mismatch for {arch}")
    images[arch] = image
source = (root / "install.sh").read_text()
compose = source.split('cat > "$COMP_TMP" <<\'EOF\'\n')[1].split("\nEOF")[0] + "\n"
uninstall = (root / "uninstall.sh").read_text()
# Cask installs are user-owned. Never invoke sudo or touch a shell installation.
if uninstall.count("CASK=0") != 1:
    parser.error("Missing cask uninstaller switch")
uninstall = uninstall.replace("CASK=0", "CASK=1")
args.dest.mkdir(parents=True, exist_ok=False)
hashes = {}
for arch, build, _ in records:
    image = images[arch]
    dest = args.dest / f"outpost-homebrew-{version}-{arch}.tar.gz"
    with dest.open("wb") as raw, gzip.GzipFile(filename="", mode="wb", fileobj=raw, mtime=0, compresslevel=1) as stream, tarfile.open(fileobj=stream, mode="w") as archive:
        for name, body in {
            "outpost-ctl": (root / "homebrew.sh").read_bytes(),
            "uninstall.sh": uninstall.encode(),
            "docker-compose.yml": compose.encode(),
            "image-tag": f"outpost-cloudflare:{build}-{arch}\n".encode(),
            "image.tar.gz": image,
        }.items():
            item = tarfile.TarInfo(name)
            item.size, item.mode = len(body), 0o755 if name == "outpost-ctl" else 0o644
            archive.addfile(item, io.BytesIO(body))
    hashes[arch] = hashlib.sha256(dest.read_bytes()).hexdigest()
(args.dest / "outpost.rb").write_text(f'''cask "outpost" do
  arch arm: "arm64", intel: "amd64"

  version "{version}"
  sha256 arm:          "{hashes['arm64']}",
         intel:        "{hashes['amd64']}",
         arm64_linux:  "{hashes['arm64']}",
         x86_64_linux: "{hashes['amd64']}"

  url "https://outpost.gaksch.net/downloads/outpost-homebrew-#{{version}}-#{{arch}}.tar.gz"
  name "Gaksch Outpost"
  desc "Docker game server control panel"
  homepage "https://outpost.gaksch.net/"

  installer script: {{
    executable: "outpost-ctl",
    args:       ["install-panel"],
    sudo:       false,
  }}
  binary "outpost-ctl"

  uninstall script: {{
    executable:   "outpost-ctl",
    args:         ["remove-panel"],
    must_succeed: true,
    sudo:         false,
  }}

  caveats <<~EOS
    Keep Docker running. Use outpost-ctl status to check the dashboard ports.
    brew uninstall outpost keeps your worlds and leaves games running.
    For complete removal, run outpost-ctl uninstall first.
  EOS
end
''')

files = {f"outpost-homebrew-{version}-{arch}.tar.gz": digest for arch, digest in hashes.items()}
(args.dest / "homebrew.json").write_text(json.dumps(files, sort_keys=True, indent=2) + "\n")
