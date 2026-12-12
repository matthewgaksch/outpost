"""Check the Git index without printing potentially sensitive file contents."""
import re
import subprocess
import sys

allowed = re.compile(
    r"(?:\.gitignore|\.dockerignore|\.gitattributes|Dockerfile|Makefile|LICENSE|NOTICE|"
    r"docker-compose\.yml|go\.(?:mod|sum)|[A-Z_]+\.md|docs/[\w-]+\.md|"
    r"\.github/(?:dependabot\.yml|pull_request_template\.md|(?:workflows|ISSUE_TEMPLATE)/[\w-]+\.yml)|"
    r"(?:cmd|internal)/[\w/-]+\.go|scripts/(?:windows/outpost\.nsi|[\w-]+\.(?:sh|ps1|py))|"
    r"web/(?:embed\.go|index\.html|package\.json|pnpm-(?:lock|workspace)\.yaml|"
    r"tsconfig\.json|vite\.config\.ts|src/[\w./-]+\.(?:tsx?|css)))"
)
private = re.compile(
    rb"(?i)(?:(?<![\w.])/(?:Users|home)/[\w.-]+/|[a-z]:[\\\\/]Users[\\\\/]|"
    rb"-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----|[\w.+-]+@(?!example\.(?:test|com|org)\b)[\w.-]+\.[a-z]{2,}\b|"
    rb"\b[\w.-]+\.(?:ts\.net|internal|lan)\b)"
)


def git(*args):
    return subprocess.check_output(["git", *args])


errors = 0
entries = git("ls-files", "--stage", "-z").split(b"\0")[:-1]
for entry in entries:
    meta, raw = entry.split(b"\t", 1)
    mode, oid, stage = meta.decode().split()
    path = raw.decode()
    if mode not in ("100644", "100755") or stage != "0" or not allowed.fullmatch(path):
        print(f"Review unexpected file or mode: {path!r}")
        errors += 1
        continue
    blob = git("cat-file", "blob", oid)
    if b"\0" in blob or len(blob) > 1024 * 1024:
        print(f"Review binary or oversized file: {path!r}")
        errors += 1
    for number, line in enumerate(blob.splitlines(), 1):
        if private.search(line):
            print(f"Review possible private information: {path!r} line {number}")
            errors += 1
print(f"Checked {len(entries)} indexed files, {errors} findings")
sys.exit(bool(errors or not entries))
