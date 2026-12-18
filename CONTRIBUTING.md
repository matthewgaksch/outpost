# Contributing to Outpost

Start from a clean checkout. Use a descriptive branch such as `fix/backup-progress`
or `feature/server-list`. Include the problem, the change and a regression test.
Contributions are under the project's Apache-2.0 license.

## Build and test

Use the Go version in go.mod, Node.js 24, pnpm 12 and Make. Build the frontend
before running Go tests because the binary embeds the generated UI.

```sh
make build
(cd web && pnpm test)
test -z "$(gofmt -l cmd internal web/embed.go)"
go vet ./cmd/... ./internal/... ./web/...
go test -race -count=1 ./cmd/... ./internal/... ./web/...
sh -n scripts/install.sh && sh -n scripts/uninstall.sh
```

Use a disposable data directory and an isolated Docker engine for manual tests.
Never point a test installation at a production volume. The public website is a
separate project and is not needed to build the panel.

## Review before committing

Use reserved example domains and synthetic test values. Exclude real server
configuration, logs, databases, world files, player identities and credentials.
Check your Git author email and use your GitHub-provided private address if needed.
After staging specific files, run the following with Python 3 and Gitleaks 8.

```sh
git diff --cached --check
python3 scripts/check-source.py
gitleaks git --pre-commit --staged --redact
```

The file check reviews the Git index. When adding a new kind of source file,
review the allowed paths in the checker and Docker build inputs. Inspect every
commit before pushing. Deleting a file later does not erase earlier commits.
Report security issues privately using [SECURITY.md](SECURITY.md).

## Release review

The website serves its own copies of `scripts/install.sh` and `scripts/uninstall.sh`.
The maintainer refreshes them when a release changes either script, so contributors
only need to change the files in this repository.

Release branches and pull requests to main build and smoke-test both Linux
binaries without publishing. To rehearse locally after building the UI, run
`sh scripts/package-linux.sh bin/native-release` with a fresh output directory
and Docker configured to run linux/amd64 and linux/arm64.

Before tagging, match the version in internal/config/config.go and Dockerfile
and finalize the corresponding `## <version>` heading in CHANGELOG.md.
A matching `v<version>` tag publishes the native assets as GitHub Latest,
including for release candidates. This makes them available to native installs
and self-updates. Only tag a commit that has passed all release checks.

Pushing a `v*` tag also publishes `ghcr.io/matthewgaksch/outpost:v<version>` and moves
`latest`. Running the "Publish container image" workflow from `main` refreshes
`latest` without a release.

Build from a clean checkout and run `python3 scripts/third-party.py` after
the UI build to review the dependency notices. The release workflow includes
these with the download checksums. Preserve the notices when redistributing.
Review the licenses of any additional bundled components separately.
Only tag a release when ready to publish the binaries and container image.
