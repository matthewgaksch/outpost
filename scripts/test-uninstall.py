"""Exercise the installed controller against disposable Docker resources only.

Pass a local Outpost image. On OrbStack, --vm also tests data visible only
in the engine VM. The fixture never starts a panel or mounts a Docker socket.
"""
import argparse
import os
from pathlib import Path
import pty
import subprocess
import tempfile
import uuid


def docker(*args):
    return subprocess.check_output(["docker", *args], text=True).strip()


def interactive(cmd, answers):
    pid, fd = pty.fork()
    if not pid:
        os.execv(cmd[0], cmd)
    try:
        os.write(fd, answers)
        result = b""
        while True:
            try:
                part = os.read(fd, 4096)
            except OSError:
                break
            if not part:
                break
            result += part
        _, status = os.waitpid(pid, 0)
        assert status == 0, result
        return result.decode()
    finally:
        os.close(fd)


def fixture(base, root, vm, keep):
    name = "outpost-test-" + uuid.uuid4().hex[:12]
    panel = name + "-panel"
    game = name + "-game"
    other = name + "-other"
    install = root / name
    host = install / "data"
    host.mkdir(parents=True)
    data = "/opt/" + name + "/data" if vm else str(host)
    ctl = root / (name + "-ctl")
    scripts = Path(__file__).resolve().parent
    source = (scripts / "install.sh").read_text()
    original = (scripts / "uninstall.sh").read_text()
    assert source.split("<<'UNINSTALL_EOF'\n")[1].split("UNINSTALL_EOF\n")[0] == original
    # Redirect only installation identity, system paths and privilege checks.
    uninstaller = original.replace("gaksch-outpost", panel).replace("/usr/local/bin/outpost-ctl", str(ctl))
    uninstaller = uninstaller.replace('if [ "$(id -u)" -eq 0 ]; then', 'if true; then')
    if vm:
        uninstaller = uninstaller.replace('DATA="$INSTALL_DIR/data"', f'DATA="{data}"')
    script = install / "uninstall.sh"
    script.write_text(uninstaller)
    controller = source.split("<<'CTL_EOF'\n")[1].split("\nCTL_EOF")[0]
    ctl.write_text(f'#!/bin/sh\nset -eu\nINSTALL_DIR="{install}"\n' + controller)
    ctl.chmod(0o700)
    cmd = [str(ctl), "uninstall"]
    (install / "docker-compose.yml").write_text(f"    container_name: {panel}\n")
    (install / ".env").write_text(f"OUTPOST_HOST_DATA_DIR={data}\nOUTPOST_IMAGE={name}:test\n")
    sentinel = install / "unrelated"
    sentinel.write_text("preserve")
    tag = name + ":test"
    game_tag = name + ":game"
    network = name + "_default"

    def inside(script, readonly=True):
        return docker("run", "--rm", "--pull=never", "--network=none", "-v",
                      data + ":/data" + (":ro" if readonly else ""),
                      "--entrypoint", "sh", base, "-ec", script)

    def exists(resource, ident):
        return subprocess.run(["docker", resource, "inspect", ident],
                              stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode == 0

    def refuse(*flags):
        proc = subprocess.run([*cmd, *flags], capture_output=True, start_new_session=True, timeout=15)
        assert proc.returncode != 0 and exists("container", panel), proc

    try:
        for ref in [tag, game_tag]:
            subprocess.run(["docker", "build", "--network=none", "--pull=false", "-q", "-t", ref, "-"],
                           input=f"FROM {base}\nLABEL fixture={ref}\n", text=True, check=True)
        inside("cd /data; mkdir -p servers/example backups; echo db >outpost.db; "
               "echo secret >jwt.secret; echo world >servers/example/world; "
               "echo test >backups/test; echo snapshot >.hidden", False)
        assert (host / "outpost.db").exists() != vm
        docker("network", "create", "--label", "com.docker.compose.project=" + name,
               "--label", "com.docker.compose.network=default", network)
        docker("run", "-d", "--stop-timeout=1", "--name", panel, "--network", network,
               "--label", "com.docker.compose.project=" + name,
               "--label", "com.docker.compose.service=outpost",
               "--label", "com.docker.compose.project.working_dir=" + str(install),
               "-v", data + ":/data", "--entrypoint", "sleep", tag, "300")
        docker("run", "-d", "--stop-timeout=1", "--name", game, "--network=none", "--label", "outpost.managed=true",
               "-v", data + "/servers/example:/data", "--entrypoint", "sleep", game_tag, "300")
        docker("create", "--name", other, "--network=none", "-v", data + ":/shared:ro",
               "--entrypoint", "true", game_tag)
        refuse()
        refuse("--remove-all")
        refuse("--keep-data", "--purge", "--yes")
        refuse("--remove-all", "--yes")
        assert "Cancelled" in interactive(cmd, b"3\n")
        assert "Cancelled" in interactive(cmd, b"2\nno\n")
        assert exists("container", game) and exists("container", panel)
        docker("rm", other)
        if keep:
            docker("create", "--name", other, "--network=none", "--entrypoint", "true", game_tag)
        if keep:
            assert "Preserved" in interactive(cmd, b"\n")
            assert not ctl.exists() and not script.exists() and (install / ".outpost-data").exists()
            assert inside("cat /data/servers/example/world") == "world"
            assert exists("image", tag)
            subprocess.run(["sh", "-ec", uninstaller, "uninstall", "--dir", str(install),
                            "--remove-all", "--yes"], check=True)
        else:
            assert "Uninstall complete" in interactive(cmd, b"2\nDELETE\n")
        assert not exists("network", network)
        assert not ctl.exists() and not script.exists() and not (install / ".outpost-data").exists()
        assert not exists("container", game) and not exists("container", panel)
        assert not exists("image", tag)
        assert exists("container", other) == keep and exists("image", game_tag) == keep
        assert sentinel.read_text() == "preserve"
        if vm:
            assert not inside("ls -A /data")
        else:
            assert not host.exists()
        print("PASS", "OrbStack VM" if vm else "host", "keep then purge" if keep else "full removal")
    finally:
        for args in [("rm", "-fv", panel, game, other), ("network", "rm", network),
                     ("image", "rm", tag, game_tag)]:
            subprocess.run(["docker", *args], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("image")
    parser.add_argument("--vm", action="store_true")
    args = parser.parse_args()
    docker("image", "inspect", "--format", "{{.Id}}", args.image)
    if args.vm:
        assert docker("info", "--format", "{{.OperatingSystem}}") == "OrbStack"
    with tempfile.TemporaryDirectory() as folder:
        for mode in (False, True) if args.vm else (False,):
            for retain in (True, False):
                fixture(args.image, Path(folder).resolve(), mode, retain)
