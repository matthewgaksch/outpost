# Changelog

## 1.0.0-rc.4

- Windows Setup closes the Outpost tray before it changes the panel. If the
  tray cannot be closed, Setup stops and leaves the previous panel, files and
  installed version in place.
- Update golang.org/x/crypto to 0.62.0, used for SFTP, SSH and password
  hashing, and refresh web dependencies.

## 1.0.0-rc.3

- Back up a running Velocity proxy without disconnecting players. Live backups
  exclude the top-level logs directory and fail if Outpost detects file changes
  during the copy. Use an offline backup for plugins that need a clean shutdown.
- Scheduled console commands skip offline servers. Other actions in the same
  schedule still run, and the history shows which commands were skipped.
- Dashboard cards warn users with backup access when a server has no ready
  backups.
- Connect agents to the panel through the [MCP endpoint](docs/mcp.md) at
  `/api/mcp`. Each tool checks the API key's scope and the user's permissions.
  Outpost rejects undeclared arguments and rechecks keys before console reads.
- API keys now need admin scope for privileged server settings, proxy changes
  and host details. Use a signed-in session to manage administrator accounts,
  change passwords or assign roles.
- Backup retention keeps the newest snapshot when remote uploads finish out
  of order. Server deletion waits for pending uploads before remote cleanup.
- Kill interrupts queued starts and recovery attempts. A later manual start
  still works. Long operations no longer block a force stop.
- Editing, disabling or deleting a schedule prevents queued actions from
  running with stale settings or overwriting the next run time.
- Minecraft Java, Bedrock and Terraria backups check for completed saves
  more strictly so chat or partial console messages cannot trigger a copy.

## 1.0.0-rc.2

- Native Linux installs and self-updates use amd64 and arm64 binaries
  with SHA-256 checksums from the latest GitHub release.
- The Homebrew cask installs and updates the Docker panel on macOS and Linux.
  Upgrades preserve ports, snapshot the database and leave games running.
  Homebrew removal keeps data for reinstallation on the same Docker engine.
- The Windows RC2 installer includes both Docker images and checks their
  digests against a pinned release manifest. The tray recognizes newer
  numbered release candidates for preview and RC users.
- Windows Uninstall now offers data retention or confirmed full removal.
  It checks volume ownership and preserves shared images and unrelated files.
- The macOS and Linux uninstaller offers keep, remove all and cancel. It
  verifies Docker-side data on OrbStack and protects shared image tags.
- New Bedrock servers reserve one port for both TCP and UDP and use NetherNet.
  Administrators can opt existing UDP-only servers in while stopped. The
  configuration editor accepts an optional advertised IP for routed hosts.
- Fresh macOS and Linux installs check both ports together and ask before
  selecting alternatives. Use `--check-ports` for a read-only check.
- Release branches run the private CI workflow on push.
- Experimental Velocity proxy servers route players to linked Outpost
  backends or external servers with modern forwarding. Each backend shares a
  private Docker network with the proxy only. The Network tab manages routes,
  their order and forced hosts, shows pending restarts with Start and Restart
  buttons, and keeps manual velocity.toml edits outside the managed keys.
  Velocity 3.3.0 or newer is required. Bedrock cross-play on the proxy copies
  the Floodgate key to Paper and Purpur backends when the proxy starts.
- New Fabric and Forge servers reserve 1024 MiB of container memory above the
  JVM heap. Existing servers keep their current limit.
- Pages, server tabs, dialogs, toasts and the mobile menu animate subtly.
  Reduced-motion settings turn the movement off.
- CI rejects Go files that are not formatted with gofmt.
- Version tags publish the panel image to ghcr.io for amd64 and arm64 as
  `v<version>` and `latest`. The Dockerfile cross-compiles instead of
  emulating the build.
- File manager, SFTP, URL pulls, plugin installs and game configuration
  changes can no longer follow symbolic links out of a server's directory.
- Signing out revokes that session's token. Sessions created before this
  release stay valid until they expire. Open SFTP connections close within
  30 seconds when their access, password or SSH key is removed.
- Backups skip symbolic links and list them in the backup notes instead of
  failing. Login rate limiting keeps working under many source addresses.
- The standalone binary listens on `127.0.0.1` by default. Set
  `OUTPOST_LISTEN=:8080` and `OUTPOST_SFTP_LISTEN=:2022` to listen on all
  interfaces. Docker and installer deployments are unchanged.
- The last administrator cannot be demoted or deleted. Sub-users cannot
  change or remove peers who hold permissions they lack.

## 1.0.0-rc.1

- Signed Docker preview manifest and per-architecture checksums. The installer
  preserves the dashboard and SFTP ports and rejects older signed builds.
- A failed Docker upgrade rolls back the panel and its database together.
  Restores validate the staged archive before stopping a running game.
- Initial administrator creation is atomic across connections. Browser setup
  and login reject cross-site origins. API responses default to no-store.
- S3 requires a public HTTPS endpoint. Multipart uploads verify completion and
  retain the local archive on failure. Check existing storage before upgrading.
- Windows installer tests use separate ports so they can run beside a real panel.

- New servers no longer enable "Auto-start on boot" by default; it is an
  explicit opt-in during creation (and can be changed later in Settings).

- Minecraft servers have a new Players tab with server stats (total joined,
  online now, whitelisted, playtime, and deaths), a searchable joined-player
  roster with OP/whitelist/ban badges, and whitelist management. Java reads
  the full join history and per-player stats from the server files; Bedrock
  shows the allowlist plus online players (with allowlist editing).
  Automatic updates now announce a five-minute countdown in Minecraft chat
  (at 5 minutes, 1 minute, and 10 seconds) before restarting a running
  Minecraft server.

- Minecraft Java servers gained a Pre-generate Chunks panel (Minecraft Tools
  tab) powered by Chunky: one-click install from Modrinth, world/shape/
  center/radius selection with chunk estimates, and start, pause, resume, and
  cancel controls with live progress.

- Minecraft is now its own category at the top of the game picker, games are
  named Minecraft Java and Minecraft Bedrock, and Java + Bedrock cross-play
  (third in the category) can run on Paper or Fabric instead of Paper only.
  Existing Paper, Purpur, and Fabric servers can also add Bedrock cross-play
  later from the Software tab; Outpost warns first when it detects installed
  mods or plugins, because modded content may not work properly for Bedrock
  players through Geyser.

- The panel tab now shows the Gaksch Outpost icon as its browser favicon.

- Windows Setup warns when the installed Gaksch Outpost version is newer than
  Setup and never downgrades during a silent install.

- Change Windows startup, recovery, tray visibility and automatic update
  checks from tray Preferences or the Gaksch Outpost Settings shortcut in Start.

- Windows Setup includes an optional system tray app with panel and Docker
  status, dashboard access, panel controls and public release notifications.

- Windows Setup checks Docker on the welcome page and adds per-user sign-in,
  dashboard launch and panel recovery preferences.
- Windows Setup adds folder and shortcut choices,
  a review page and distinct launcher and installer icons.
- Windows Setup now defaults to 8080 for the panel and 2022 for SFTP, offers
  alternatives before installation if either is busy, and preserves saved
  ports on updates and reinstalls.
- Added per-user Windows Setup for Docker Desktop and a manual Docker guide.
- Added Paper cross-play with Geyser and Floodgate.
- Local Compose now binds the panel and SFTP to loopback.
- Valheim generates and saves a server password when the field is empty.
  Existing nonempty passwords are preserved. Change any old shared default
  before opening a server to players. Public Test now requires entering the
  branch code in the server configuration before the next start.
