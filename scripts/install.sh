#!/bin/sh
set -eu

# Gaksch Outpost Installer (Docker container by default, or native systemd binary with --binary)
# Usage:
#   curl -fsSL https://outpost.gaksch.net/install.sh | sh
#   curl -fsSL https://outpost.gaksch.net/install.sh | sh -s -- --port 8080 --sftp-port 2022

INSTALL_DIR="${OUTPOST_INSTALL_DIR:-/opt/outpost}"
# The standalone website substitutes its verified download helper here.
DISTRIBUTION=registry
# OUTPOST_DISTRIBUTION_HELPER
PORT_SET="${OUTPOST_PORT:+1}"
SFTP_SET="${OUTPOST_SFTP_PORT:+1}"
PORT="${OUTPOST_PORT:-8080}"
SFTP_PORT="${OUTPOST_SFTP_PORT:-2022}"
PUBLIC_HOST="${OUTPOST_PUBLIC_HOST:-}"
IMAGE_SET="${OUTPOST_IMAGE:+1}"
IMAGE="${OUTPOST_IMAGE:-ghcr.io/matthewgaksch/outpost:latest}"
TRUSTED_PROXIES="${OUTPOST_TRUSTED_PROXIES:-}"
INTERACTIVE=1
CHECK_PORTS=0
MODE="docker"
REPO="matthewgaksch/outpost"

usage() {
  cat <<EOF
Gaksch Outpost Installer

Options:
  --dir <path>              Install directory (default: /opt/outpost)
  --port <port>             Web UI / API port (default: 8080)
  --sftp-port <port>        SFTP port (default: 2022)
  --host <host>             Public IP or domain shown in connection addresses
  --image <image>           Override the default Docker image
  --trusted-proxies <cidrs> Comma-separated reverse proxy IPs or CIDRs
  --binary                  Install native static binary + systemd service (Linux)
  --check-ports             Report conflicts without installing or changing anything
  --non-interactive         Fail on port conflicts without prompting
  -h, --help                Show help
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --dir) INSTALL_DIR="$2"; shift 2 ;;
    --port) PORT="$2"; PORT_SET=1; shift 2 ;;
    --sftp-port) SFTP_PORT="$2"; SFTP_SET=1; shift 2 ;;
    --host) PUBLIC_HOST="$2"; shift 2 ;;
    --image) IMAGE="$2"; IMAGE_SET=1; shift 2 ;;
    --trusted-proxies) TRUSTED_PROXIES="$2"; shift 2 ;;
    --binary) MODE="binary"; shift 1 ;;
    --non-interactive) INTERACTIVE=0; shift ;;
    --check-ports) CHECK_PORTS=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "Unknown option: $1" >&2; usage; exit 1 ;;
  esac
done

log() { printf '[outpost] %s\n' "$1"; }
err() { printf '[outpost] Error: %s\n' "$1" >&2; exit 1; }

need_cmd() {
  command -v "$1" >/dev/null 2>&1
}

run_root() {
  if [ "$(id -u)" -eq 0 ]; then
    "$@"
  elif need_cmd sudo; then
    sudo "$@"
  else
    err "Root privileges or sudo required to run: $*"
  fi
}

install_root() {
  src="$1"
  dest="$2"
  mode="$3"
  dest_dir="$(dirname "$dest")"
  base="$(basename "$dest")"
  tmp="$(run_root mktemp "$dest_dir/.$base.XXXXXX")"
  run_root cp "$src" "$tmp"
  # UID and GID 0 are portable across Linux (root) and macOS (wheel).
  run_root chown 0:0 "$tmp"
  run_root chmod "$mode" "$tmp"
  run_root mv -f "$tmp" "$dest"
}

check_port_free() {
  p="$1"
  if need_cmd ss; then
    if ss -ltn 2>/dev/null | grep -qE "[:.]${p}[[:space:]]"; then
      return 1
    fi
  elif need_cmd lsof; then
    if lsof -nP -iTCP:"${p}" -sTCP:LISTEN >/dev/null 2>&1; then
      return 1
    fi
  fi
  return 0
}

detect_host_ip() {
  if need_cmd hostname; then
    ip="$(hostname -I 2>/dev/null | awk '{print $1}' || true)"
    if [ -n "$ip" ]; then
      printf '%s' "$ip"
      return
    fi
  fi
  if need_cmd ip; then
    ip="$(ip route get 1.1.1.1 2>/dev/null | awk '{for(i=1;i<=NF;i++) if($i=="src"){print $(i+1); exit}}' || true)"
    if [ -n "$ip" ]; then
      printf '%s' "$ip"
      return
    fi
  fi
  printf 'localhost'
}

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH_RAW="$(uname -m)"
case "$ARCH_RAW" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *) err "Unsupported CPU architecture: $ARCH_RAW" ;;
esac

log "Gaksch Outpost Installer (${OS}/${ARCH}, mode=${MODE})"

