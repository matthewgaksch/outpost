#!/bin/sh
# Run from the repository root after building web/dist.
set -eu
dest=${1:?Specify a new output directory}
version=$(awk -F'"' '/Version = "/ {print $2; exit}' internal/config/config.go)
test -n "$version"
test "v$version" = "${2:-v$version}" || { echo "Expected tag v$version" >&2; exit 1; }
grep -Fxq "ARG VERSION=$version" Dockerfile
test -s web/dist/index.html
mkdir -p "$(dirname "$dest")"
mkdir "$dest"

awk -v heading="## $version" '/^## / { if (found) exit; found = ($0 == heading); next }
    found && (started || NF) { started = 1; print }' CHANGELOG.md > "$dest/notes.md"
test -s "$dest/notes.md" || { echo "Missing release notes for $version" >&2; exit 1; }

commit=$(git rev-parse HEAD)
build_at=$(git log -1 --format=%cI)
config=github.com/matthewgaksch/outpost/internal/config
export CGO_ENABLED=0 GOOS=linux
for arch in amd64 arm64; do
  asset=outpost-linux-$arch
  GOARCH=$arch go build -trimpath \
    -ldflags="-s -w -X $config.Version=$version -X $config.Commit=$commit -X $config.BuildAt=$build_at" \
    -o "$dest/$asset" ./cmd/outpost
  actual=$(docker run --rm --network none --platform "linux/$arch" \
    -v "$(cd "$dest" && pwd)/$asset:/outpost:ro" alpine:3.25 /outpost --version)
  test "$actual" = "Gaksch Outpost v$version" || { echo "$asset: unexpected version $actual" >&2; exit 1; }
done

GOARCH=amd64 python3 scripts/third-party.py > "$dest/THIRD-PARTY.txt"
cp LICENSE NOTICE "$dest/"
cd "$dest"
sha256sum outpost-linux-amd64 outpost-linux-arm64 LICENSE NOTICE THIRD-PARTY.txt > checksums.txt
sha256sum -c checksums.txt
