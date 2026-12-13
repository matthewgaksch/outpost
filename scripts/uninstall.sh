#!/bin/sh
set -eu

INSTALL_DIR="${OUTPOST_INSTALL_DIR:-/opt/outpost}"
PURGE=0
KEEP=0
REMOVE_IMAGE=0
ASSUME_YES=0
CASK=0

usage() {
  cat <<EOF
Gaksch Outpost Uninstaller

  --dir <path>       Installation directory (default /opt/outpost)
  --keep-data        Remove the panel and its game containers, keeping local data
  --remove-all       Also erase local data and remove unused installation images
  --purge            Erase local data without requesting image removal
  --remove-image     Also remove the panel image if unused
  -y, --yes          Skip confirmation (alone keeps data)
  -h, --help         Show help

Remote backups and Homebrew's setup command are separate.
EOF
}

log() { printf '[outpost] %s\n' "$1"; }
fail() { log "$1" >&2; exit 1; }
cancel() { log "Cancelled. No changes made."; exit 0; }

while [ "$#" -gt 0 ]; do
  case "$1" in
    --dir) INSTALL_DIR="${2:?Missing installation directory}"; shift ;;
    --keep-data) KEEP=1 ;;
    --remove-all) PURGE=1; REMOVE_IMAGE=1 ;;
    --purge) PURGE=1 ;;
    --remove-image) REMOVE_IMAGE=1 ;;
    -y|--yes) ASSUME_YES=1 ;;
    -h|--help) usage; exit 0 ;;
    *) fail "Unknown option $1. Run uninstall --help." ;;
  esac
  shift
done
[ "$KEEP$PURGE" != 11 ] || fail "Choose either keep data or erase data."

run_root() {
  if [ "$CASK" = 1 ] || [ "$(id -u)" -eq 0 ]; then
    "$@"
  elif command -v sudo >/dev/null 2>&1; then
    sudo "$@"
  else
    "$@"
  fi
}

