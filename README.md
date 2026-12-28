# Gaksch Outpost

A lightweight, self-hosted game server panel built as a single static binary (or single-container Docker deployment) with an embedded React UI and SQLite database.

The [website and documentation](https://outpost.gaksch.net) are maintained separately and are not part of this repository. The management panel and self-hosted server pages are built from `web/`.

## Separating public pages from administration

The panel has authority over Docker. Limit its existing listener and SFTP
to trusted operators. Set `OUTPOST_LOCAL_DOCKER_ONLY=true` to require an
absolute Unix socket path. The repository Compose service enables this
guard. Existing installations retain their current transport unless opted in.

An optional `OUTPOST_PUBLIC_LISTEN` address starts a second HTTP listener
for public landing pages, their assets and existing public page actions only.
Use a separate origin behind HTTPS and forward only to this listener. Bind
to loopback when the proxy runs on the same host. In containers publish a
separate port only to the trusted proxy. Leave the setting unset to disable it.
This is an HTTP routing boundary within one process. It does not sandbox the
panel or reduce its Docker daemon privileges. Moving privileged operations to
a separate service would require a policy for allowed images, mounts, networks
and lifecycle operations. A generic Docker endpoint proxy alone cannot enforce
those constraints.

Settings shows aggregate security activity to administrators. Session counts
reflect recent requests, not token validity. The binary checksum describes
the latest native in-panel verification attempt since startup. External
installer signatures and release availability checks are separate.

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
- Built-in [MCP server](docs/mcp.md) at `/api/mcp`, so AI agents can manage servers and settings with a scoped API key.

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
2. Download [Gaksch Outpost Setup](https://outpost.gaksch.net/docs/installation/#windows) and verify the unsigned preview checksum. Check Docker Desktop on the welcome page, then choose the application folder, shortcuts, ports and [startup preferences](docs/windows-docker.md#startup-and-recovery). Click **Install** to apply the settings.
3. Use your selected shortcut or visit [http://127.0.0.1:8080](http://127.0.0.1:8080) and create your admin account.

New installations use TCP 8080 for the panel and 2022 for SFTP. If either is unavailable, Setup asks before using alternative ports. The shortcuts follow your selection. Updates keep existing ports.

The optional [Windows tray icon](docs/windows-docker.md#system-tray) shows panel and Docker status. Double-click to open the dashboard or right-click for panel controls and update checks. Use **Preferences** or search Start for **Gaksch Outpost Settings** to change startup, recovery, tray visibility and automatic update checks.

To update, run the Setup executable from the newer release. Docker Desktop must be running while Outpost and its game servers are in use. The named Docker volume `gaksch-outpost-windows-data` stores the panel database, worlds and backups across updates. In [Windows Uninstall](docs/windows-docker.md), **Keep my data** is the default. Complete removal requires typing `DELETE`.

For unattended or manual installs, see the [Windows Docker guide](docs/windows-docker.md).

### One-Command Install (Docker Container)

```bash
curl -fsSL https://outpost.gaksch.net/install.sh | sh
```

The website distributes Docker previews for Linux and macOS on AMD64 and ARM64.
Install Docker with Compose v2, curl and OpenSSL. The public URL serves the deployed
version. Local candidates are built separately and are not published by CI.

### Installer ports and Homebrew

The Homebrew cask starts the Docker panel and links `outpost-ctl`.
Use a local Docker engine with Compose v2 on Linux or macOS, including
OrbStack. Run Homebrew as your normal user. After the cask is published:

```sh
brew install matthewgaksch/tap/outpost
outpost-ctl status
brew upgrade outpost
```

For a busy port, set `HOMEBREW_OUTPOST_PORT` and
`HOMEBREW_OUTPOST_SFTP_PORT` before the first install. The cask stores
settings and data under `~/.local/share/gaksch-outpost`. Use the original
Docker engine to upgrade or reinstall. `brew uninstall outpost` removes
the panel and controller while keeping games running and retaining data.
To stop managed games or erase local data, run `outpost-ctl uninstall`
before removing the cask. Back up important data separately first.

The old formula installs only a launcher. Remove it with
`brew uninstall --formula outpost`. Existing shell installations, including
`/opt/outpost`, stay separate. Manage them through the original controller.
The shell installer supports `--check-ports` and interactive port suggestions.

### Bedrock networking

New Bedrock servers use NetherNet. Forward TCP and UDP on the selected port
to the Docker host. When using a relay, set its advertised IP under game
configuration. External DNS, firewalls and forwarding remain separate.
For an existing UDP-only server, stop it, check for overlapping TCP listeners
or extra ports, and select **Enable NetherNet** in server settings. Release
any local TCP bridge on this port before starting the migrated server. Keep
external forwarding in place. Review custom port translations and ranges
manually after port changes. Test a join from a second network.

### Updating & Rollback

For the signed preview, run the reviewed installer once to replace a legacy
controller. The old controller stays on the original preview until then.
Subsequent updates use the signed channel and preserve existing ports.

```bash
outpost-ctl update
outpost-ctl rollback              # prior panel, keep the current database
outpost-ctl rollback --restore-db # prior panel and matching pre-update database
```

Restoring the database reverts panel changes made since that snapshot. Read the
[recovery guide](docs/release-recovery.md) before using this option.

### Local Docker Compose

```bash
docker compose up -d --build
```

Open `http://localhost:8080`, create your admin account, and deploy your first server.

## Uninstall

For a shell installation on macOS or Linux run `outpost-ctl uninstall`. The controller asks before
stopping anything. **Keep data** is the default. Both choices remove the
panel, its managed game containers, the controller and the installation
configuration. Cancel to leave the installation running.

- **Keep data** preserves local worlds, backups, accounts, settings, keys and
  images. Use the original Docker context and installation directory to reuse them.
- **Remove all** requires typing `DELETE`. It erases the installation's data
  directory, including local backups and update snapshots. It removes unused
  image tags identified from the panel, its rollback record and its managed
  game containers. Shared, replaced or unrecognized images stay in place.
  Remote backups remain untouched.

On OrbStack, the Docker engine may store data inside its VM even when the
Mac folder looks empty. Start the original engine before uninstalling.
Export an independent backup before selecting removal. If a different
container also mounts the data, resolve that conflict and try again.

For automation, use `outpost-ctl uninstall --keep-data`. Noninteractive
erasure requires both `--remove-all` and `--yes`. After keeping data, use the
reviewed standalone uninstaller with the original `--dir` to remove retained
data later. Older retention records may lack image ownership information.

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
| `OUTPOST_LISTEN` | `127.0.0.1:8080` | HTTP web UI & API listen address. Loopback only by default; set `:8080` to listen on all interfaces. |
| `OUTPOST_DATA_DIR` | `./data` | Server files, backups, SQLite DB, host keys |
| `OUTPOST_HOST_DATA_DIR` | `$OUTPOST_DATA_DIR` | Host path when running Outpost inside Docker |
| `OUTPOST_DATA_VOLUME` | `""` | Docker volume mounted at the panel's data directory. With this set, game containers mount their own server subdirectory (Docker Engine 26+) |
| `OUTPOST_DOCKER_HOST` | auto-detected | Docker socket (`unix:///var/run/docker.sock`) or TCP URL |
| `OUTPOST_SFTP_ENABLED` | `true` | Enable built-in SFTP server |
| `OUTPOST_SFTP_LISTEN` | `127.0.0.1:2022` | SFTP listen address. Loopback only by default; set `:2022` to listen on all interfaces. |
| `OUTPOST_PUBLIC_HOST` | request host | Public IP/domain shown in connection addresses |
| `OUTPOST_TRUSTED_PROXIES` | `""` | Comma-separated proxy IPs/CIDRs (e.g. `127.0.0.1,172.16.0.0/12`) |
| `OUTPOST_CONTAINER_UID` | auto (Linux non-root) | UID passed to game server containers |
| `OUTPOST_CONTAINER_GID` | auto (Linux non-root) | GID passed to game server containers |
| `OUTPOST_RELEASE_REPO` | `matthewgaksch/outpost` | GitHub `owner/repo` checked for Outpost self-updates |
| `OUTPOST_CHANNEL` | `""` | Docker installs only. `stable`, `preview` or `development` checks the signed update channel at outpost.gaksch.net instead of GitHub releases. The website installer sets `preview`; leave it empty for builds from source or forks |

## Project resources

[Contributing](CONTRIBUTING.md) · [Changelog](CHANGELOG.md) · [Security](SECURITY.md)

## License

Copyright © 2026 Matthew Gaksch. Gaksch Outpost is licensed under the [Apache License 2.0](LICENSE).

Gaksch Outpost is not an official Minecraft product and is not affiliated with or endorsed by Mojang, Microsoft, Re-Logic, Pocketpair, Iron Gate, Coffee Stain, Valve, PaperMC, GeyserMC or any other project it supports. All product names and trademarks belong to their respective owners. Outpost downloads game server software from each publisher's official sources on your machine, and you are responsible for accepting each game's licence terms, such as the Minecraft EULA.

### Optional history retention

Audit events and schedule runs are kept indefinitely by default. After approval
and backup, an operator can set `OUTPOST_AUDIT_RETENTION_DAYS` and
`OUTPOST_RUN_RETENTION_DAYS` independently in the panel environment.
Use whole days from 1 to 36500. Zero, unset or invalid values disable pruning
for that table. Changes take effect on restart. Every five minutes the scheduler
permanently deletes up to 500 expired records per enabled table. Runs must be
finished and outside the window. This does not remove backup files.
