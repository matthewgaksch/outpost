"""Compile isolated NSIS fixtures. Docker Desktop is unavailable on Windows hosted runners."""
from pathlib import Path
from tempfile import TemporaryDirectory
import hashlib
import os
import shutil
import subprocess
import sys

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
    if "--docker" in sys.argv:
        # The optional real-engine fixture has its own HKCU registration and
        # Docker project. Do not give the test panel access to the Docker socket.
        for path in (nsi, ps):
            source = path.read_text().replace("Outpost CI Fixture", "Outpost Docker Fixture")
            source = source.replace(r"OutpostCI\Fixture", r"OutpostCI\DockerFixture")
            source = source.replace("outpost-ci-fixture", "outpost-removal-fixture")
            path.write_text(source)
        text = ps.read_text().replace("      - /var/run/docker.sock:/var/run/docker.sock", "")
        text = text.replace(" -and $health.docker_connected -eq $true", "")
        assert "docker.sock:" not in text and "docker_connected" not in text
        assert "$project = 'outpost-removal-fixture'" in text
        assert "Gaksch Outpost" not in text and "gaksch-outpost-windows" not in text
        ps.write_text(text)
        # Drive the actual radio button, edit field, Cancel and Next from
        # inside the fixture so the UI also runs in a noninteractive SSH session.
        ui = r"""
  ${NSD_GetState} $KeepField $1
  ${If} $1 != ${BST_CHECKED}
    SetErrorLevel 9
    Quit
  ${EndIf}
  GetFunctionAddress $0 un.FixtureClick
  nsDialogs::CreateTimer $0 200
  nsDialogs::Show
FunctionEnd

Function un.FixtureClick
  GetFunctionAddress $0 un.FixtureClick
  nsDialogs::KillTimer $0
  ReadEnvStr $0 OUTPOST_FIXTURE_CHOICE
  ${If} $0 == "Cancel"
    GetDlgItem $1 $HWNDPARENT 2
    SendMessage $1 ${BM_CLICK} 0 0
    Return
  ${EndIf}
  ${If} $0 == "RemoveAll"
    SendMessage $PurgeField ${BM_CLICK} 0 0
    ${NSD_SetText} $DeleteField "DELETE"
  ${EndIf}
  GetDlgItem $1 $HWNDPARENT 1
  SendMessage $1 ${BM_CLICK} 0 0
FunctionEnd
"""
        source = nsi.read_text().replace("  nsDialogs::Show\nFunctionEnd\n\nFunction un.RemovalChanged",
                                         ui + "\nFunction un.RemovalChanged")
        assert "Function un.FixtureClick" in source
        # No operator to click Close on the final progress page over SSH.
        source = source.replace('Section "Uninstall"', 'Section "Uninstall"\n  SetAutoClose true')
        nsi.write_text(source)
        flags = ["-DOUTPOST_VERSION=1.0.0", "-DOUTPOST_IMAGE=outpost-removal-fixture:panel"]
        if "--bundle" in sys.argv:
            bundle = Path(sys.argv[sys.argv.index("--bundle") + 1]).resolve()
            subprocess.run([sys.executable, repo / "scripts/package-homebrew.py",
                            bundle / "preview.txt", root / "verified"], check=True)
            manifest = (bundle / "preview.txt").read_bytes()
            rows = manifest.decode("ascii").splitlines()
            pin = hashlib.sha256(manifest).hexdigest()
            ps.write_text(text.replace("OUTPOST_MANIFEST_SHA256", pin))
            flags = ["-DOUTPOST_VERSION=" + rows[0].split()[2], "-DOUTPOST_IMAGE=outpost-bundled",
                     "-DOUTPOST_BUILD=" + rows[1].split()[1], "-DOUTPOST_BUNDLE=" + str(bundle)]
        subprocess.run([os.environ.get("MAKENSIS", "makensis"), "-V2", *flags,
                        "-DOUTPOST_OUTPUT=" + str(output / "fixture-setup.exe"), str(nsi)], check=True)
        sys.exit(0)
    text = ps.read_text()
    # Substitute the engine and readiness boundary only in these temporary copies.
    text = text[:text.index("function Invoke-Docker")] + """
function Invoke-Docker {}
function Get-DockerDesktop([switch]$Installing) { return @{} }
""" + text[text.index("function Invoke-OutpostCompose"):]
    text = text[:text.index("function Wait-Outpost")] + "function Wait-Outpost($url) {}\n" + text[text.index("function Get-OutpostSettings"):]
    text = text[:text.index("            if ($Image -eq 'outpost-bundled')")] + text[text.index("            Invoke-Docker volume create"):]
    ps.write_text(text)
    for version in ("1.0.0-preview.3cbd51a", "1.0.0-rc.1", "1.0.0-rc.2", "1.0.0-rc.3", "1.0.0-rc.4", "1.0.0", "1.1.0"):
        subprocess.run([os.environ.get("MAKENSIS", "makensis"), "-V2", "-DOUTPOST_VERSION=" + version,
                        "-DOUTPOST_OUTPUT=" + str(output / (version + ".exe")), str(nsi)], check=True)