case "$INSTALL_DIR" in /*) ;; *) fail "Specify an absolute installation path." ;; esac
[ -d "$INSTALL_DIR" ] && [ ! -L "$INSTALL_DIR" ] || fail "No installation at $INSTALL_DIR"
INSTALL_DIR="$(cd "$INSTALL_DIR" && pwd -P)"
case "$INSTALL_DIR" in /|*[!a-zA-Z0-9_./-]*) fail "Unsafe installation path." ;; esac
DATA="$INSTALL_DIR/data"
COMPOSE="$INSTALL_DIR/docker-compose.yml"
UNIT=/etc/systemd/system/outpost.service
MARKER="$INSTALL_DIR/.outpost-data"
for path in "$DATA" "$COMPOSE" "$INSTALL_DIR/.env" "$MARKER" "$INSTALL_DIR/.previous-image"; do
  [ ! -L "$path" ] || fail "Refusing symlink $path"
done
[ ! -e "$INSTALL_DIR/.outpost-update.lock" ] || fail "An update is in progress."
if [ -f "$COMPOSE" ] && grep -Fqx '    container_name: gaksch-outpost' "$COMPOSE" &&
    grep -Fqx "OUTPOST_HOST_DATA_DIR=$DATA" "$INSTALL_DIR/.env"; then
  MODE=docker
elif [ "$CASK" = 0 ] && [ -f "$UNIT" ] && grep -Fqx "Environment=OUTPOST_DATA_DIR=$DATA" "$UNIT" &&
    grep -Fqx 'ExecStart=/usr/local/bin/outpost' "$UNIT"; then
  MODE=binary
elif [ ! -e "$COMPOSE" ] && [ ! -e "$INSTALL_DIR/.env" ] &&
    [ -f "$MARKER" ] && grep -Fqx "$DATA" "$MARKER"; then
  MODE=retained
else
  fail "No matching Outpost installation found. Check --dir."
fi

if [ "$ASSUME_YES" = 0 ]; then
  if [ "$KEEP$PURGE$REMOVE_IMAGE" = 000 ]; then
    ( : <>/dev/tty ) 2>/dev/null || fail "No terminal. Specify --keep-data or --remove-all --yes."
    {
      printf 'Uninstall Gaksch Outpost from %s?\n' "$INSTALL_DIR"
      printf '1. Keep data (default) — remove the panel and its game containers. Keep worlds, backups, settings and images.\n'
      printf '2. Remove all — also erase all local data and remove unused Outpost and game images.\n'
      printf '3. Cancel\nChoose [1/2/3]: '
    } >/dev/tty
    IFS= read -r choice </dev/tty || cancel
    case "$choice" in
      ''|1) KEEP=1 ;;
      2) PURGE=1; REMOVE_IMAGE=1 ;;
      *) cancel ;;
    esac
  fi
  if [ "$PURGE" = 1 ]; then
    ( : <>/dev/tty ) 2>/dev/null || fail "Erasing data requires a terminal or explicit --yes."
    printf 'Permanently erase %s including worlds, accounts, keys and local backups? Type DELETE to confirm: ' "$DATA" >/dev/tty
    IFS= read -r answer </dev/tty || cancel
    [ "$answer" = DELETE ] || cancel
  fi
fi
if [ "$MODE" = retained ] && [ "$PURGE" = 0 ]; then
  log "Already uninstalled. Retained data unchanged."
  exit 0
fi

DOCKER=docker
if ! docker info >/dev/null 2>&1; then
  if [ "$(uname -s)" != Linux ] || ! run_root docker info >/dev/null 2>&1; then fail "Start the original Docker engine before uninstalling."; fi
  DOCKER="run_root docker"
fi
engine=$($DOCKER info --format '{{.ID}}')
[ -n "$engine" ] || fail "Cannot identify Docker engine."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
trap 'exit 1' HUP INT TERM
: >"$work/images"
: >"$work/containers"
panel=""
helper=""
network=""
mount_source() {
  $DOCKER inspect -f '{{range .Mounts}}{{if and (eq .Type "bind") (eq .Destination "/data")}}{{.Source}}{{end}}{{end}}' "$1"
}
# Store exact references and IDs. Never prune the engine or force-delete a tag.
remember_image() {
  ref=$($DOCKER inspect -f '{{.Config.Image}}' "$1")
  image_id=$($DOCKER inspect -f '{{.Image}}' "$1")
  printf '%s %s %s\n' "$2" "$image_id" "$ref" >>"$work/images"
}

if [ "$MODE" = docker ]; then
  panel=$($DOCKER ps -aq --no-trunc --filter 'label=com.docker.compose.service=outpost' --filter "label=com.docker.compose.project.working_dir=$INSTALL_DIR" --filter 'name=^/gaksch-outpost$')
  if [ -n "$panel" ]; then
    case "$(mount_source "$panel")" in "$DATA"|"/host_mnt$DATA") ;; *) fail "Panel data mount mismatch." ;; esac
    helper=$($DOCKER inspect -f '{{.Image}}' "$panel")
    remember_image "$panel" panel
    project=$($DOCKER inspect -f '{{index .Config.Labels "com.docker.compose.project"}}' "$panel")
    network=$($DOCKER inspect -f '{{range .NetworkSettings.Networks}}{{println .NetworkID}}{{end}}' "$panel" | head -n 1)
    if [ -n "$network" ] && [ "$($DOCKER network inspect -f '{{index .Labels "com.docker.compose.project"}}/{{index .Labels "com.docker.compose.network"}}' "$network")" != "$project/default" ]; then network=""; fi
  else
    fail "No matching panel in the current Docker context. Check the installation path and Docker engine."
  fi
  if [ -f "$INSTALL_DIR/.previous-image" ]; then
    previous=$(sed -n 's/^PREV_IMAGE_ID=//p' "$INSTALL_DIR/.previous-image")
    prev_ref=$(sed -n 's/^PREV_IMAGE_REF=//p' "$INSTALL_DIR/.previous-image")
    if [ -n "$previous" ] && [ -n "$prev_ref" ]; then
      printf 'rollback %s %s\nrollback %s gaksch-outpost:rollback\n' "$previous" "$prev_ref" "$previous" >>"$work/images"
    fi
  fi
elif [ "$MODE" = retained ]; then
  saved_engine=$(sed -n 's/^engine=//p' "$MARKER")
  [ -z "$saved_engine" ] || [ "$saved_engine" = "$engine" ] || fail "Use the original Docker context."
  helper=$(sed -n 's/^helper=//p' "$MARKER")
  sed -n 's/^image=//p' "$MARKER" >"$work/images"
fi

ids=$($DOCKER ps -aq --no-trunc --filter label=outpost.managed=true)
for id in $ids; do
  case "$(mount_source "$id")" in
    "$DATA/servers/"?*|"/host_mnt$DATA/servers/"?*)
      printf '%s\n' "$id" >>"$work/containers"
      remember_image "$id" game ;;
  esac
done

# OrbStack may keep /opt entirely inside its Linux VM. Use the same bind
# source as the panel. --mount never creates a missing source. No socket,
# network, pulls or host-wide filesystem access in the helper.
data_helper() {
  # shellcheck disable=SC2016 # The container shell expands its own arguments.
  $DOCKER run --rm --pull never --network none --read-only --security-opt no-new-privileges \
    --cap-drop ALL --cap-add DAC_OVERRIDE --user 0:0 \
    --mount "type=bind,source=$DATA,target=/data,bind-recursive=disabled$1" \
    --entrypoint /bin/sh "$helper" -ec '
      cd /data
      test -s outpost.db && test ! -L outpost.db && test -f outpost.db || exit 1
      test -f jwt.secret && test ! -L jwt.secret || exit 1
      if [ "$1" = probe ]; then
        test -f "$3" && test ! -L "$3" && sha256sum "$3"
      elif [ "$1" = erase ]; then
        test "$(sha256sum jwt.secret)" = "$2" || exit 1
        find . -xdev -mindepth 1 -delete
        test -z "$(ls -A)"
      else
        sha256sum jwt.secret
      fi
    ' sh "$2" "${identity:-}" "${probe_name:-}"
}

if [ "$PURGE" = 1 ]; then
  # Refuse to erase a directory also mounted by a different container.
  all=$($DOCKER ps -aq --no-trunc)
  for id in $all; do
    if [ "$id" = "$panel" ] || grep -Fqx "$id" "$work/containers"; then continue; fi
    sources=$($DOCKER inspect -f '{{range .Mounts}}{{if eq .Type "bind"}}{{println .Source}}{{end}}{{end}}' "$id")
    while IFS= read -r source; do
      case "$source" in "$DATA"|"$DATA/"*|"/host_mnt$DATA"|"/host_mnt$DATA/"*) fail "Another container mounts Outpost data. No changes made." ;; esac
    done <<EOF
$sources
EOF
  done
  if [ "$MODE" = retained ] && [ -n "$helper" ] && ! $DOCKER image inspect -- "$helper" >/dev/null 2>&1; then
    helper=""
  fi
  if [ "$MODE" = retained ] && [ -z "$helper" ] && ! run_root test -s "$DATA/outpost.db"; then
    # Older retention markers only recorded the path. Use a local panel
    # image for the VM probe, but never mark that image for removal.
    helper=$($DOCKER image ls --no-trunc --format '{{.Repository}} {{.ID}}' | awk '$1=="outpost-cloudflare" {print $2;exit}')
  fi
  if [ -n "$helper" ]; then
    [ "$($DOCKER image inspect --format '{{.Id}}' -- "$helper")" = "$helper" ] || fail "Original panel image unavailable."
    identity=$(data_helper ',readonly' check) || fail "Cannot verify Docker data at $DATA. No changes made."
    if [ "$CASK" = 1 ]; then
      # Linux Docker can write a root-only key. Verify the exact same
      # directory from both sides without reading that key on the host.
      probe=$(mktemp "$DATA/.outpost-mount.XXXXXXXX")
      probe_name=${probe##*/}
      if ! openssl rand -hex 32 >"$probe" ||
          ! host_hash=$(openssl dgst -sha256 "$probe") ||
          ! mounted_hash=$(data_helper ',readonly' probe) ||
          [ "${host_hash##* }" != "${mounted_hash%% *}" ]; then
        rm -f "$probe"
        fail "Host and Docker data differ. No data removed."
      fi
      rm -f "$probe"
    elif run_root test -s "$DATA/outpost.db"; then
      host_hash=$(run_root openssl dgst -sha256 "$DATA/jwt.secret" | awk '{print $NF}')
      [ -n "$host_hash" ] && [ "$host_hash" = "${identity%% *}" ] || fail "Host and Docker data differ. No changes made."
    fi
  else
    if [ -L "$DATA/outpost.db" ] || ! run_root test -s "$DATA/outpost.db" || ! run_root test -f "$DATA/jwt.secret"; then
      fail "No verified local database. Check the original Docker context and panel image."
    fi
  fi