# Propose both endpoints before writing files. Read consent from the terminal
# so that curl | sh cannot consume the rest of the installer as a reply.
suggest_port() {
  candidate=$1
  attempts=0
  while [ "$attempts" -lt 100 ]; do
    candidate=$((candidate + 1))
    if [ "$candidate" -gt 65535 ]; then candidate=1024; fi
    if [ "$candidate" -ne "$2" ] && check_port_free "$candidate"; then
      printf '%s' "$candidate"
      return
    fi
    attempts=$((attempts + 1))
  done
  return 1
}

choose_ports() {
  proposed_web=$PORT
  proposed_sftp=$SFTP_PORT
  if ! check_port_free "$PORT"; then
    log "Dashboard TCP port $PORT is busy."
    proposed_web=$(suggest_port "$PORT" "$SFTP_PORT") || err "Specify an available dashboard port with --port."
  fi
  if ! check_port_free "$SFTP_PORT"; then
    log "SFTP TCP port $SFTP_PORT is busy."
    proposed_sftp=$(suggest_port "$SFTP_PORT" "$proposed_web") || err "Specify an available SFTP port with --sftp-port."
  fi
  if [ "$PORT" = "$proposed_web" ] && [ "$SFTP_PORT" = "$proposed_sftp" ]; then
    log "Dashboard TCP $PORT and SFTP TCP $SFTP_PORT are available."
    return
  fi
  log "To retry, add --port $proposed_web --sftp-port $proposed_sftp to your setup command."
  log "Setup installs outpost-ctl after the port check. Reinstalling the Homebrew formula won't free ports."
  if [ "$CHECK_PORTS" = 0 ] && [ "$INTERACTIVE" = 1 ] && ( : <>/dev/tty ) 2>/dev/null; then
    printf 'Use dashboard port %s and SFTP port %s for this installation? [y/N] ' "$proposed_web" "$proposed_sftp" >/dev/tty
    if IFS= read -r reply </dev/tty; then
      case "$reply" in
        y|Y|yes|YES|Yes) PORT=$proposed_web; SFTP_PORT=$proposed_sftp; return ;;
      esac
    fi
  fi
  err "Port conflict. No installation changes made."
}

# Check ports only on fresh install (skip when upgrading existing install)
FRESH=1
if [ -f "$INSTALL_DIR/docker-compose.yml" ] || [ -f "/etc/systemd/system/outpost.service" ]; then
  FRESH=0
fi

# A repeat installation must not move an existing dashboard or SFTP endpoint.
# Read only the expected numeric values, never execute the saved environment.
if [ "$FRESH" -eq 0 ] && [ "$MODE" = docker ] && [ -f "$INSTALL_DIR/.env" ]; then
  if [ -z "$PORT_SET" ]; then
    saved="$(sed -n 's/^OUTPOST_PORT=//p' "$INSTALL_DIR/.env")"
    PORT="${saved:-$PORT}"
  fi
  if [ -z "$SFTP_SET" ]; then
    saved="$(sed -n 's/^OUTPOST_SFTP_PORT=//p' "$INSTALL_DIR/.env")"
    SFTP_PORT="${saved:-$SFTP_PORT}"
  fi
fi
for number in "$PORT" "$SFTP_PORT"; do
  case "$number" in ''|*[!0-9]*) err "Invalid TCP port" ;; esac
  case "$number" in 0*) err "Use a decimal TCP port without leading zeros" ;; esac
  [ "$number" -ge 1 ] && [ "$number" -le 65535 ] || err "Invalid TCP port"
done
[ "$PORT" -ne "$SFTP_PORT" ] || err "Choose different web and SFTP ports"

if [ "$FRESH" -eq 1 ]; then
  if ! need_cmd ss && ! need_cmd lsof; then
    err "Install ss or lsof to check TCP ports before setup."
  fi
  choose_ports
else
  log "Existing installation detected. Skipping fresh port selection."
fi
if [ "$CHECK_PORTS" = 1 ]; then exit 0; fi

# Ensure Docker exists (needed for both modes because game servers run in containers)
if [ "$DISTRIBUTION" = cloudflare ]; then
  need_cmd openssl || err "Install OpenSSL for release verification."
  [ -z "$IMAGE_SET" ] || err "Custom images are unsupported on the signed channel."
  need_cmd curl || err "Install curl first."
  [ "$MODE" = docker ] || err "This preview supports Docker installation only."
  need_cmd docker || err "Install Docker with Compose v2 and start the engine first."
fi
if ! need_cmd docker; then
  if [ "$OS" = "linux" ]; then
    log "Docker not found. Installing Docker..."
    if need_cmd curl; then
      curl -fsSL https://get.docker.com | run_root sh
    elif need_cmd wget; then
      wget -qO- https://get.docker.com | run_root sh
    else
      err "curl or wget is required to install Docker"
    fi
    if need_cmd systemctl; then
      run_root systemctl enable --now docker || true
    fi
  else
    err "Docker is not installed. Please install Docker Desktop / OrbStack first."
  fi
fi

if ! docker info >/dev/null 2>&1; then
  if run_root docker info >/dev/null 2>&1; then
    DOCKER="run_root docker"
  else
    err "Docker daemon is not running. Start Docker and re-run."
  fi
else
  DOCKER="docker"
fi

if [ "$MODE" = "docker" ]; then
  if ! $DOCKER compose version >/dev/null 2>&1; then
    err "Docker Compose v2 plugin is required (docker compose)."
  fi
