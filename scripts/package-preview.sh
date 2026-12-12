#!/bin/sh
# Run after the UI build in a clean release checkout. No upload or tag creation.
set -eu
umask 077
: "${OUTPOST_SIGNING_KEY:?Set a path to the local preview key}"
dest=${1:?Specify an empty output directory}
test ! -e "$dest" || { echo "Output already exists" >&2; exit 1; }
mkdir -p "$dest"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
build=$(git rev-parse --short=12 HEAD)
version=$(awk -F'"' '/Version = "/ {print $2; exit}' internal/config/config.go)
case "$version" in *-rc.*|*-preview.*) ;; *) echo 'Expected a preview version' >&2;exit 1;; esac
sed -n '/^-----BEGIN PUBLIC KEY-----$/,/^-----END PUBLIC KEY-----$/p' internal/updater/channel.go > "$work/pub"
openssl pkey -in "$OUTPOST_SIGNING_KEY" -pubout > "$work/check"
cmp "$work/pub" "$work/check"
mkdir "$work/context"
cp LICENSE NOTICE "$work/context"
python3 scripts/third-party.py > "$work/context/THIRD-PARTY.txt"
sed -n '/^FROM alpine:/,$p' Dockerfile | sed 's|COPY --from=go-builder /out/outpost|COPY outpost|;s|COPY LICENSE NOTICE |COPY LICENSE NOTICE THIRD-PARTY.txt |' >"$work/context/Dockerfile"
manifest="$dest/preview.txt"
printf 'outpost preview %s %s\n' "$version" "$(git show -s --format=%ct HEAD)" > "$manifest"
for arch in amd64 arm64; do
  image="outpost-cloudflare:$build-$arch"
  CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -buildvcs=false -ldflags="-s -w -X github.com/matthewgaksch/outpost/internal/config.Commit=$build" -o "$work/context/outpost" ./cmd/outpost
  docker build --platform "linux/$arch" -t "$image" "$work/context"
  test "$(docker run --rm --platform "linux/$arch" --network none "$image" --version)" = "Gaksch Outpost v$version"
  file="$dest/outpost-$build-$arch.tar.gz"
  docker save -o "$work/image.tar" "$image"
  gzip -c "$work/image.tar" > "$file"
  checksum=$(openssl dgst -sha256 "$file" | awk '{print $NF}')
  printf '%s %s %s\n' "$arch" "$build" "$checksum" >> "$manifest"
done
openssl dgst -sha256 -sign "$OUTPOST_SIGNING_KEY" -out "$manifest.sig" "$manifest"
openssl dgst -sha256 -verify "$work/pub" -signature "$manifest.sig" "$manifest"
