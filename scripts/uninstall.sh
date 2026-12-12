#!/bin/sh
set -eu

# Gaksch Outpost Uninstaller
# Usage:
#   curl -fsSL https://outpost.gaksch.net/uninstall.sh | sh
#   curl -fsSL https://outpost.gaksch.net/uninstall.sh | sh -s -- --purge --yes

INSTALL_DIR="${OUTPOST_INSTALL_DIR:-/opt/outpost}"
PURGE=0
REMOVE_IMAGE=0
ASSUME_YES=0

usage() {
  cat <<EOF
Gaksch Outpost Uninstaller

Options:
  --dir <path>       Install directory (default: /opt/outpost)
  --purge            Remove Outpost data (worlds, backups and SQLite DB)
  --remove-image     Remove the Outpost Docker image
  -y, --yes          Skip confirmation prompts
  -h, --help         Show help
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --dir) INSTALL_DIR="$2"; shift 2 ;;
    --purge) PURGE=1; shift 1 ;;
    --remove-image) REMOVE_IMAGE=1; shift 1 ;;
    -y|--yes) ASSUME_YES=1; shift 1 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "Unknown option: $1" >&2; usage; exit 1 ;;
  esac
done

log() { printf '[outpost] %s\n' "$1"; }

run_root() {
  if [ "$(id -u)" -eq 0 ]; then
    "$@"
  elif command -v sudo >/dev/null 2>&1; then
    sudo "$@"
  else
    "$@"
  fi
}

case "$INSTALL_DIR" in
  /*) ;;
  *) log "Specify an absolute installation path."; exit 1 ;;
esac
[ -d "$INSTALL_DIR" ] && [ ! -L "$INSTALL_DIR" ] || { log "No installation at $INSTALL_DIR"; exit 1; }
INSTALL_DIR="$(cd "$INSTALL_DIR" && pwd -P)"
[ "$INSTALL_DIR" != / ] && [ ! -L "$INSTALL_DIR/data" ] || exit 1
DATA="$INSTALL_DIR/data"
COMPOSE="$INSTALL_DIR/docker-compose.yml"
UNIT=/etc/systemd/system/outpost.service
MODE=""
if [ -f "$COMPOSE" ] && [ ! -L "$COMPOSE" ] &&
    grep -Fqx '    container_name: gaksch-outpost' "$COMPOSE" &&
    grep -Fqx "OUTPOST_HOST_DATA_DIR=$DATA" "$INSTALL_DIR/.env"; then
  MODE=docker
elif [ -f "$UNIT" ] && grep -Fqx "Environment=OUTPOST_DATA_DIR=$DATA" "$UNIT" &&
    grep -Fqx 'ExecStart=/usr/local/bin/outpost' "$UNIT"; then
  MODE=binary
elif [ "$PURGE" -eq 1 ] && [ -f "$DATA/outpost.db" ] && [ -f "$INSTALL_DIR/.outpost-data" ] &&
    grep -Fqx "$DATA" "$INSTALL_DIR/.outpost-data"; then
  MODE=retained
else
  log "No matching Outpost installation found. Check --dir."
  exit 1
fi

if [ "$PURGE" -eq 1 ] && [ "$ASSUME_YES" -eq 0 ]; then
  if [ -r /dev/tty ]; then
    printf 'This will stop Outpost, remove its game containers, and DELETE %s (worlds, backups, DB). Continue? [y/N] ' "$INSTALL_DIR" > /dev/tty
    read -r ans < /dev/tty || ans=""
    case "$ans" in
      y|Y|yes|YES) ;;
      *) log "Cancelled."; exit 0 ;;
    esac
  else
    log "Error: --purge requires confirmation. Re-run with --purge --yes."
    exit 1
  fi
fi

DOCKER=""
if command -v docker >/dev/null 2>&1; then
  if docker info >/dev/null 2>&1; then
    DOCKER="docker"
  elif run_root docker info >/dev/null 2>&1; then
    DOCKER="run_root docker"
  fi
fi

[ -n "$DOCKER" ] || { log "Start Docker before removing Outpost."; exit 1; }
if [ "$MODE" = docker ]; then
  # Compose project names can collide. Match the working directory too.
  panel="$($DOCKER ps -aq --filter 'label=com.docker.compose.service=outpost' --filter "label=com.docker.compose.project.working_dir=$INSTALL_DIR" --filter 'name=^/gaksch-outpost$')"
  if [ -n "$panel" ]; then
    $DOCKER stop "$panel" >/dev/null
    $DOCKER rm "$panel" >/dev/null
  elif [ -n "$($DOCKER ps -aq --filter 'name=^/gaksch-outpost$')" ]; then
    log "The panel belongs to a different Compose project. No files removed."
    exit 1
  fi
elif [ "$MODE" = binary ]; then
  run_root systemctl disable --now outpost
  run_root rm -f "$UNIT" /usr/local/bin/outpost
  run_root systemctl daemon-reload
fi

# A host may run several panels. Only select bind mounts in this data tree.
ids="$($DOCKER ps -aq --filter label=outpost.managed=true)"
for id in $ids; do
  src="$($DOCKER inspect --format '{{range .Mounts}}{{if and (eq .Type "bind") (eq .Destination "/data")}}{{.Source}}{{end}}{{end}}' "$id")"
  case "$src" in
    "$DATA/servers/"?*|"/host_mnt$DATA/servers/"?*)
      $DOCKER stop "$id" >/dev/null
      $DOCKER rm "$id" >/dev/null ;;
  esac
done
if [ "$MODE" = docker ] && [ "$REMOVE_IMAGE" -eq 1 ]; then
  img="$(sed -n 's/^OUTPOST_IMAGE=//p' "$INSTALL_DIR/.env" | head -n1)"
  if [ -n "$img" ]; then $DOCKER image rm -- "$img" || log "Image retained"; fi
fi
if [ -f /usr/local/bin/outpost-ctl ] && grep -Fqx "INSTALL_DIR=\"$INSTALL_DIR\"" /usr/local/bin/outpost-ctl; then
  run_root rm -f /usr/local/bin/outpost-ctl
fi
if [ "$PURGE" -eq 1 ]; then
  run_root rm -rf "$DATA"
  run_root rm -f "$INSTALL_DIR/.outpost-data"
else
  marker="$(run_root mktemp "$INSTALL_DIR/.outpost-data.XXXXXX")"
  printf '%s\n' "$DATA" | run_root tee "$marker" >/dev/null
  run_root chmod 0644 "$marker"
  run_root mv -f "$marker" "$INSTALL_DIR/.outpost-data"
  log "Preserved worlds, backups and database in $DATA."
fi
if [ "$MODE" = docker ]; then
  run_root rm -f "$COMPOSE" "$INSTALL_DIR/.env" "$INSTALL_DIR/.previous-image"
fi
if [ "$MODE" != retained ]; then run_root rm -f "$INSTALL_DIR/uninstall.sh"; fi
run_root rmdir "$INSTALL_DIR" 2>/dev/null || true
log "Uninstall complete."
