"""Exercise setup with synthetic listeners and a private terminal. Never run Docker."""
import os
from pathlib import Path
import pty
import subprocess
import tempfile

with tempfile.TemporaryDirectory() as tmp:
    root = Path(tmp)
    env = {"PATH": f"{tmp}:/usr/bin:/bin", "OUTPOST_INSTALL_DIR": str(root / "panel")}
    probe = root / "ss"
    probe.write_text("#!/bin/sh\nprintf 'LISTEN 0 128 [::]:8080 *:*\\nLISTEN 0 128 127.0.0.1:2022 *:*\\n'\n")
    probe.chmod(0o700)
    # Stop at the end of preflight even if a regression accepts a conflict.
    script = root / "setup"
    source, marker, _ = Path("scripts/install.sh").read_text().partition("# Ensure Docker exists")
    assert marker
    script.write_text(source + 'echo "selected=$PORT,$SFTP_PORT"\n')
    cmd = ["/bin/sh", str(script)]

    def run(*args, success=False):
        result = subprocess.run(cmd + list(args), env=env, capture_output=True,
                                text=True, start_new_session=True, timeout=5)
        assert (result.returncode == 0) == success, result
        return result.stdout + result.stderr

    for flags in [[], ["--non-interactive"], ["--check-ports"]]:
        output = run(*flags)
        assert "--port 8081 --sftp-port 2023" in output and "outpost-ctl" in output
    assert "--port 8082 --sftp-port 8081" in run("--sftp-port", "8081")
    assert "different" in run("--port", "2022")
    assert "Invalid" in run("--port", "65536")
    assert "available" in run("--check-ports", "--port", "8081", "--sftp-port", "2023", success=True)

    for reply, expected in [(b"y\n", True), (b"\n", False)]:
        pid, fd = pty.fork()
        if pid == 0:
            os.execve(cmd[0], cmd, env)
        try:
            os.write(fd, reply)
            output = b""
            while True:
                try:
                    part = os.read(fd, 4096)
                except OSError:
                    break
                if not part:
                    break
                output += part
            _, status = os.waitpid(pid, 0)
            assert (status == 0) == expected, output
            assert (b"selected=8081,2023" in output) == expected, output
        finally:
            os.close(fd)
    panel = root / "panel"
    panel.mkdir()
    (panel / "docker-compose.yml").touch()
    (panel / ".env").write_text("OUTPOST_PORT=18080\nOUTPOST_SFTP_PORT=12022\n")
    assert "selected=18080,12022" in run(success=True)
    print("PASS setup conflicts, consent, cancellation, non-interactive mode and saved ports")