fi

case "$INSTALL_DIR" in
  /*) ;;
  *) err "Use an absolute installation directory" ;;
esac
case "$INSTALL_DIR" in
  /|*[!a-zA-Z0-9_./-]*|*/../*|*/..) err "Choose a dedicated installation path without spaces or special characters" ;;
esac
if [ -L "$INSTALL_DIR" ] || [ -L "$INSTALL_DIR/data" ]; then err "Choose a regular directory"; fi
if [ "$MODE" = docker ] && [ -f "$INSTALL_DIR/docker-compose.yml" ] &&
    ! grep -Fqx '    container_name: gaksch-outpost' "$INSTALL_DIR/docker-compose.yml"; then
  err "The destination contains a different Compose project."
fi
if [ "$FRESH" = 1 ] && [ "$MODE" = docker ] && [ -e "$INSTALL_DIR/.env" ]; then
  err "Refusing to replace an unrelated .env file."
fi
REUSE=0
CHANNEL=""
if [ "$DISTRIBUTION" = cloudflare ]; then
  CHANNEL=preview
  if [ "$FRESH" = 0 ]; then
    if [ ! -f "$INSTALL_DIR/docker-compose.yml" ] || ! grep -q '^OUTPOST_IMAGE=outpost-cloudflare:' "$INSTALL_DIR/.env"; then
      err "Cannot switch installation type."
    fi
    REUSE=1
    saved=$(sed -n 's/^OUTPOST_CHANNEL=//p' "$INSTALL_DIR/.env")
    CHANNEL="${saved:-preview}"
    case "$CHANNEL" in preview|stable|development) ;; *) err "Unrecognized channel" ;; esac
  fi
fi
case "$PUBLIC_HOST$TRUSTED_PROXIES" in *[!a-zA-Z0-9_.,:/@*-]*) err "Invalid host or proxy list" ;; esac
SEQUENCE=""
LOCAL_IMAGE=0
if [ "$DISTRIBUTION" = cloudflare ] && [ "$REUSE" = 0 ]; then
  IMAGE="$(download_outpost_image "$DOCKER")" || err "Could not verify or load the Docker image."
  SEQUENCE="${IMAGE##* }"
  IMAGE="${IMAGE% *}"
  LOCAL_IMAGE=1
fi
run_root mkdir -p "$INSTALL_DIR/data"
INSTALL_DIR="$(cd "$INSTALL_DIR" && pwd -P)"
case "$INSTALL_DIR" in *[!a-zA-Z0-9_./-]*) err "Choose a regular installation path" ;; esac
[ "$INSTALL_DIR" != / ] || err "The root directory is not an installation location"
HOST_DATA_DIR="$(cd "$INSTALL_DIR/data" && pwd -P)"

if [ "$REUSE" = 1 ]; then
  log "Keeping the existing Compose configuration and updating through outpost-ctl."
elif [ "$MODE" = "docker" ]; then
  BIND_PREFIX=""
  if [ "$DISTRIBUTION" = cloudflare ]; then
    if [ "$FRESH" -eq 1 ] || grep -q '^OUTPOST_BIND_PREFIX=127.0.0.1:$' "$INSTALL_DIR/.env" 2>/dev/null; then
      BIND_PREFIX="127.0.0.1:"
      PUBLIC_HOST="${PUBLIC_HOST:-127.0.0.1}"
    fi
  fi
  ENV_TMP="$(mktemp)"
  cat > "$ENV_TMP" <<EOF
OUTPOST_BIND_PREFIX=${BIND_PREFIX}
OUTPOST_PORT=${PORT}
OUTPOST_SFTP_PORT=${SFTP_PORT}
OUTPOST_IMAGE=${IMAGE}
OUTPOST_CHANNEL=${CHANNEL}
OUTPOST_SEQUENCE=${SEQUENCE}
OUTPOST_HOST_DATA_DIR=${HOST_DATA_DIR}
OUTPOST_PUBLIC_HOST=${PUBLIC_HOST}
OUTPOST_TRUSTED_PROXIES=${TRUSTED_PROXIES}
OUTPOST_CONTAINER_UID=1000
OUTPOST_CONTAINER_GID=1000
EOF
  install_root "$ENV_TMP" "$INSTALL_DIR/.env" 0644
  rm -f "$ENV_TMP"

  COMP_TMP="$(mktemp)"
  cat > "$COMP_TMP" <<'EOF'
services:
  outpost:
    image: ${OUTPOST_IMAGE:-ghcr.io/matthewgaksch/outpost:latest}
    container_name: gaksch-outpost
    restart: unless-stopped
    ports:
      - "${OUTPOST_BIND_PREFIX:-}${OUTPOST_PORT:-8080}:8080"
      - "${OUTPOST_BIND_PREFIX:-}${OUTPOST_SFTP_PORT:-2022}:2022"
    environment:
      - OUTPOST_LISTEN=:8080
      - OUTPOST_DATA_DIR=/data
      - OUTPOST_HOST_DATA_DIR=${OUTPOST_HOST_DATA_DIR}
      - OUTPOST_DOCKER_HOST=unix:///var/run/docker.sock
      - OUTPOST_PUBLIC_HOST=${OUTPOST_PUBLIC_HOST:-}
      - OUTPOST_TRUSTED_PROXIES=${OUTPOST_TRUSTED_PROXIES:-}
      - OUTPOST_CONTAINER_UID=${OUTPOST_CONTAINER_UID:-1000}
      - OUTPOST_CONTAINER_GID=${OUTPOST_CONTAINER_GID:-1000}
      - OUTPOST_SFTP_ENABLED=true
      - OUTPOST_SFTP_LISTEN=:2022
      - OUTPOST_INSTALL_MODE=docker
      - OUTPOST_CHANNEL=${OUTPOST_CHANNEL:-}
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
      - ${OUTPOST_HOST_DATA_DIR}:/data
