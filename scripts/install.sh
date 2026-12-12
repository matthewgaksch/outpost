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
MODE="docker"
NON_INTERACTIVE=0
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
  --non-interactive         Skip prompts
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
    --non-interactive) NON_INTERACTIVE=1; shift 1 ;;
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
    if lsof -iTCP:"${p}" -sTCP:LISTEN >/dev/null 2>&1; then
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

# Ensure Docker exists (needed for both modes because game servers run in containers)
if [ "$DISTRIBUTION" = cloudflare ]; then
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
  [ "$number" -ge 1 ] && [ "$number" -le 65535 ] || err "Invalid TCP port"
done
[ "$PORT" -ne "$SFTP_PORT" ] || err "Choose different web and SFTP ports"

if [ "$FRESH" -eq 1 ]; then
  check_port_free "$PORT" || err "Port $PORT is already in use. Choose another with --port."
  check_port_free "$SFTP_PORT" || err "Port $SFTP_PORT is already in use. Choose another with --sftp-port."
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
LOCAL_IMAGE=0
if [ "$DISTRIBUTION" = cloudflare ] && [ -z "$IMAGE_SET" ]; then
  IMAGE="$(download_outpost_image "$DOCKER")" || err "Could not verify or load the Docker image."
  LOCAL_IMAGE=1
fi
run_root mkdir -p "$INSTALL_DIR/data"
INSTALL_DIR="$(cd "$INSTALL_DIR" && pwd -P)"
[ "$INSTALL_DIR" != / ] || err "The root directory is not an installation location"
HOST_DATA_DIR="$(cd "$INSTALL_DIR/data" && pwd -P)"

if [ "$MODE" = "docker" ]; then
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
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
      - ${OUTPOST_HOST_DATA_DIR}:/data
EOF
  install_root "$COMP_TMP" "$INSTALL_DIR/docker-compose.yml" 0644
  rm -f "$COMP_TMP"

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
    if command -v curl >/dev/null 2>&1 && curl -fsS "http://127.0.0.1:${check_port}/api/system/health" >/dev/null 2>&1; then
      return 0
    elif command -v wget >/dev/null 2>&1 && wget -qO- "http://127.0.0.1:${check_port}/api/system/health" >/dev/null 2>&1; then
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
    ts="$(date -u +%Y%m%d-%H%M%S)"
    bak="$INSTALL_DIR/data/outpost.db.pre-update.${ts}"
    if command -v sqlite3 >/dev/null 2>&1; then
      sqlite3 "$db" ".backup '$bak'" || err "database snapshot failed"
    else
      stopped=0
      if [ -f "$INSTALL_DIR/docker-compose.yml" ]; then
        DOCKER_CMD="$(detect_docker)"
        (cd "$INSTALL_DIR" && $DOCKER_CMD compose stop) || true
        stopped=1
      elif command -v systemctl >/dev/null 2>&1; then
        run_root systemctl stop outpost || true
        stopped=1
      fi
      run_root cp -a "$db" "$bak" || err "database snapshot failed"
      [ -f "${db}-wal" ] && run_root cp -a "${db}-wal" "${bak}-wal"
      [ -f "${db}-shm" ] && run_root cp -a "${db}-shm" "${bak}-shm"
      if [ "$stopped" -eq 1 ] && [ ! -f "$INSTALL_DIR/docker-compose.yml" ]; then
        run_root systemctl start outpost || true
      fi
    fi
    log "Database snapshot saved to $bak"
    i=0
    for f in $(ls -1t "$INSTALL_DIR/data"/outpost.db.pre-update.* 2>/dev/null || true); do
      i=$((i + 1))
      if [ "$i" -gt 5 ]; then
        run_root rm -f "$f"
      fi
    done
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
  run_root cp "$tmp_env" "$env_file"
  rm -f "$tmp_env"
}