fi

if [ -n "$panel" ]; then
  $DOCKER stop "$panel" >/dev/null
  $DOCKER rm "$panel" >/dev/null
elif [ "$MODE" = binary ]; then
  run_root systemctl disable --now outpost
  run_root rm -f "$UNIT" /usr/local/bin/outpost
  run_root systemctl daemon-reload
fi
while IFS= read -r id; do
  $DOCKER stop "$id" >/dev/null
  $DOCKER rm "$id" >/dev/null
done <"$work/containers"
if [ "$PURGE" = 1 ]; then
  if [ -n "$helper" ]; then
    data_helper '' erase || fail "Docker data removal failed. Check $DATA."
    run_root rmdir "$DATA" 2>/dev/null || log "Docker data erased. Host directory left in place."
  else
    run_root rm -rf "$DATA"
  fi
  run_root rm -f "$MARKER"
  log "Removed local Outpost data. Remote backups are unchanged."
else
  marker=$(run_root mktemp "$INSTALL_DIR/.outpost-data.XXXXXXXX")
  {
    printf '%s\nengine=%s\nhelper=%s\n' "$DATA" "$engine" "$helper"
    sed 's/^/image=/' "$work/images"
  } | run_root tee "$marker" >/dev/null
  run_root chmod 0644 "$marker"
  run_root mv -f "$marker" "$MARKER"
  log "Preserved local data at $DATA in the original Docker context."