EOF
  install_root "$COMP_TMP" "$INSTALL_DIR/docker-compose.yml" 0644
  rm -f "$COMP_TMP"

  # Compose gives exported variables precedence over the reviewed .env file.
  unset OUTPOST_PORT OUTPOST_SFTP_PORT OUTPOST_BIND_PREFIX OUTPOST_HOST_DATA_DIR OUTPOST_IMAGE OUTPOST_CHANNEL
  log "Starting ${IMAGE}..."
  if [ "$LOCAL_IMAGE" -eq 1 ]; then
    (cd "$INSTALL_DIR" && $DOCKER compose up -d --pull never)
  else
    (cd "$INSTALL_DIR" && $DOCKER compose pull && $DOCKER compose up -d)
  fi
else
  [ "$OS" = "linux" ] || err "--binary mode is supported on Linux with systemd"
  need_cmd systemctl || err "systemd is required for --binary mode"

  ASSET="outpost-${OS}-${ARCH}"
  BIN_URL="https://github.com/${REPO}/releases/latest/download/${ASSET}"
  SUM_URL="https://github.com/${REPO}/releases/latest/download/checksums.txt"
  BIN_TMP="$(mktemp)"
  SUM_TMP="$(mktemp)"
  log "Downloading ${BIN_URL}..."
  if need_cmd curl; then
    curl -fsSL "$SUM_URL" -o "$SUM_TMP"
    curl -fsSL "$BIN_URL" -o "$BIN_TMP"
  else
    wget -qO "$SUM_TMP" "$SUM_URL"
    wget -qO "$BIN_TMP" "$BIN_URL"
  fi
  EXPECTED_SUM="$(awk -v a="$ASSET" '{f=$2; sub(/^\*/, "", f); sub(/^\.\//, "", f); if (f == a) {print tolower($1); exit}}' "$SUM_TMP")"
  [ -n "$EXPECTED_SUM" ] || err "Checksum entry for ${ASSET} not found in checksums.txt"
  if need_cmd sha256sum; then
    ACTUAL_SUM="$(sha256sum "$BIN_TMP" | awk '{print tolower($1)}')"
  else
    ACTUAL_SUM="$(shasum -a 256 "$BIN_TMP" | awk '{print tolower($1)}')"
  fi
  if [ "$ACTUAL_SUM" != "$EXPECTED_SUM" ]; then
    err "SHA-256 verification failed for ${ASSET}"
  fi
  rm -f "$SUM_TMP"
  install_root "$BIN_TMP" /usr/local/bin/outpost 0755
  rm -f "$BIN_TMP"

  SVC_TMP="$(mktemp)"
  cat > "$SVC_TMP" <<EOF
[Unit]
Description=Gaksch Outpost
After=network.target docker.service
Requires=docker.service

[Service]
Type=simple
WorkingDirectory=${INSTALL_DIR}
Environment=OUTPOST_LISTEN=:${PORT}
Environment=OUTPOST_DATA_DIR=${HOST_DATA_DIR}
Environment=OUTPOST_HOST_DATA_DIR=${HOST_DATA_DIR}
Environment=OUTPOST_SFTP_LISTEN=:${SFTP_PORT}
Environment=OUTPOST_PUBLIC_HOST=${PUBLIC_HOST}
Environment=OUTPOST_TRUSTED_PROXIES=${TRUSTED_PROXIES}
Environment=OUTPOST_INSTALL_MODE=binary
ExecStart=/usr/local/bin/outpost
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
EOF
  run_root cp "$SVC_TMP" /etc/systemd/system/outpost.service
  rm -f "$SVC_TMP"
  run_root systemctl daemon-reload
  run_root systemctl enable --now outpost
fi

# Always write self-contained uninstaller into $INSTALL_DIR/uninstall.sh
UNINST_TMP="$(mktemp)"
cat > "$UNINST_TMP" <<'UNINSTALL_EOF'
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
UNINSTALL_EOF
install_root "$UNINST_TMP" "$INSTALL_DIR/uninstall.sh" 0755
rm -f "$UNINST_TMP"

# Install convenience outpost-ctl helper
CTL_TMP="$(mktemp)"
cat > "$CTL_TMP" <<EOF
#!/bin/sh
set -eu
INSTALL_DIR="${INSTALL_DIR}"
REPO="${REPO}"
PORT="${PORT}"
DISTRIBUTION="${DISTRIBUTION}"
CHANNEL="${CHANNEL}"
EOF
cat >> "$CTL_TMP" <<'CTL_EOF'
# OUTPOST_DISTRIBUTION_HELPER
CMD="${1:-help}"
[ "$#" -gt 0 ] && shift

