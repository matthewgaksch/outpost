"""Exercise the offline Homebrew release builder without a Docker daemon."""
import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tarfile
import tempfile

scripts = Path(__file__).resolve().parent
with tempfile.TemporaryDirectory() as tmp:
    root = Path(tmp)
    work = root / "scripts"
    work.mkdir()
    for name in ("homebrew.sh", "install.sh", "uninstall.sh", "package-homebrew.py"):
        shutil.copyfile(scripts / name, work / name)
    key = root / "key"
    pub = root / "internal/updater/channel.go"
    pub.parent.mkdir(parents=True)
    subprocess.run(["openssl", "genrsa", "-out", key, "2048"], check=True, stderr=subprocess.PIPE)
    subprocess.run(["openssl", "pkey", "-in", key, "-pubout", "-out", pub], check=True)
    manifest = root / "preview.txt"
    legacy = root / "images.txt"
    rows = []
    for arch in ("arm64", "amd64"):
        payload = arch.encode()
        (root / f"outpost-abcdef0-{arch}.tar.gz").write_bytes(payload)
        rows.append(f"{arch} abcdef0 {hashlib.sha256(payload).hexdigest()}\n")
    legacy.write_text("".join(rows))
    version = "1.0.0-rc.2"
    manifest.write_text(f"outpost preview {version} 123\n" + legacy.read_text())
    subprocess.run(["openssl", "dgst", "-sha256", "-sign", key, "-out", str(manifest) + ".sig",
                    manifest], check=True)

    def build(source, name, *args, error=None):
        dest = root / name
        result = subprocess.run([sys.executable, work / "package-homebrew.py", source, dest, *args],
                                capture_output=True, text=True)
        if error:
            assert result.returncode and error in result.stderr and not dest.exists(), result
        else:
            assert result.returncode == 0, result.stderr
        return dest

    good = build(manifest, "signed")
    again = build(legacy, "legacy", "--version", version)
    for item in good.iterdir():
        assert item.read_bytes() == (again / item.name).read_bytes()
    downloads = json.loads((good / "homebrew.json").read_text())
    assert len(downloads) == 2
    for filename, digest in downloads.items():
        assert hashlib.sha256((good / filename).read_bytes()).hexdigest() == digest
        assert (good / "outpost.rb").read_text().count(digest) == 2
        with tarfile.open(good / filename) as archive:
            assert archive.getmember("outpost-ctl").mode == 0o755
            assert b"CASK=1" in archive.extractfile("uninstall.sh").read()
            arch = filename.split("-")[-1].split(".")[0]
            assert archive.extractfile("image-tag").read() == f"outpost-cloudflare:abcdef0-{arch}\n".encode()
            assert archive.extractfile("image.tar.gz").read() == arch.encode()

    manifest.write_text(manifest.read_text().replace("123", "124"))
    build(manifest, "tampered", error="Invalid preview signature")
    manifest.write_text(legacy.read_text())
    build(manifest, "downgrade", "--version", version, error="Invalid signed preview header")
    for i, (text, message) in enumerate([
        (rows[0], "exactly two"),
        (rows[0] * 2, "same build"),
        (rows[0] + rows[1].replace("abcdef0", "abcdef1"), "same build"),
        (rows[0] + rows[1][:-65] + "0" * 64, "Checksum mismatch"),
    ]):
        legacy.write_text(text)
        build(legacy, f"invalid-{i}", "--version", version, error=message)
print("PASS signed packaging, reproducibility, cask checksums and invalid release rejection")
