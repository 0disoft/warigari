# Phase 10 · Updates and first distribution

Warigari can check for new versions, notify users in the local UI, and upgrade
a verified global npm, pnpm, or Bun installation. The release tooling prepares
seven npm tarballs and six direct executable ZIPs with SHA-256 checksums.
The repository version for this local candidate is `0.1.0-dev.0`.

## Check and upgrade

`wrgr upgrade --check --json` returns the installed version, latest version,
observation time, and state. The separate `update.status` application command
exposes the same read operation to structured CLI requests and authenticated HTTP.
Package-installed UIs check once on entry and offer a manual refresh. Direct
binaries offer the manual check. The UI displays the available version and the
steps for continuing in a terminal.

The checker reads npm's `latest` tag, compares SemVer, and verifies the
candidate's API and metadata schema versions, exact platform dependency pins,
and matching OS/CPU package. Missing entries, prerelease-only tags on stable
installs, an older release, and network failures have distinct outcomes.
Requests are bounded to eight seconds and 512 KiB per response. Release
testing uses an explicit loopback registry through `WARIGARI_UPDATE_REGISTRY`.
The default endpoint is the public npm registry.

`wrgr upgrade --yes` selects the manager from the running launcher and verified
global installation evidence. npm uses the matching global prefix and shim. pnpm
matches its global package listing against the launcher's real path. Bun checks
its global package and lockfile and verifies the launcher shim. Zero or multiple
matches return an installation error with instructions. This design supports
global installs. Project-local and temporary launcher contexts use the original
manager workflow. Direct binaries use verified release archives.

Automated callers can add `--target VERSION` with the exact version returned by
a prior check. The installer rechecks the candidate immediately before invoking
the manager and passes the exact version. Lifecycle scripts are disabled.
The launcher verifies the installed package version, platform executable, and
embedded UI build metadata before reporting success. Package-manager failures
produce a structured error. The updater leaves recovery of a partial package
installation to the original manager.

## State and coordination

The UI holds a shared OS lock for the data profile and, when launched from a
package, for that installation. Upgrade acquires exclusive locks and checks
active or interrupted file, Git, and sync operations under the store lock.
A temporary copy of the native executable holds the leases so that the package
manager can replace the original executable.

Before replacement the existing snapshot is read and validated. Its exact
bytes are available under the normal content-addressed backup ID. Upgrade
holds the store lock through installation and verification. A corrupt snapshot,
unknown schema, or pending recovery blocks installation. Schema 1 remains
unchanged. Future schema migrations require an explicit migration implementation
and testing. The backup covers the catalog and device settings in the snapshot.
Project directories, quarantine, and other durable evidence keep their existing
locations. Closing a browser tab still leaves the UI server running. Stop that
server in its terminal before updating.

JSON check and upgrade results use the existing envelope. The manager's raw
output stays private. `upgraded` includes the original and target version,
identified manager, and backup ID when state existed. No release, an unchanged
version, and a newer local version return their observed states with exit 0.
Interrupted or failed manager work requires inspecting the original install
before running upgrade again.

## Distribution and evidence

Build with `bun run release:local`. It generates all six binaries, seven package
tarballs under `dist/tarballs`, and six direct archives with checksums and an
index under `dist/release/<version>`. Each ZIP contains the executable, MIT
license, dependency notices, and install instructions. CLI, launcher, platform
package, and embedded browser UI use the same build version.

The isolated registry serves the candidate and a second build from the same
sources with a different version. npm, pnpm, and Bun each install, inspect,
and upgrade through the public launcher command. Tests verify both aliases,
structured stdin, the updated embedded UI build, snapshot backup, unchanged
snapshot bytes, continued access to project files, and repeat checks.
Incompatible release metadata, an active UI, an unsupported local snapshot,
and a stale explicit target block upgrade. The browser suite exercises automatic
notification and manual refresh against the loopback registry.

Local verification passed the 114 contract checks, the 130 JavaScript tests,
the Go suite with race detection, and all nine Chromium scenarios. All six
direct ZIPs and seven npm tarballs matched their integrity manifests. The Linux
x64 executable was extracted from its ZIP and verified with its embedded UI.

The public registry returned 404 for `warigari` and all six
`@warigari/cli-<os>-<cpu>` packages on 2026-11-18. The checks establish the
observed HTTP responses. The publisher still needs to secure the names and
scope and recheck them at release time. Native execution was verified on Linux
amd64. The other artifacts were cross-built, with hosted native Windows, macOS,
and ARM checks pending. No packages, GitHub release, or repository push were
published.
