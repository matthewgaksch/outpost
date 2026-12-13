# Release and recovery guide for 1.0.0-rc.2

The signed preview is for the website Docker installer on Linux and macOS.
Only the preview channel has a candidate. Stable and development feeds are
reserved. Windows Setup, native systemd and manually built containers have
separate update paths. A channel check does not start an update.

## Before upgrading

1. Complete administrator setup on a private endpoint. Restrict the panel,
   Docker socket and SFTP to trusted users. Keep game ports separate.
2. Verify that your S3 endpoint supports public HTTPS and that you can restore
   a backup. A private or HTTP endpoint will fail validation. Keep local copies
   until the remote destination is proven.
3. Schedule a quiet period. Stop backup jobs, avoid panel edits and allow space
   for a compressed image, a database copy and the expanded world on restore.
   Export an independent backup before proceeding. Do not upgrade during a
   migration or an active restore.
4. For a legacy website install, review and run the new installer once after
   it is released. It preserves Compose settings and installs the new controller.
   The old unsigned feed remains frozen. New installs trust the installer
   obtained over HTTPS. Updates verify the signed manifest with the installed
   public key, then verify the archive digest before loading the image.

## Homebrew upgrades

Use `brew upgrade outpost` on the original local Docker engine. The cask
removes the panel before replacing it. It leaves game containers running and
stores configuration and database snapshots under
`~/.local/share/gaksch-outpost`. On a failed health check, the installer
attempts to restore the stopped database and restart the prior image.
Check `outpost-ctl status` and verify the dashboard before continuing.
If recovery fails, keep the snapshots, failed database and previous image
together and investigate the installer output. The manual rollback commands
below apply to the standalone shell installation.

## Failed shell installer upgrades

The controller stops the panel service to take a consistent SQLite snapshot.
It leaves game services alone. A failed snapshot attempts to resume the old
panel. A failed replacement or health check attempts to restore the recorded
image ID and the database with its matching write-ahead log. Check the exit
status and logs even after automatic recovery.

Run `outpost-ctl status` and `outpost-ctl logs` before retrying. For a compatible
schema, `outpost-ctl rollback` reverts just the image. If the old image requires
the prior schema, use `outpost-ctl rollback --restore-db` only after saving
current work. This can undo user, permission, schedule and server metadata
changes. Reconcile those changes before reopening access. World files stay in
place. Verify administrator login, game settings and remote backup access.

Snapshots live under `data/.pre-update.*`. Keep the directory referenced by
`.previous-image` and the previous Docker image. Archive old snapshots securely
and review disk usage manually. Never mix a database and WAL from different
snapshots. If a checksum fails, preserve both copies and investigate before
starting the panel. After an interruption, confirm no updater is running and
inspect the recorded state before removing an empty `.outpost-update.lock`.

## Full host recovery

1. Stop games cleanly, then stop the panel. Save the entire installation
   directory with hidden files, permissions, keys, worlds, backups, Compose
   file and environment. Keep any externally supplied secrets separately.
   Encrypt the copy and keep it off the host. A world archive alone cannot
   restore accounts, schedules or credentials.
2. Restore the copy to an empty private directory on a replacement host.
   Use the same absolute path or correct the host data path before starting.
   Load the verified matching image. Keep the original stopped. Isolate the
   replacement from players and scheduled external services during validation.
3. Start only the restored panel. If initial setup appears unexpectedly, stop
   and check the mounts. Verify login, SFTP host key, world contents, backup
   access and permissions. Check auto-start settings before allowing game
   traffic. Retain the original copy until validation is complete.

## Building locally

With a reviewed checkout and a freshly built UI, set `OUTPOST_SIGNING_KEY` to
the path of the private preview key outside Git. Run
`sh scripts/package-preview.sh bin/candidate` with a new destination. The script
builds both images, includes notices, checks their versions and signs the
manifest. Keep the private key separate from all artifacts. Back it up securely
before distribution. The key is pinned in the panel and website helper.

Run `python3 scripts/test-disaster-recovery.py BUILD_ID` with both local images
and Docker emulation if required. This exercises a new data directory on each
architecture without mounting the Docker socket. Run the disposable S3 test
only against a dedicated loopback fixture with the test bucket and credentials.
Neither Git tags nor CI publish this candidate.

## Building the Homebrew release

After packaging the signed preview, run
`python3 scripts/package-homebrew.py bin/candidate/preview.txt bin/cask`.
The builder checks the detached signature, both image hashes and the shared
build ID before creating any output. Use a new output directory each time.
The explicit `--version` option is for unsigned local test manifests and
legacy archives. It cannot override a signed preview header.

Check the generated `outpost.rb` against the tap's `Casks/outpost.rb` and
stage both archives plus `homebrew.json` under the site's `public/downloads`.
Keep the archives out of Git. Verify the download set and confirm that all
four cask checksum entries match the two archives. Run
`python3 scripts/test-homebrew-package.py` for offline regression checks.
For a Docker rehearsal, follow the fixture requirements at the top of
`scripts/test-homebrew.sh` with a disposable Homebrew prefix and engine.

## Windows and release inventory

Build the tray on Windows with `scripts/build-tray.ps1`. Copy its output to
`scripts/windows/OutpostTray.exe` in the release checkout. With NSIS on PATH
or `MAKENSIS` set, run `python3 scripts/package-windows.py bin/release/downloads`.
This directory must contain the signed preview manifest, its detached
signature and both matching image archives. The builder verifies them and
embeds the two images in a versioned Setup executable. Keep the generated
`windows.json` with its matching executable. The normal CI smoke installer
uses a registry and is separate from this offline package.

Stage the shell installer with signed-channel support, uninstaller, cask and pinned public key as
`install.sh`, `uninstall.sh`, `outpost.rb` and `release.pub` in `bin/release`.
The downloads directory also needs the frozen legacy feed, both legacy
images, Homebrew metadata and archives. Review the complete set before
running `python3 scripts/verify-distribution.py --sign bin/release` with
`OUTPOST_SIGNING_KEY` set outside the release directory. A detached RSA
signature covers the SHA-256 inventory, including Windows Setup. This does
not supply a Windows Authenticode publisher identity.

From a trusted checkout, use `python3 scripts/verify-distribution.py bin/release`
to check the signatures and package contents again. Use the same packaging
toolchain for byte-for-byte Homebrew rebuild checks. Never trust a public key
solely because it was included in a download.

Run `python3 scripts/test-stability.py IMAGE --seconds 300` with a local
Docker image on a disposable host. The test uses a fresh data path, concurrent
authenticated reads, two controlled restarts and a final SQLite integrity
check. It does not exercise game workloads or the production Docker socket.