fi
if [ -n "$network" ]; then
  $DOCKER network rm "$network" >/dev/null || log "Network retained because it may be shared."
fi
if [ "$REMOVE_IMAGE" = 1 ]; then
  while read -r kind image_id ref; do
    if [ "$PURGE" = 0 ] && [ "$kind" != panel ]; then continue; fi
    case "$ref" in ''|-*|sha256:*|*@*|*[!a-zA-Z0-9./:_-]*) continue ;; esac
    current=$($DOCKER image inspect -f '{{.Id}}' -- "$ref" 2>/dev/null || true)
    [ "$current" = "$image_id" ] || continue
    used=$($DOCKER ps -aq --filter "ancestor=$image_id")
    if [ -n "$used" ]; then
      log "Keeping shared image $ref."
    else
      if $DOCKER image rm --no-prune -- "$ref" >/dev/null; then log "Removed $ref."; else log "Keeping image $ref."; fi
    fi
  done <"$work/images"
fi
if [ "$CASK" = 0 ] && [ -f /usr/local/bin/outpost-ctl ] && grep -Fqx "INSTALL_DIR=\"$INSTALL_DIR\"" /usr/local/bin/outpost-ctl; then
  run_root rm -f /usr/local/bin/outpost-ctl
fi
if [ "$CASK" = 1 ] && [ "$PURGE" = 0 ]; then
  log "Kept Homebrew configuration for reinstallation."
  exit 0
fi
if [ "$MODE" = docker ]; then
  run_root rm -f "$COMPOSE" "$INSTALL_DIR/.env" "$INSTALL_DIR/.previous-image"
fi
if [ "$MODE" != retained ]; then run_root rm -f "$INSTALL_DIR/uninstall.sh"; fi
run_root rmdir "$INSTALL_DIR" 2>/dev/null || true
log "Uninstall complete. Homebrew manages its package separately."