log() { printf '[outpost] %s\n' "$1"; }
err() { printf '[outpost] Error: %s\n' "$1" >&2; exit 1; }

run_root() {
  if [ "$(id -u)" -eq 0 ]; then
    "$@"
  elif command -v sudo >/dev/null 2>&1; then
    sudo "$@"
  else
    "$@"
  fi
}

detect_docker() {
  if docker info >/dev/null 2>&1; then
    printf 'docker'
  else
    printf 'run_root docker'
  fi
}

fetch_file() {
  url="$1"
  out="$2"
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL "$url" -o "$out"
  elif command -v wget >/dev/null 2>&1; then
    wget -qO "$out" "$url"
  else
    err "curl or wget is required"
  fi
}

sha256_file() {
  file="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$file" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$file" | awk '{print $1}'
  elif command -v openssl >/dev/null 2>&1; then
    openssl dgst -sha256 "$file" | awk '{print $NF}'
  else
    err "sha256sum, shasum, or openssl is required to verify checksums"
  fi
}

wait_health() {
  check_port="$PORT"
  if [ -f "$INSTALL_DIR/.env" ]; then
    env_port="$(grep '^OUTPOST_PORT=' "$INSTALL_DIR/.env" | head -n1 | cut -d= -f2- || true)"
    [ -n "$env_port" ] && check_port="$env_port"
  fi
  i=0
  while [ "$i" -lt 30 ]; do
    if command -v curl >/dev/null 2>&1 && curl -fsS --max-time 3 "http://127.0.0.1:${check_port}/api/system/health" >/dev/null 2>&1; then
      return 0
    elif command -v wget >/dev/null 2>&1 && wget -T 3 -t 1 -qO- "http://127.0.0.1:${check_port}/api/system/health" >/dev/null 2>&1; then
      return 0
    fi
    i=$((i + 1))
    sleep 1
  done
  return 1
}

backup_db() {
  db="$INSTALL_DIR/data/outpost.db"
  if [ -f "$db" ]; then
    command -v sqlite3 >/dev/null || err "Install sqlite3 to back up a native installation."
    bak="$db.pre-update.$(date -u +%Y%m%d-%H%M%S)"
    run_root sqlite3 "$db" ".backup '$bak'" || err "Database snapshot failed"
    run_root chmod 0600 "$bak"
    [ "$(run_root sqlite3 "$bak" 'PRAGMA quick_check')" = ok ] || err "Database snapshot failed verification"
    log "Database snapshot saved to $bak"
  fi
}

set_env_var() {
  key="$1"
  val="$2"
  env_file="$INSTALL_DIR/.env"
  tmp_env="$(mktemp)"
  if [ -f "$env_file" ]; then
    grep -v "^${key}=" "$env_file" > "$tmp_env" || true
  fi
  printf '%s=%s\n' "$key" "$val" >> "$tmp_env"
  stage=$(run_root mktemp "$INSTALL_DIR/.env.XXXXXXXX")
  run_root cp "$tmp_env" "$stage"
  run_root chmod 0644 "$stage"
  run_root mv -f "$stage" "$env_file"
  rm -f "$tmp_env"
}

# Serialize upgrades and keep each stopped database, WAL and image together.
lock_panel() {
  lock="$INSTALL_DIR/.outpost-update.lock"
  run_root mkdir "$lock" || err "Another operation is in progress. Check $lock."
  trap 'run_root rmdir "$lock"' EXIT
  trap 'exit 1' INT TERM
  DOCKER_CMD="$(detect_docker)"
  cd "$INSTALL_DIR"
  unset OUTPOST_IMAGE OUTPOST_PORT OUTPOST_SFTP_PORT OUTPOST_BIND_PREFIX OUTPOST_HOST_DATA_DIR OUTPOST_CHANNEL
  command -v openssl >/dev/null || err "Install OpenSSL to verify database snapshots"
  grep -Fqx "OUTPOST_HOST_DATA_DIR=$INSTALL_DIR/data" .env || err "Unrecognized data directory"
  for path in data data/outpost.db data/outpost.db-wal data/outpost.db-shm .env .previous-image docker-compose.yml; do
    [ ! -L "$path" ] || err "Unexpected symlink: $path"
  done
}

digest() {
  run_root openssl dgst -sha256 "$1" | awk '{print $NF}'
}

snapshot_db() {
  run_root test -s data/outpost.db || return 1
  snapshot=$(run_root mktemp -d "$INSTALL_DIR/data/.pre-update.XXXXXXXX") || return 1
  for name in outpost.db outpost.db-wal; do
    if run_root test -f "data/$name"; then
      run_root cp -p "data/$name" "$snapshot/$name" || return 1
      hash=$(digest "$snapshot/$name")
      [ "${#hash}" -eq 64 ] && [ "$hash" = "$(digest "data/$name")" ] || return 1
      printf '%s\n' "$hash" | run_root tee "$snapshot/$name.sha256" >/dev/null || return 1
    fi
  done
  # A lost WAL must not be mistaken for a clean checkpoint.
  if run_root test -f "$snapshot/outpost.db-wal"; then wal=present; else wal=absent; fi
  printf '%s\n' "$wal" | run_root tee "$snapshot/complete" >/dev/null || return 1
  log "Stopped database snapshot saved to $snapshot"
}

