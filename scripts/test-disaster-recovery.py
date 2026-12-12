"""Rehearse a cold restore in a new bind mount. No Docker socket or production data."""
import json
import os
from pathlib import Path
import secrets
import shutil
import subprocess
import sys
import tempfile
import time
import urllib.request


def docker(*args):
    return subprocess.check_output(["docker", *args], text=True).strip()


def rehearse(image, arch):
    with tempfile.TemporaryDirectory() as root:
        directory = Path(root).resolve()
        first = directory / "original"
        first.mkdir()
        password = secrets.token_hex(20)
        for i, data in enumerate((first, directory / "recovered")):
            if i:
                shutil.copytree(first, data)
                first.rename(directory / "unavailable")
            cid = docker("run", "--rm", "-d", "--pull=never", "--platform", "linux/" + arch,
                         "-v", str(data) + ":/data", "-p", "127.0.0.1::8080", image)
            try:
                port = docker("port", cid, "8080/tcp").split(":")[-1]
                base = "http://127.0.0.1:" + port + "/api/"
                token = ""

                def api(path, body=None):
                    request = urllib.request.Request(
                        base + path, None if body is None else json.dumps(body).encode(),
                        headers={"Content-Type": "application/json", "Authorization": "Bearer " + token})
                    with urllib.request.urlopen(request, timeout=10) as response:
                        return json.load(response)

                for _ in range(100):
                    try:
                        status = api("auth/setup-status")
                        break
                    except OSError:
                        time.sleep(.15)
                else:
                    raise RuntimeError("panel did not start")
                assert status["needs_setup"] == (not i)
                if not i:
                    api("auth/setup", dict(username="fixture", email="fixture@example.test", password=password))
                token = api("auth/login", dict(login="fixture", password=password))["token"]
                if not i:
                    server = api("servers", dict(name="Disposable", game="terraria", variant="vanilla",
                                                 version="latest", start_now=False))
                    path = "servers/" + server["id"]
                    world = Path(path) / "worlds" / "test.wld"
                    (data / world).parent.mkdir(parents=True, exist_ok=True)
                    original = os.urandom(4096)
                    (data / world).write_bytes(original)
                    keys = {p.relative_to(data): p.read_bytes() for p in
                            [data / "jwt.secret", data / "keys" / "sftp_ed25519"]}
                else:
                    assert api(path)["name"] == "Disposable"
                    assert (data / world).read_bytes() == original
                    assert all((data / p).read_bytes() == value for p, value in keys.items())
                    print(arch, "cold restore, login, world, JWT and SFTP identity passed")
            finally:
                docker("stop", cid)


if __name__ == "__main__":
    for cpu in ("arm64", "amd64"):
        rehearse("outpost-cloudflare:" + sys.argv[1] + "-" + cpu, cpu)