rollback_install() {
  if [ -f "$INSTALL_DIR/docker-compose.yml" ]; then
    DOCKER_CMD="$(detect_docker)"
    [ -f "$INSTALL_DIR/.previous-image" ] || err "No previous Docker image recorded for rollback."
    PREV_REF="$(grep '^PREV_IMAGE_REF=' "$INSTALL_DIR/.previous-image" | head -n1 | cut -d= -f2- || true)"
    [ -n "$PREV_REF" ] || err "Previous image metadata is incomplete."
    log "Rolling back Docker container to $PREV_REF..."
    $DOCKER_CMD tag gaksch-outpost:rollback "$PREV_REF" >/dev/null 2>&1 || true
    set_env_var "OUTPOST_IMAGE" "$PREV_REF"
    (cd "$INSTALL_DIR" && $DOCKER_CMD compose up -d)
    if wait_health; then
      log "Rollback succeeded and Outpost is healthy."
    else
      err "Rollback container started, but health check did not pass within 30s."
    fi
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

  backup_db

  if [ -f "$INSTALL_DIR/docker-compose.yml" ]; then
    DOCKER_CMD="$(detect_docker)"
    CUR_IMAGE="ghcr.io/${REPO}:latest"
    if [ -f "$INSTALL_DIR/.env" ]; then
      ENV_IMG="$(grep '^OUTPOST_IMAGE=' "$INSTALL_DIR/.env" | head -n1 | cut -d= -f2- || true)"
      [ -n "$ENV_IMG" ] && CUR_IMAGE="$ENV_IMG"
    fi
    CUR_ID="$($DOCKER_CMD inspect -f '{{.Image}}' gaksch-outpost 2>/dev/null || true)"
    if [ -n "$CUR_ID" ]; then
      $DOCKER_CMD tag "$CUR_ID" gaksch-outpost:rollback >/dev/null 2>&1 || true
    fi
    META_TMP="$(mktemp)"
    printf 'PREV_IMAGE_REF=%s\nPREV_IMAGE_ID=%s\n' "$CUR_IMAGE" "$CUR_ID" > "$META_TMP"
    run_root cp "$META_TMP" "$INSTALL_DIR/.previous-image"
    rm -f "$META_TMP"

    LOCAL_IMAGE=0
    if [ "$DISTRIBUTION" = cloudflare ] && [ "${CUR_IMAGE#outpost-cloudflare:}" != "$CUR_IMAGE" ]; then
      [ -z "$TARGET_VERSION" ] || [ "$TARGET_VERSION" = latest ] || err "The preview channel only serves the latest build."
      NEW_IMAGE="$(download_outpost_image "$DOCKER_CMD")" || err "Docker download failed. Current image retained."
      set_env_var "OUTPOST_IMAGE" "$NEW_IMAGE"
      LOCAL_IMAGE=1
    elif [ -n "$TARGET_VERSION" ]; then
      case "$TARGET_VERSION" in
        latest) NEW_IMAGE="ghcr.io/${REPO}:latest" ;;
        v*) NEW_IMAGE="ghcr.io/${REPO}:${TARGET_VERSION}" ;;
        *) NEW_IMAGE="ghcr.io/${REPO}:v${TARGET_VERSION}" ;;
      esac
      set_env_var "OUTPOST_IMAGE" "$NEW_IMAGE"
    fi

    log "Updating the panel container..."
    if ! (cd "$INSTALL_DIR" && {
      if [ "$LOCAL_IMAGE" -eq 1 ]; then
        $DOCKER_CMD compose up -d --pull never
      else
        $DOCKER_CMD compose pull && $DOCKER_CMD compose up -d
      fi
    }); then
      log "compose pull or up failed. Attempting automatic rollback..."
      rollback_install
      exit 1
    fi
    if wait_health; then
      NEW_VER="$($DOCKER_CMD exec gaksch-outpost outpost --version 2>/dev/null || echo "updated")"
      log "Outpost updated cleanly (${NEW_VER}). Run 'outpost-ctl rollback' if needed."
    else
      log "New version failed health check! Attempting automatic rollback..."
      rollback_install
      exit 1
    fi
  elif [ -x /usr/local/bin/outpost ]; then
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
    rollback_install
    ;;
  uninstall)
    exec sh "$INSTALL_DIR/uninstall.sh" --dir "$INSTALL_DIR" "$@"
    ;;
  *)
    echo "Usage: outpost-ctl {status|logs|restart|version|update [--version vX.Y.Z]|rollback|uninstall [flags]}"
    ;;
esac
CTL_EOF
if run_root mkdir -p /usr/local/bin 2>/dev/null; then
  install_root "$CTL_TMP" /usr/local/bin/outpost-ctl 0755
fi
rm -f "$CTL_TMP"

# Wait for health endpoint
log "Waiting for Outpost to become healthy..."
i=0
READY=0
while [ "$i" -lt 30 ]; do
  if need_cmd curl && curl -fsS "http://127.0.0.1:${PORT}/api/system/health" >/dev/null 2>&1; then
    READY=1
    break
  elif need_cmd wget && wget -qO- "http://127.0.0.1:${PORT}/api/system/health" >/dev/null 2>&1; then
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