restore_db() {
  # Keep the failed or newer database separately. Never overlay old WAL/SHM.
  snapshot_db || err "Cannot preserve the current database. Panel remains stopped."
  for name in outpost.db outpost.db-wal; do
    if run_root test -f "$saved/$name.sha256"; then
      hash=$(run_root cat "$saved/$name.sha256")
      [ "${#hash}" -eq 64 ] && [ "$hash" = "$(digest "$saved/$name")" ] || err "Damaged database snapshot"
      run_root cp -p "$saved/$name" "$snapshot/$name.restore"
    fi
  done
  run_root test -s "$snapshot/outpost.db.restore" || err "Missing database snapshot"
  run_root rm -f data/outpost.db-shm data/outpost.db-wal
  run_root mv "$snapshot/outpost.db.restore" data/outpost.db
  if run_root test -f "$snapshot/outpost.db-wal.restore"; then
    run_root mv "$snapshot/outpost.db-wal.restore" data/outpost.db-wal
  fi
}

rollback_docker() {
  [ -f .previous-image ] || err "No previous Docker image recorded"
  prev=$(sed -n 's/^PREV_IMAGE_REF=//p' .previous-image)
  id=$(sed -n 's/^PREV_IMAGE_ID=//p' .previous-image)
  dir=$(sed -n 's/^PREV_DB=//p' .previous-image)
  [ -n "$prev" ] && [ -n "$id" ] || err "Incomplete rollback metadata"
  [ "$($DOCKER_CMD image inspect -f '{{.Id}}' "$id")" = "$id" ] || err "Previous Docker image unavailable"
  if [ "$1" = --restore-db ]; then
    case "$dir" in .pre-update.????????) ;; *) err "Missing snapshot reference" ;; esac
    case "$dir" in */*) err "Invalid snapshot reference" ;; esac
    saved="$INSTALL_DIR/data/$dir"
    [ ! -L "$saved" ] && run_root test -s "$saved/outpost.db" || err "Missing snapshot"
    wal=$(run_root cat "$saved/complete") || err "Incomplete snapshot"
    case "$wal" in
      present) run_root test -s "$saved/outpost.db-wal.sha256" || err "Missing WAL checksum" ;;
      absent) if run_root test -e "$saved/outpost.db-wal.sha256"; then err "Unexpected WAL"; fi ;;
      *) err "Invalid WAL metadata" ;;
    esac
    for name in outpost.db outpost.db-wal; do
      if [ "$name" = outpost.db-wal ] && [ "$wal" = absent ]; then continue; fi
      hash=$(run_root cat "$saved/$name.sha256")
      [ "${#hash}" -eq 64 ] && [ "$hash" = "$(digest "$saved/$name")" ] || err "Damaged database snapshot"
    done
    $DOCKER_CMD compose stop outpost
    restore_db
  fi
  $DOCKER_CMD tag "$id" "$prev"
  set_env_var OUTPOST_IMAGE "$prev"
  $DOCKER_CMD compose up -d --pull never outpost
  wait_health || err "Rolled-back panel is unhealthy. Snapshots retained in $INSTALL_DIR/data."
  log "Previous panel is healthy."
}

update_docker() {
  lock_panel
  cur=$(sed -n 's/^OUTPOST_IMAGE=//p' .env)
  [ -n "$cur" ] || err "Missing configured image"
  cid=$($DOCKER_CMD compose ps -q outpost)
  [ -n "$cid" ] || err "Start the installed panel before upgrading"
  id=$($DOCKER_CMD inspect -f '{{.Image}}' "$cid")
  [ -n "$id" ] || err "Missing current image"
  next="$cur"
  if [ "$DISTRIBUTION" = cloudflare ]; then
    case "$cur" in outpost-cloudflare:*) ;; *) err "Refusing to change distribution" ;; esac
    [ -z "$TARGET_VERSION" ] || [ "$TARGET_VERSION" = latest ] || err "Only the current channel build is available."
    SEQUENCE=$(sed -n 's/^OUTPOST_SEQUENCE=//p' .env)
    next=$(download_outpost_image "$DOCKER_CMD") || err "Download failed. Current panel retained."
    sequence="${next##* }"
    next="${next% *}"
  else
    case "$TARGET_VERSION" in
      '') ;;
      latest) next="ghcr.io/$REPO:latest" ;;
      *[!a-zA-Z0-9.+_-]*) err "Invalid version" ;;
      *) next="ghcr.io/$REPO:v${TARGET_VERSION#v}" ;;
    esac
    $DOCKER_CMD pull "$next"
  fi
  if [ "$DISTRIBUTION" = cloudflare ] && ! grep -q 'OUTPOST_CHANNEL=' docker-compose.yml; then
    # Upgrade the old website template in place, preserving all other settings.
    grep -Fqx '      - OUTPOST_INSTALL_MODE=docker' docker-compose.yml || err "Unknown Compose format"
    stage=$(run_root mktemp "$INSTALL_DIR/.compose.XXXXXXXX")
    awk '{print} /- OUTPOST_INSTALL_MODE=docker$/ {print "      - OUTPOST_CHANNEL=${OUTPOST_CHANNEL:-preview}"}' docker-compose.yml | run_root tee "$stage" >/dev/null
    run_root chmod 0644 "$stage"
    run_root mv "$stage" docker-compose.yml
  fi
  if [ "$($DOCKER_CMD image inspect -f '{{.Id}}' "$next")" = "$id" ]; then
    log "Already up to date. Previous rollback retained."
    return 0
  fi
  $DOCKER_CMD tag "$id" "gaksch-outpost:rollback"
  # Restart the old container if staging fails before the replacement starts.
  resume=no
  trap 'if [ "$resume" = yes ]; then $DOCKER_CMD compose start outpost; fi; run_root rmdir "$lock"' EXIT
  resume=yes
  $DOCKER_CMD compose stop outpost
  if ! snapshot_db; then
    err "Snapshot failed. Current image retained."
  fi
  meta=$(run_root mktemp "$INSTALL_DIR/.previous-image.XXXXXXXX")
  printf 'PREV_IMAGE_REF=%s\nPREV_IMAGE_ID=%s\nPREV_DB=%s\n' "$cur" "$id" "${snapshot##*/}" | run_root tee "$meta" >/dev/null
  run_root chmod 0644 "$meta"
  run_root mv -f "$meta" .previous-image
  set_env_var OUTPOST_IMAGE "$next"
  resume=no
  if $DOCKER_CMD compose up -d --pull never outpost && wait_health; then
    if [ "$DISTRIBUTION" = cloudflare ]; then set_env_var OUTPOST_SEQUENCE "$sequence"; fi
    log "Update healthy. Use rollback --restore-db only to revert database changes too."
  else
    log "Upgrade failed. Restoring the previous image and matching database."
    rollback_docker --restore-db
    exit 1
  fi
}

