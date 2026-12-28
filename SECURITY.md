# Security policy

## Private reports

Use [GitHub private vulnerability reporting](https://github.com/matthewgaksch/outpost/security/advisories/new).
If unavailable, open a public issue asking for a private contact channel without
describing the vulnerability. Include the version, platform, impact and minimal
reproduction in the private report only. Use synthetic data. Do not attach live
databases, credentials, private keys, backups, screenshots with player details,
or unredacted logs.

## Operating Outpost

Outpost manages containers through the Docker socket. Limit access to trusted
operators. Keep the setup screen private until the first administrator exists.
Restrict the management interface and SFTP to trusted networks. Publish only
the intended public routes and game ports. Use HTTPS for remote web access.

Treat the data directory and its backups as sensitive. Protect database files,
session secrets, SFTP keys, server settings and worlds. If a credential leaks,
revoke or rotate it immediately and check for unauthorized use.

## Browser policy rollout

The panel keeps its enforced framing and navigation policy. Additional resource
rules are report-only. Administrators can inspect aggregate directive counts
since startup at `GET /api/system/csp-summary`. These are untrusted browser
reports. The collector discards URLs and samples. Check sign-in, public pages,
uploads, images and console connections in supported browsers before promoting
any resource rule to enforcement.
