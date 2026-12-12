"""Compile isolated NSIS fixtures. Docker Desktop is unavailable on Windows hosted runners."""
from pathlib import Path
from tempfile import TemporaryDirectory
import os
import shutil
import subprocess

repo = Path(__file__).resolve().parents[1]
output = repo / "bin" / "installer-tests"
output.mkdir(parents=True, exist_ok=True)
with TemporaryDirectory() as temp:
    root = Path(temp)
    for name in ("LICENSE", "NOTICE", "scripts/install-windows.ps1", "scripts/windows/outpost.nsi",
                 "scripts/windows/setup.ico", "scripts/windows/outpost.ico", "scripts/windows/OutpostTray.exe"):
        target = root / name
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(repo / name, target)
    nsi = root / "scripts/windows/outpost.nsi"
    ps = root / "scripts/install-windows.ps1"
    for path in (nsi, ps):
        text = path.read_text().replace("Gaksch Outpost", "Outpost CI Fixture")
        text = text.replace(r"Gaksch\Outpost", r"OutpostCI\Fixture").replace("gaksch-outpost-windows", "outpost-ci-fixture")
        path.write_text(text)
    # A silent lifecycle fixture must not compete with a real panel's default ports.
    nsi.write_text(nsi.read_text().replace('StrCpy $PortArgs ""',
                                           'StrCpy $PortArgs "-Port 19883 -SftpPort 19884"'))
    text = ps.read_text()
    # Substitute the engine and readiness boundary only in these temporary copies.
    text = text[:text.index("function Invoke-Docker")] + """
function Invoke-Docker {}
function Get-DockerDesktop([switch]$Installing) { return @{} }
""" + text[text.index("function Invoke-OutpostCompose"):]
    text = text[:text.index("function Wait-Outpost")] + "function Wait-Outpost($url) {}\n" + text[text.index("function Get-OutpostSettings"):]
    text = text[:text.index("            & $docker.Source --context desktop-linux image inspect")] + text[text.index("            Invoke-Docker volume create"):]
    ps.write_text(text)
    for version in ("1.0.0", "1.1.0"):
        subprocess.run([os.environ.get("MAKENSIS", "makensis"), "-V2", "-DOUTPOST_VERSION=" + version,
                        "-DOUTPOST_OUTPUT=" + str(output / (version + ".exe")), str(nsi)], check=True)