rollback_install() {
  if [ -f "$INSTALL_DIR/docker-compose.yml" ]; then
    lock_panel
    rollback_docker "${1:-}"
  elif [ -f /usr/local/bin/outpost.prev ]; then
    log "Rolling back binary to /usr/local/bin/outpost.prev..."
    run_root cp -f /usr/local/bin/outpost.prev /usr/local/bin/outpost
    run_root chmod 755 /usr/local/bin/outpost
    run_root systemctl restart outpost
    if wait_health; then
      log "Rollback succeeded ($(/usr/local/bin/outpost --version 2>/dev/null || echo unknown))."
    else
      err "Rollback restarted Outpost, but health check did not pass within 30s."
    fi
  else
    err "No previous version found to roll back to."
  fi
}

update_install() {
  TARGET_VERSION=""
  while [ "$#" -gt 0 ]; do
    case "$1" in
      --version|-v)
        [ "$#" -ge 2 ] || err "--version requires an argument"
        TARGET_VERSION="$2"
        shift 2
        ;;
      *)
        err "Unknown option for update: $1"
        ;;
    esac
  done

  if [ -f "$INSTALL_DIR/docker-compose.yml" ]; then
    update_docker
  elif [ -x /usr/local/bin/outpost ]; then
    backup_db
    OS_NAME="$(uname -s | tr '[:upper:]' '[:lower:]')"
    ARCH_RAW="$(uname -m)"
    case "$ARCH_RAW" in
      x86_64|amd64) ARCH_NAME="amd64" ;;
      aarch64|arm64) ARCH_NAME="arm64" ;;
      *) err "Unsupported CPU architecture: $ARCH_RAW" ;;
    esac
    ASSET="outpost-${OS_NAME}-${ARCH_NAME}"

    if [ -z "$TARGET_VERSION" ] || [ "$TARGET_VERSION" = "latest" ]; then
      BASE_URL="https://github.com/${REPO}/releases/latest/download"
    else
      TAG="v${TARGET_VERSION#v}"
      BASE_URL="https://github.com/${REPO}/releases/download/${TAG}"
    fi

    TMP_DIR="$(mktemp -d)"
    trap 'rm -rf "$TMP_DIR"' EXIT INT TERM
    log "Downloading ${ASSET} and checksums.txt..."
    fetch_file "${BASE_URL}/checksums.txt" "${TMP_DIR}/checksums.txt"
    fetch_file "${BASE_URL}/${ASSET}" "${TMP_DIR}/${ASSET}"

    EXPECTED_SUM="$(awk -v a="$ASSET" '{f=$2; sub(/^\*/, "", f); sub(/^\.\//, "", f); if (f == a) {print tolower($1); exit}}' "${TMP_DIR}/checksums.txt")"
    [ -n "$EXPECTED_SUM" ] || err "Checksum entry for ${ASSET} not found in checksums.txt"
    ACTUAL_SUM="$(sha256_file "${TMP_DIR}/${ASSET}" | tr '[:upper:]' '[:lower:]')"
    if [ "$ACTUAL_SUM" != "$EXPECTED_SUM" ]; then
      err "SHA-256 verification failed for ${ASSET} (got ${ACTUAL_SUM}, want ${EXPECTED_SUM})"
    fi
    log "SHA-256 verified (${ACTUAL_SUM})."

    chmod 755 "${TMP_DIR}/${ASSET}"
    run_root cp -f /usr/local/bin/outpost /usr/local/bin/outpost.prev
    staged="$(run_root mktemp /usr/local/bin/.outpost.XXXXXX)"
    run_root cp "${TMP_DIR}/${ASSET}" "$staged"
    run_root chown 0:0 "$staged"
    run_root chmod 0755 "$staged"
    run_root mv -f "$staged" /usr/local/bin/outpost
    rm -rf "$TMP_DIR"
    trap - EXIT INT TERM

    log "Restarting outpost systemd service..."
    run_root systemctl restart outpost
    if wait_health; then
      log "Outpost updated cleanly ($(/usr/local/bin/outpost --version 2>/dev/null || echo "updated")). Run 'outpost-ctl rollback' if needed."
    else
      log "New version failed health check! Rolling back..."
      rollback_install
      exit 1
    fi
  else
    err "Could not find an Outpost installation in $INSTALL_DIR or /usr/local/bin/outpost."
  fi
}

