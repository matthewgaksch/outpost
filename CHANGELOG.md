# Changelog

## Unreleased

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
