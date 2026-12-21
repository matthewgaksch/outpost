# Run Gaksch Outpost with Docker Desktop on Windows

Install [Docker Desktop for Windows](https://docs.docker.com/desktop/setup/install/windows-install/) with the WSL 2 backend. Open Docker Desktop in Linux containers mode and wait for its engine to start. Outpost needs Docker Engine 26 or later. Check the active engine from PowerShell.

```powershell
docker --context desktop-linux version --format '{{.Server.Os}} {{.Server.Version}}'
```

## Install with Windows Setup

The planned RC4 installer is `Gaksch-Outpost-Setup-1.0.0-rc.4.exe`.
Verify the signed release inventory before running it. Windows will show an
unknown publisher because this build has no Authenticode signature. Both
Linux Docker images are bundled. Setup selects AMD64 or ARM64 from the
running engine and verifies the release manifest and selected image before
loading it. No registry account or image download is needed for the panel.
Individual games can still require downloads.

Run the per-user installer. The welcome page checks Docker Desktop, its Linux engine and Compose. Choose **Check again** if the engine is still starting. Then select a new or empty folder for the launcher,
icon, license and uninstaller. The default is `%LOCALAPPDATA%\Programs\Gaksch Outpost`.
Choose desktop and Start menu shortcuts independently and review the local ports.
Installing
Docker Desktop itself may require reopening Setup to pick up the new PATH.

Review the settings and optionally select **Open Outpost when Setup finishes**.
Use **Back** to make changes or **Cancel** to leave without installing.
Updates retain the registered folder and preselect your previous choices.
To change the launcher folder, uninstall with **Keep my data** and reinstall. The settings and
management script live under `%LOCALAPPDATA%\Gaksch\Outpost`. Server files and
backups stay in Docker's `gaksch-outpost-windows-data` volume.

To run only the Docker readiness check with the standalone script, use
`.\install-windows.ps1 -Action CheckDocker`.

## Startup and recovery

Setup installs for the current Windows account. It does not add a system
service or run before sign-in. Open **Gaksch Outpost Settings** from
Start or choose **Preferences** from the tray menu. Setup always adds the
Settings shortcut, even if you skip the dashboard shortcut. **Save** applies
your preferences immediately. **Cancel** discards your edits.

Keep Docker Desktop running when changing the panel restart policy. Outpost
updates the existing container and its Compose configuration without
restarting the panel. Tray and update settings also work while Docker is
offline.

- **Start Outpost when I sign in** is on by default. A per-user Startup
  shortcut starts Docker Desktop if needed, then starts the existing panel.
  Starting Docker can also start other containers with restart policies.
- **Open the dashboard in my browser at sign-in** is off by default. When
  selected, it waits for the panel to report ready. The final installer
  checkbox opens the dashboard once after an interactive installation.
- **Restart Outpost after an unexpected failure** is on by default. With
  sign-in startup, Docker uses `unless-stopped`. With manual startup it uses
  `on-failure`. Disabling recovery sets the Docker restart policy to `no`.

Manual mode starts the panel when you open the launcher. Setup leaves Docker
Desktop's own startup preferences and individual game server settings alone.
Uninstall removes the Outpost Startup shortcut. Silent updates preserve these
preferences without opening the browser.

## System tray

**Show the Outpost icon in the system tray** is on by default in Windows Setup.
Look under the hidden icons arrow near the clock. The icon appears after
interactive Setup and when you open the launcher. It also appears at sign-in
if you enabled sign-in startup. To restore a disabled icon, open
**Gaksch Outpost Settings** from Start, select **Show the Outpost icon in
the system tray**, and choose **Save**.

Double-click the icon to open the dashboard. Right-click to check the local
address, panel health and Docker connection. **Start panel** can start Docker
Desktop if needed. **Stop panel** and **Restart panel** ask for confirmation
and only target the Outpost panel container. **Exit tray only** leaves the
panel and game servers running. Open the launcher to bring the icon back.

By default, the tray checks GitHub for the latest public stable release
shortly after launch and once a day. Turn off **Check for updates
automatically** in Preferences to stop scheduled checks. **Check for updates**
still checks immediately.
The request uses no GitHub credentials, so private releases are invisible.
Notifications never install software. Use **View releases** to get a newer
installer. Silent upgrades close the tray until the next launch or sign-in.

Standalone PowerShell and manual Compose installs do not include the tray.
To build Setup from source, run `.\scripts\build-tray.ps1` and
`.\scripts\test-windows-tray.ps1` in Windows PowerShell before compiling
`scripts/windows/outpost.nsi` with NSIS. The build uses the 64-bit .NET
Framework compiler included with Windows.

## Choosing ports

New installations use TCP 8080 for the panel and 2022 for SFTP on 127.0.0.1.
If either port is unavailable, interactive Setup shows the proposed pair before
making changes. Choose **Yes** to use it or **No** to cancel. The shortcuts
and `-Action Status` reflect the selected ports.

Silent Setup (`/S`) exits with an error on conflicts. PowerShell reports
alternative values for `-Port` and `-SftpPort`. Add `-PromptPorts` to request
the interactive dialog on a new PowerShell installation.

Updates and reinstalls reuse the saved ports, including 18080 and 12022 from
older installations. If another program takes a saved port, free it and retry
or explicitly choose a different port with PowerShell. Manual Compose users
should keep their existing mappings and substitute their own ports below.

## Install with PowerShell

Download `install-windows.ps1` and `checksums.txt` from the same [Outpost release](https://github.com/matthewgaksch/outpost/releases). In your download folder, confirm the script's SHA-256 matches the entry in `checksums.txt`. Unblock the verified release script and run it.

```powershell
Get-FileHash -Algorithm SHA256 -LiteralPath .\install-windows.ps1
Unblock-File -LiteralPath .\install-windows.ps1
powershell.exe -NoProfile -ExecutionPolicy RemoteSigned -File .\install-windows.ps1
```

Open the **Gaksch Outpost** desktop shortcut or visit [http://127.0.0.1:8080](http://127.0.0.1:8080) and create your admin account. The panel and SFTP listen on Windows loopback. You can pass `-Port`, `-SftpPort`, or `-Image` on install. For a pinned image, use the full tag from that release, such as `ghcr.io/matthewgaksch/outpost:v1.2.3` if that tag exists.

The installed script is in `%LOCALAPPDATA%\Gaksch\Outpost`. Open PowerShell and use these commands to manage the panel.

```powershell
Set-Location "$env:LOCALAPPDATA\Gaksch\Outpost"
.\outpost.ps1 -Action Status
.\outpost.ps1 -Action Start
.\outpost.ps1 -Action Stop
.\outpost.ps1 -Action Logs
```

Run the latest release script to update. It keeps the existing image selection and ports unless you pass new values. An install using `ghcr.io/matthewgaksch/outpost:latest` pulls that tag again. To update a pinned install, pass the new release image with `-Image`.

Setup detects an existing installation from the Windows registry and reuses its folder, ports and preferences. If the installed version is newer than the Setup you run, Setup warns before downgrading and stops unless you confirm. Silent Setup never downgrades.

## Remove Outpost

Keep Docker Desktop running. For a Setup installation, use **Settings → Apps → Installed apps → Gaksch Outpost → Uninstall**. For a PowerShell installation, run `.\outpost.ps1 -Action Uninstall` from the installed directory.

Stop games cleanly and export important backups outside Docker Desktop first. Both uninstall choices remove the panel and its managed game containers, shortcuts and application files. Cancel before proceeding to leave the installation alone.

- **Keep my data** is the default, including silent Setup removal. It retains the Docker volume, Compose file, saved ports and images. Reinstall with the same Windows account and Docker Desktop engine to reuse them.
- **Remove all local data and unused images** requires typing `DELETE`. It removes the verified `gaksch-outpost-windows-data` volume, including worlds, local backups, keys and accounts. It deletes the generated Compose and settings files and removes unused image tags identified from this panel and its games. Shared or replaced tags, unrelated files and remote backups remain. Removal stops before making changes if another container uses the volume.

The standalone PowerShell uninstaller prompts for the same choices. Use `-Action Uninstall -RemovalMode Keep` to keep data without prompting. Use Installed apps for a Setup installation so Windows removes the application registration and binaries too.

## Install manually with Docker Compose

Use this method from a dedicated folder for a new installation. If you already installed with the Windows installer or PowerShell, use the Compose file in `%LOCALAPPDATA%\Gaksch\Outpost`.

Save this as `compose.yaml`.

```yaml
name: gaksch-outpost-windows
services:
  outpost:
    image: ghcr.io/matthewgaksch/outpost:latest
    restart: unless-stopped
    ports:
      - "127.0.0.1:8080:8080"
      - "127.0.0.1:2022:2022"
    environment:
      OUTPOST_DOCKER_HOST: unix:///var/run/docker.sock
      OUTPOST_DATA_VOLUME: gaksch-outpost-windows-data
      OUTPOST_HOST_DATA_DIR: /data
      OUTPOST_SFTP_HOST: 127.0.0.1
      OUTPOST_SFTP_LISTEN: ":2022"
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
      - data:/data
volumes:
  data:
    name: gaksch-outpost-windows-data
    external: true
```

In PowerShell, run these commands from that folder.

```powershell
docker --context desktop-linux volume create gaksch-outpost-windows-data
docker --context desktop-linux compose pull
docker --context desktop-linux compose up -d
docker --context desktop-linux compose ps
Invoke-RestMethod http://127.0.0.1:8080/api/system/health
```

Look for `status: ok` and `docker_connected: true`. Open [http://127.0.0.1:8080](http://127.0.0.1:8080). To update, pull the desired release image and run `compose up -d` again. To troubleshoot, use `docker --context desktop-linux compose logs --tail 100 outpost`.

## Game access and data

- By default, the Outpost panel is accessible on the Windows PC. For players on your LAN, use the PC's LAN address and allow the game's configured port and protocol in Windows Firewall. Minecraft Java normally uses TCP 25565. Bedrock normally uses UDP 19132.
- Docker Desktop must be running. You can enable **Start Docker Desktop when you sign in** in Docker Desktop settings. Outpost starts when Docker starts unless you stopped the panel.
- The Compose example uses an external data volume, which survives `docker compose down` and `docker compose down --volumes`. Store a copy of important backups outside Docker Desktop before removing or resetting Docker Desktop itself.
- The panel uses Docker's control socket to manage game containers. Treat access to the panel and its Docker host as administrative access. Game containers mount their own server directory inside the data volume.
