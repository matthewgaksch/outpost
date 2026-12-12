"""Write third-party notices for distribution, without local build paths."""
import json
import subprocess
from pathlib import Path


def notices(name, directory):
    files = sorted(p for p in directory.iterdir() if p.is_file() and
                   p.name.lower().startswith(("license", "licence", "copying", "notice")))
    if not files:
        raise SystemExit(f"Missing license for {name}")
    print(f"\n{'=' * 72}\n{name}")
    for path in files:
        print(f"\n{path.name}\n\n{path.read_text(encoding='utf-8').strip()}")


def output(*args, cwd="."):
    return subprocess.check_output(args, cwd=cwd, text=True)


print("Gaksch Outpost third-party notices")
notices("Go runtime", Path(output("go", "env", "GOROOT").strip()))
modules = output("go", "list", "-deps", "-f",
                 "{{if .Module}}{{if not .Module.Main}}{{.Module.Path}} {{.Module.Version}} {{.Module.Dir}}{{end}}{{end}}",
                 "./cmd/outpost")
for line in sorted(set(modules.splitlines())):
    if line:
        module, version, root = line.split(" ", 2)
        notices(f"{module} {version}", Path(root))

licenses = json.loads(output("pnpm", "licenses", "list", "--prod", "--json", cwd="web"))
for group in sorted(licenses):
    for package in sorted(licenses[group], key=lambda entry: entry["name"]):
        for root in package["paths"]:
            meta = json.loads((Path(root) / "package.json").read_text())
            notices(f"{meta['name']} {meta['version']}", Path(root))
