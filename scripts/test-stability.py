"""Bounded concurrent soak against an isolated panel without Docker socket access."""
import argparse
import concurrent.futures
import json
import os
from pathlib import Path
import secrets
import sqlite3
import statistics
import subprocess
import tempfile
import time
import urllib.request

parser = argparse.ArgumentParser()
parser.add_argument("image")
parser.add_argument("--seconds", type=int, default=300)
args = parser.parse_args()
if not 3 <= args.seconds <= 86400:
    parser.error("Choose a duration from 3 seconds to 24 hours")


def docker(*cmd):
    return subprocess.check_output(["docker", *cmd], text=True).strip()


def exercise(cid, root):
    password = secrets.token_hex(24)
    token = ""
    timings = []
    endpoints = ["auth/me", "servers", "system/health"]
    for phase in range(3):
        if phase:
            docker("restart", cid)
        port = docker("port", cid, "8080/tcp").split(":")[-1]

        def api(path, body=None):
            req = urllib.request.Request("http://127.0.0.1:" + port + "/api/" + path,
                                         None if body is None else json.dumps(body).encode(),
                                         {"Content-Type": "application/json", "Authorization": "Bearer " + token})
            with urllib.request.urlopen(req, timeout=5) as response:
                return json.load(response)

        for _ in range(120):
            try:
                setup = api("auth/setup-status")
                break
            except OSError:
                time.sleep(.25)
        else:
            raise RuntimeError("Panel startup timeout")
        assert setup["needs_setup"] == (phase == 0)
        if not phase:
            api("auth/setup", dict(username="fixture", email="fixture@example.test", password=password))
        token = api("auth/login", dict(login="fixture", password=password))["token"]
        if not phase:
            server = api("servers", dict(name="Stability", game="terraria", variant="vanilla",
                                         version="latest", start_now=False))
            endpoints.append("servers/" + server["id"])
            world = root / endpoints[-1] / "worlds" / "check.wld"
            world.parent.mkdir(parents=True, exist_ok=True)
            original = os.urandom(8192)
            world.write_bytes(original)
            keys = {file: file.read_bytes() for file in [root / "jwt.secret", root / "keys/sftp_ed25519"]}
        assert world.read_bytes() == original and all(k.read_bytes() == v for k, v in keys.items())
        deadline = time.monotonic() + args.seconds / 3

        def worker(path):
            elapsed = []
            while time.monotonic() < deadline:
                start = time.monotonic()
                data = api(path)
                if path == endpoints[-1]:
                    assert data["name"] == "Stability"
                elapsed.append(time.monotonic() - start)
                time.sleep(.25)
            return elapsed

        with concurrent.futures.ThreadPoolExecutor(max_workers=4) as pool:
            for result in pool.map(worker, endpoints):
                timings.extend(result)
        assert docker("inspect", "-f", "{{.RestartCount}}", cid) == "0"
        print(f"Phase {phase+1}: {len(timings)} successful requests, login and data verified", flush=True)
    assert world.read_bytes() == original
    docker("stop", cid)
    with sqlite3.connect(f"file:{root}/outpost.db?mode=ro", uri=True) as conn:
        assert conn.execute("PRAGMA integrity_check").fetchall() == [("ok",)]
    print(f"PASS SQLite integrity, two restarts, p95 {statistics.quantiles(timings, n=20)[18]*1000:.1f} ms")


with tempfile.TemporaryDirectory() as tmp:
    data = Path(tmp).resolve()
    # Keep private keys and SQLite files readable by the test account on Linux.
    platform = docker("image", "inspect", "--format", "{{.Os}}/{{.Architecture}}", args.image)
    container = docker("run", "-d", "--pull=never", "--platform", platform,
                       "--user", f"{os.getuid()}:{os.getgid()}", "-p", "127.0.0.1::8080",
                       "-v", f"{data}:/data", args.image)
    try:
        exercise(container, data)
    finally:
        docker("rm", "-f", container)
