#!/bin/sh
# Installed by the Outpost cask. Homebrew runs the removal hook during upgrades too.
set -eu
umask 077
fail() { echo "Outpost: $*" >&2; exit 1; }
self=$0
while [ -L "$self" ]; do
  target=$(readlink "$self")
  case "$target" in /*) self=$target ;; *) self=$(dirname "$self")/$target ;; esac
done
pkg=$(cd "$(dirname "$self")" && pwd -P)
root="$HOME/.local/share/gaksch-outpost"
case "$root" in /*) ;; *) fail "Expected an absolute home directory" ;; esac
case "$root" in *[!A-Za-z0-9_./-]*) fail "Unsupported home directory" ;; esac
action=${1:-help}
if [ "$#" -gt 0 ]; then shift; fi
case "$action" in
  help|-h|--help)
    echo "Usage: outpost-ctl {status|logs|restart|version|update|uninstall}"
    echo "Use brew upgrade outpost for updates and brew uninstall outpost to keep data."
    exit ;;
  update) exec brew upgrade --cask outpost ;;
  install-panel|remove-panel|status|logs|restart|version|uninstall) ;;
  *) fail "Unknown command. See outpost-ctl help." ;;
esac
# Homebrew runs hooks without the user's interactive shell setup.
PATH="$PATH:/usr/local/bin:/opt/homebrew/bin:$HOME/.orbstack/bin:$HOME/.docker/bin:/Applications/Docker.app/Contents/Resources/bin"
export PATH
unset COMPOSE_FILE COMPOSE_PROJECT_NAME COMPOSE_PROFILES COMPOSE_ENV_FILES
unset OUTPOST_IMAGE OUTPOST_PORT OUTPOST_SFTP_PORT OUTPOST_HOST_DATA_DIR OUTPOST_BIND_PREFIX OUTPOST_PUBLIC_HOST OUTPOST_TRUSTED_PROXIES OUTPOST_CHANNEL OUTPOST_CONTAINER_UID OUTPOST_CONTAINER_GID
for path in "$root" "$root/data" "$root/.engine" "$root/.env" "$root/docker-compose.yml" "$root/.previous-image"; do
  [ ! -L "$path" ] || fail "Unexpected symlink at $path"
done
if [ "$action" = remove-panel ] && [ ! -f "$root/.env" ]; then exit 0; fi
case "${DOCKER_HOST:-$(docker context inspect --format '{{.Endpoints.docker.Host}}')}" in
  unix://*) ;; *) fail "Choose a local Docker context." ;;
esac
engine=$(docker info --format '{{.ID}}') || fail "Start OrbStack or Docker with Linux containers."
[ -n "$engine" ] || fail "Cannot identify Docker engine"
docker compose version >/dev/null || fail "Docker Compose v2 is required."
if [ -f "$root/.engine" ]; then
  [ "$(cat "$root/.engine")" = "$engine" ] || fail "Select the original Docker engine before continuing."
elif [ "$action" != install-panel ] || [ -e "$root" ]; then
  fail "No verified Homebrew installation at $root."
fi
compose() { docker compose --project-directory "$root" -p gaksch-outpost-brew --env-file "$root/.env" -f "$root/docker-compose.yml" "$@"; }
panel=$(docker ps -aq --no-trunc --filter 'name=^/gaksch-outpost$')
if [ -n "$panel" ]; then
  [ -f "$root/.engine" ] && [ -f "$root/.env" ] &&
    [ "$(docker inspect -f '{{index .Config.Labels "com.docker.compose.project.working_dir"}}' "$panel")" = "$root" ] &&
    [ "$(docker inspect -f '{{index .Config.Labels "com.docker.compose.project"}}' "$panel")" = gaksch-outpost-brew ] &&
    [ "$(docker inspect -f '{{index .Config.Labels "com.docker.compose.service"}}' "$panel")" = outpost ] ||
    fail "Another Outpost installation owns this panel. Use its original installer."
  mount=$(docker inspect -f '{{range .Mounts}}{{if and (eq .Type "bind") (eq .Destination "/data")}}{{.Source}}{{end}}{{end}}' "$panel")
  case "$mount" in "$root/data"|"/host_mnt$root/data") ;; *) fail "Unexpected data mount" ;; esac
fi
case "$action" in
  status) compose ps; exit ;;
  logs) compose logs --tail 100 -f outpost; exit ;;
  restart) compose restart outpost; exit ;;
  version) docker exec "${panel:?Panel unavailable}" outpost --version; exit ;;
  uninstall)
    # Only the explicit controller uninstall can delete worlds or images.
    sh "$pkg/uninstall.sh" "$@" --dir "$root"
    if [ ! -f "$root/.env" ] || [ -f "$root/.outpost-data" ]; then
      if [ ! -d "$root/data" ]; then rm -f "$root/.engine"; rmdir "$root" 2>/dev/null || :; fi
      echo "Run brew uninstall outpost to unlink the Homebrew commands."
    fi
    exit ;;
esac
if [ ! -d "$root" ]; then
  mkdir -p "$root"
  printf '%s\n' "$engine" > "$root/.engine"
fi
cd "$root"
[ "$(pwd -P)" = "$root" ] || fail "Unexpected data path"
mkdir .outpost-update.lock || fail "Another operation is in progress."
trap 'rmdir .outpost-update.lock' EXIT
trap 'exit 1' HUP INT TERM
if [ "$action" = remove-panel ]; then
  if [ -n "$panel" ]; then
    net=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{println .NetworkID}}{{end}}' "$panel" | head -n 1)
    docker stop "$panel" >/dev/null
    docker rm "$panel" >/dev/null
    if [ -n "$net" ] && [ "$(docker network inspect -f '{{index .Labels "com.docker.compose.project"}}/{{index .Labels "com.docker.compose.network"}}' "$net")" = gaksch-outpost-brew/default ]; then
      docker network rm "$net" >/dev/null || echo "Keeping shared network"
    fi
  fi

  echo "Panel removed. Games left alone. Retained settings, images and data at $root."
  exit
fi
[ -z "$panel" ] || fail "Panel already installed. Use brew upgrade outpost."
image=$(cat "$pkg/image-tag")
case "$(docker version --format '{{.Server.Os}}/{{.Server.Arch}}'):$image" in
  linux/arm64:*-arm64|linux/amd64:*-amd64) ;;
  *) fail "The cask must match the Linux Docker engine architecture." ;;
esac
previous=
if [ -f .env ]; then
  grep -Fqx "OUTPOST_HOST_DATA_DIR=$root/data" .env || fail "Unexpected data path in .env"
  previous=$(sed -n 's/^OUTPOST_IMAGE=//p' .env)
  web=$(sed -n 's/^OUTPOST_PORT=//p' .env)
  sftp=$(sed -n 's/^OUTPOST_SFTP_PORT=//p' .env)
else
  web=${HOMEBREW_OUTPOST_PORT:-8080}
  sftp=${HOMEBREW_OUTPOST_SFTP_PORT:-2022}
fi
for port in "$web" "$sftp"; do
  case "$port" in ''|0*|*[!0-9]*) fail "Invalid port" ;; esac
  [ "$port" -le 65535 ] || fail "Invalid port"
done
[ "$web" != "$sftp" ] || fail "Use different ports."
if [ -z "$previous" ]; then
  for port in "$web" "$sftp"; do
    if (command -v lsof >/dev/null && lsof -nP -iTCP:"$port" -sTCP:LISTEN >/dev/null 2>&1) ||
       (command -v ss >/dev/null && ss -ltn | grep -Eq "[:.]${port}[[:space:]]"); then
      fail "Port $port is busy. Retry with HOMEBREW_OUTPOST_PORT and HOMEBREW_OUTPOST_SFTP_PORT set to free ports."
    fi
  done
fi
# Homebrew has already run the previous removal hook. If staging fails,
# bring that panel back while its configuration and database are untouched.
recover_staging() {
  if [ -n "$previous" ]; then compose up -d --pull never outpost || echo "Previous panel could not restart." >&2; fi
  rmdir .outpost-update.lock
}
trap recover_staging EXIT
docker image load -i "$pkg/image.tar.gz"
docker image inspect "$image" >/dev/null
mkdir -p data
if [ ! -f docker-compose.yml ]; then cp "$pkg/docker-compose.yml" .; fi
if [ -n "$previous" ]; then
  case "$previous" in outpost-cloudflare:*-"${image##*-}") ;; *) fail "Unexpected previous image" ;; esac
  oldid=$(docker image inspect -f '{{.Id}}' "$previous" 2>/dev/null || :)
  snapshot_image=${oldid:-$image}
  # The old panel has stopped. Snapshot even root-owned Linux databases.
  snapshot=$(docker run --rm --pull never --network none --read-only --user 0:0 --cap-drop ALL --cap-add DAC_OVERRIDE \
    --security-opt no-new-privileges --mount "type=bind,src=$root/data,dst=/data,bind-recursive=disabled" \
    --entrypoint sh "$snapshot_image" -ec '
      cd /data
      test -s outpost.db || exit 1
      dir=$(mktemp -d .pre-update.XXXXXXXX)
      for file in outpost.db outpost.db-wal; do
        test ! -L "$file"
        if test -f "$file"; then cp -p "$file" "$dir/" && cmp "$file" "$dir/$file" || exit 1; fi
      done
      echo "$dir"')
  case "$snapshot" in .pre-update.????????) ;; *) fail "Invalid snapshot name" ;; esac
  echo "Database snapshot saved in $snapshot"
  if [ -n "$oldid" ] && [ "$previous" != "$image" ]; then
    printf 'PREV_IMAGE_REF=%s\nPREV_IMAGE_ID=%s\n' "$previous" "$oldid" > .previous-image
  fi
fi
set_image() {
  tmp=$(mktemp .env.XXXXXXXX)
  if [ -f .env ]; then sed '/^OUTPOST_IMAGE=/d' .env > "$tmp"
  else
    printf 'OUTPOST_HOST_DATA_DIR=%s/data\nOUTPOST_PORT=%s\nOUTPOST_SFTP_PORT=%s\nOUTPOST_BIND_PREFIX=127.0.0.1:\nOUTPOST_PUBLIC_HOST=127.0.0.1\n' "$root" "$web" "$sftp" > "$tmp"
  fi
  printf 'OUTPOST_IMAGE=%s\n' "$1" >> "$tmp"
  mv "$tmp" .env
}
start_panel() {
  compose up -d --pull never outpost || return 1
  n=0
  while [ "$n" -lt 30 ]; do
    if curl --noproxy '*' -fsS --max-time 2 "http://127.0.0.1:$web/api/system/health" 2>/dev/null | grep -Eq '"docker_connected":[[:space:]]*true'; then return 0; fi
    n=$((n+1)); sleep 1
  done
  return 1
}
set_image "$image"
trap 'rmdir .outpost-update.lock' EXIT
if ! start_panel; then
  compose rm -sf outpost
  if [ -n "$previous" ]; then
    set_image "$previous"
    # Homebrew relinks the previous controller. Restore the
    # stopped database before restarting the previous image.
    docker run --rm --pull never --network none --read-only --user 0:0 --cap-drop ALL --cap-add DAC_OVERRIDE \
      --security-opt no-new-privileges --mount "type=bind,src=$root/data,dst=/data,bind-recursive=disabled" \
      --entrypoint sh "$snapshot_image" -ec '
        cd /data
        failed=$(mktemp -d .failed-update.XXXXXXXX)
        for file in outpost.db outpost.db-wal outpost.db-shm; do
          if test -f "$file"; then mv "$file" "$failed/"; fi
          if test -f "$1/$file"; then cp -p "$1/$file" .; fi
        done
        test -s outpost.db' sh "$snapshot"
    start_panel || fail "Previous panel failed to recover. Database snapshot retained."
    echo "Restored the previous panel and database."
  else
    rm -f .env
  fi
  fail "Panel failed its health check. Check Docker and ports $web/$sftp."
fi
rm -f .outpost-data
echo "Outpost is ready at http://127.0.0.1:$web (SFTP 127.0.0.1:$sftp)"
