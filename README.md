# Gaksch Outpost

A lightweight, self-hosted game server panel built as a single static binary (or single-container Docker deployment) with an embedded React UI and SQLite database.

The [public website and documentation](https://outpost.gaksch.net) live in the separate `outpost-site` project. The management panel and self-hosted server pages are built from `web/`. When releasing changes to `scripts/install.sh` or `scripts/uninstall.sh`, refresh the website's copies as described in its README.

## Supported Games

- **Minecraft: Java Edition**: Paper, Purpur, Vanilla, Fabric, and Forge (automatic Temurin Java 8/17/21/25 selection including Minecraft 26.1+, visual `server.properties` editing, MOTD Designer & preview, 64×64 Server Icon editor, and Whitelist/OP/Bans tools).
- **Minecraft: Bedrock Edition**: Official Bedrock Dedicated Server (`bds`) on UDP `19132` with visual `server.properties` editing.
- **Terraria**: Vanilla Dedicated Server, tModLoader, and TShock with visual `serverconfig.txt` editing.
- **Early Access (SteamCMD Linux x86_64 — Not Guaranteed)**: **Palworld**, **Valheim**, **Satisfactory**, and **Counter-Strike 2** via `steamcmd/steamcmd:ubuntu-24`.

## Features

- Live WebSocket console, power controls with confirmation & scheduled Stop/Restart countdown announcements, extra port allocations (`TCP`/`UDP`/`Both`), and CPU/memory/network metrics.
- Customizable Public Server Landing Pages (`/p/<slug>`) for every game with live status, banners, links, MOTD display, and optional passcode-protected server start.
- Built-in file manager (editor, drag-and-drop uploads, downloads, SSRF-protected Pull from URL, `.tar.gz`/`.zip` archive tools, bulk select).
- Built-in chrooted SFTP server on port `2022` (`<username>.<shortId>`) with password and SSH public key authentication.
- Safe hot backups (`.tar.gz` with SHA-256 verification, save-flush hooks, locking, restore, optional S3 / Cloudflare R2 off-site storage, and automatic retention pruning).
- Cron scheduler with multi-step action sequences and execution history.
- Two-factor authentication (TOTP + recovery codes), scoped API keys (`read`/`write`/`admin`), per-server user permissions, and activity/audit logs.
- Automatic upstream build checks, software/version switching, and one-click server reinstall.

## Install

For a source checkout, use [Local Docker Compose](#local-docker-compose) or
[Build From Source](#build-from-source). Release downloads require a published
version. Keep first-time setup private and read the [security policy](SECURITY.md)
before exposing any services.

Valheim creates a unique password on first startup if the server password is
blank. Find it in the server configuration. For Public Test, enter the branch
code from Valheim's testing instructions in **Public Test access code**.

### Windows (Docker Desktop)

1. Install [Docker Desktop for Windows](https://docs.docker.com/desktop/setup/install/windows-install/) with the WSL 2 backend. Open Docker Desktop in Linux containers mode and wait for its engine to start.
2. Download `outpost-windows-setup.exe` from [Outpost Releases](https://github.com/matthewgaksch/outpost/releases) and run it. Check Docker Desktop on the welcome page, then choose the application folder, shortcuts, ports and [startup preferences](docs/windows-docker.md#startup-and-recovery). Click **Install** to apply the settings.
3. Use your selected shortcut or visit [http://127.0.0.1:8080](http://127.0.0.1:8080) and create your admin account.

New installations use TCP 8080 for the panel and 2022 for SFTP. If either is unavailable, Setup asks before using alternative ports. The shortcuts follow your selection. Updates keep existing ports.

The optional [Windows tray icon](docs/windows-docker.md#system-tray) shows panel and Docker status. Double-click to open the dashboard or right-click for panel controls and update checks. Use **Preferences** or search Start for **Gaksch Outpost Settings** to change startup, recovery, tray visibility and automatic update checks.

To update, run the Setup executable from the newer release. Docker Desktop must be running while Outpost and its game servers are in use. The named Docker volume `gaksch-outpost-windows-data` stores the panel database, worlds, and backups across updates and uninstalls.

For unattended or manual installs, see the [Windows Docker guide](docs/windows-docker.md).

### One-Command Install (Docker Container)

```bash
curl -fsSL https://outpost.gaksch.net/install.sh | sh
```

Or run directly with a single `docker run` command (no installer needed):

```bash
docker run -d \
  --name gaksch-outpost \
  --restart unless-stopped \
  -p 127.0.0.1:8080:8080 \
  -p 127.0.0.1:2022:2022 \
  -e OUTPOST_HOST_DATA_DIR=$(pwd)/outpost-data \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -v $(pwd)/outpost-data:/data \
  ghcr.io/matthewgaksch/outpost:latest
```

Or install as a native Linux systemd binary:

```bash
curl -fsSL https://outpost.gaksch.net/install.sh | sh -s -- --binary
```

After installation, manage Outpost with `outpost-ctl {status|logs|restart|version|update|rollback|uninstall}`.

### Updating & Rollback

Outpost checks GitHub Releases automatically for admins in **Settings -> Outpost Updates** (and triggers one-click updates on native systemd installs). On any host, you can safely update with automatic SQLite snapshot, SHA-256 verification (native installs), health checks, and automatic rollback:

```bash
outpost-ctl update                 # update Docker or native binary to latest release
outpost-ctl update --version 1.1.0 # pin a specific release tag
outpost-ctl rollback               # revert to the previous image or binary
```

### Local Docker Compose

```bash
docker compose up -d --build
```

Open `http://localhost:8080`, create your admin account, and deploy your first server.

## Uninstall

Keep world data & backups in `/opt/outpost/data`:

```bash
curl -fsSL https://outpost.gaksch.net/uninstall.sh | sh
```

Remove everything including worlds, backups, and database:

```bash
curl -fsSL https://outpost.gaksch.net/uninstall.sh | sh -s -- --purge --remove-image --yes
```

## Build From Source

Install Go as specified in go.mod, Node.js 24, pnpm 12 and Make. Docker is required
to run game containers. Use a fresh data directory for local development.

```bash
make build
OUTPOST_LISTEN=127.0.0.1:8080 OUTPOST_SFTP_LISTEN=127.0.0.1:2022 ./bin/outpost
```

## Configuration

| Variable | Default | Description |
| --- | --- | --- |
| `OUTPOST_LISTEN` | `:8080` | HTTP web UI & API listen address |
| `OUTPOST_DATA_DIR` | `./data` | Server files, backups, SQLite DB, host keys |
| `OUTPOST_HOST_DATA_DIR` | `$OUTPOST_DATA_DIR` | Host path when running Outpost inside Docker |
| `OUTPOST_DATA_VOLUME` | `""` | Docker volume mounted at the panel's data directory. With this set, game containers mount their own server subdirectory (Docker Engine 26+) |
| `OUTPOST_DOCKER_HOST` | auto-detected | Docker socket (`unix:///var/run/docker.sock`) or TCP URL |
| `OUTPOST_SFTP_ENABLED` | `true` | Enable built-in SFTP server |
| `OUTPOST_SFTP_LISTEN` | `:2022` | SFTP listen address |
| `OUTPOST_PUBLIC_HOST` | request host | Public IP/domain shown in connection addresses |
| `OUTPOST_TRUSTED_PROXIES` | `""` | Comma-separated proxy IPs/CIDRs (e.g. `127.0.0.1,172.16.0.0/12`) |
| `OUTPOST_CONTAINER_UID` | auto (Linux non-root) | UID passed to game server containers |
| `OUTPOST_CONTAINER_GID` | auto (Linux non-root) | GID passed to game server containers |
| `OUTPOST_RELEASE_REPO` | `matthewgaksch/outpost` | GitHub `owner/repo` checked for Outpost self-updates |

## Project resources

[Contributing](CONTRIBUTING.md) · [Changelog](CHANGELOG.md) · [Security](SECURITY.md)

## License

Copyright © 2026 Matthew Gaksch. Gaksch Outpost is licensed under the [Apache License 2.0](LICENSE).
