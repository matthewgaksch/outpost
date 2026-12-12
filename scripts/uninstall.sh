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
  --purge            Remove all data (worlds, backups, SQLite DB) and install directory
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

if [ "$PURGE" -eq 1 ] && [ "$ASSUME_YES" -eq 0 ]; then
  if [ -r /dev/tty ]; then
    printf 'This will stop Outpost, remove all managed game containers, and DELETE %s (worlds, backups, DB). Continue? [y/N] ' "$INSTALL_DIR" > /dev/tty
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

# 1. Stop Docker Compose deployment (or standalone gaksch-outpost container) if present
if [ -n "$DOCKER" ]; then
  if [ -f "$INSTALL_DIR/docker-compose.yml" ]; then
    log "Stopping Docker Compose stack in $INSTALL_DIR..."
    (cd "$INSTALL_DIR" && $DOCKER compose down) || true
  fi
  if $DOCKER ps -aq --filter name='^/gaksch-outpost$' 2>/dev/null | grep -q .; then
    log "Removing gaksch-outpost container..."
    $DOCKER rm -f gaksch-outpost >/dev/null 2>&1 || true
  fi
fi

# 2. Stop systemd service & binaries if present
if command -v systemctl >/dev/null 2>&1 && [ -f "/etc/systemd/system/outpost.service" ]; then
  log "Stopping and removing systemd service..."
  run_root systemctl disable --now outpost || true
  run_root rm -f /etc/systemd/system/outpost.service
  run_root systemctl daemon-reload || true
fi
if [ -f "/usr/local/bin/outpost" ]; then
  log "Removing /usr/local/bin/outpost..."
  run_root rm -f /usr/local/bin/outpost
fi
if [ -f "/usr/local/bin/outpost-ctl" ]; then
  log "Removing /usr/local/bin/outpost-ctl..."
  run_root rm -f /usr/local/bin/outpost-ctl
fi

# 3. Stop and remove managed game server containers
if [ -n "$DOCKER" ]; then
  MANAGED_IDS="$($DOCKER ps -aq --filter label=outpost.managed=true 2>/dev/null || true)"
  if [ -n "$MANAGED_IDS" ]; then
    log "Removing Outpost-managed game containers..."
    # shellcheck disable=SC2086
    $DOCKER rm -f $MANAGED_IDS >/dev/null 2>&1 || true
  fi
  if [ "$REMOVE_IMAGE" -eq 1 ]; then
    IMG="ghcr.io/matthewgaksch/outpost:latest"
    if [ -f "$INSTALL_DIR/.env" ]; then
      ENV_IMG="$(grep -E '^OUTPOST_IMAGE=' "$INSTALL_DIR/.env" | head -n1 | cut -d= -f2- || true)"
      [ -n "$ENV_IMG" ] && IMG="$ENV_IMG"
    fi
    log "Removing image $IMG..."
    $DOCKER rmi "$IMG" >/dev/null 2>&1 || true
  fi
fi

# 4. Handle data & config files
if [ "$PURGE" -eq 1 ]; then
  if [ -d "$INSTALL_DIR" ]; then
    log "Purging $INSTALL_DIR..."
    run_root rm -rf "$INSTALL_DIR"
  fi
  log "Uninstall complete. All data removed."
else
  run_root rm -f "$INSTALL_DIR/docker-compose.yml" "$INSTALL_DIR/.env" "$INSTALL_DIR/uninstall.sh" 2>/dev/null || true
  log "Uninstall complete."
  if [ -d "$INSTALL_DIR/data" ]; then
    log "Preserved world/database data at: $INSTALL_DIR/data (use --purge to remove)."
  fi
fi