case "$CMD" in
  status)
    if [ -f "$INSTALL_DIR/docker-compose.yml" ]; then
      DOCKER_CMD="$(detect_docker)"
      (cd "$INSTALL_DIR" && $DOCKER_CMD compose ps)
    elif command -v systemctl >/dev/null 2>&1; then
      run_root systemctl status outpost --no-pager
    fi
    ;;
  logs)
    if [ -f "$INSTALL_DIR/docker-compose.yml" ]; then
      DOCKER_CMD="$(detect_docker)"
      (cd "$INSTALL_DIR" && $DOCKER_CMD compose logs -f --tail=100)
    elif command -v journalctl >/dev/null 2>&1; then
      run_root journalctl -u outpost -f -n 100
    fi
    ;;
  restart)
    if [ -f "$INSTALL_DIR/docker-compose.yml" ]; then
      DOCKER_CMD="$(detect_docker)"
      (cd "$INSTALL_DIR" && $DOCKER_CMD compose restart)
    elif command -v systemctl >/dev/null 2>&1; then
      run_root systemctl restart outpost
    fi
    ;;
  version)
    if [ -x /usr/local/bin/outpost ]; then
      /usr/local/bin/outpost --version
    elif [ -f "$INSTALL_DIR/docker-compose.yml" ]; then
      DOCKER_CMD="$(detect_docker)"
      $DOCKER_CMD exec gaksch-outpost outpost --version
    fi
    ;;
  update)
    update_install "$@"
    ;;
  rollback)
    case "${1:-}" in ""|--restore-db) ;; *) err "Usage: rollback [--restore-db]" ;; esac
    if [ "${1:-}" = --restore-db ] && [ ! -f "$INSTALL_DIR/docker-compose.yml" ]; then err "Database rollback is Docker only."; fi
    rollback_install "${1:-}"
    ;;
  uninstall)
    exec sh "$INSTALL_DIR/uninstall.sh" "$@" --dir "$INSTALL_DIR"
    ;;
  help|-h|--help)
    echo "Usage: outpost-ctl {status|logs|restart|version|update [--version vX.Y.Z]|rollback|uninstall [flags]}"
    echo "Run outpost-ctl uninstall for a choice, or uninstall --help for options."
    ;;
  *) err "Unknown command. Run outpost-ctl help." ;;
esac
CTL_EOF
run_root mkdir -p /usr/local/bin
install_root "$CTL_TMP" /usr/local/bin/outpost-ctl 0755
rm -f "$CTL_TMP"

if [ "$REUSE" = 1 ]; then
  exec /usr/local/bin/outpost-ctl update
fi
# Wait for health endpoint
log "Waiting for Outpost to become healthy..."
i=0
READY=0
while [ "$i" -lt 30 ]; do
  if need_cmd curl && curl -fsS --max-time 3 "http://127.0.0.1:${PORT}/api/system/health" >/dev/null 2>&1; then
    READY=1
    break
  elif need_cmd wget && wget -T 3 -t 1 -qO- "http://127.0.0.1:${PORT}/api/system/health" >/dev/null 2>&1; then
    READY=1
    break
  fi
  i=$((i + 1))
  sleep 1
done

DISPLAY_HOST="$PUBLIC_HOST"
if [ -z "$DISPLAY_HOST" ]; then
  DISPLAY_HOST="$(detect_host_ip)"
fi

echo ""
if [ "$READY" -eq 1 ]; then
  log "Gaksch Outpost is ready!"
else
  err "Outpost did not become healthy within 30 seconds. Check outpost-ctl logs."
fi
echo "  Web UI:    http://${DISPLAY_HOST}:${PORT}"
echo "  SFTP:      ${DISPLAY_HOST}:${SFTP_PORT}"
echo "  Data Dir:  ${HOST_DATA_DIR}"
echo "  Manage:    outpost-ctl {status|logs|restart|version|update|rollback|uninstall}"
echo "  Uninstall: sh ${INSTALL_DIR}/uninstall.sh"
