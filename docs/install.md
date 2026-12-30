# Install and update Warigari

Warigari runs on Linux, macOS, and Windows. Choose the artifact for your OS and
CPU. Package installation provides both `wrgr` and `warigari`. The package
launcher requires Node.js 24 or later. System Git and GitHub CLI are needed
for the Git and GitHub workflows.

## Package installation

When a release is published, use your preferred global package manager:

| Manager | Install                         |
| ------- | ------------------------------- |
| npm     | `npm install --global warigari` |
| pnpm    | `pnpm add --global warigari`    |
| Bun     | `bun add --global warigari`     |

Keep optional dependencies enabled. The launcher selects its exact matching
OS/CPU package and checks its version. Run `wrgr version --json` to confirm
the installed version, then `wrgr ui` to open the bundled UI.

The initial release is prepared locally. Use the supplied direct archives or
build and test the local package artifacts from source until the public package
is available.

## Direct executable

1. Download the ZIP for your OS and CPU and the accompanying `SHA256SUMS`.
2. Compare the ZIP's SHA-256 with its manifest entry. Use `sha256sum` on Linux,
   `shasum -a 256` on macOS, or `Get-FileHash -Algorithm SHA256` in PowerShell.
3. Extract `warigari` or `warigari.exe` to a directory on your PATH. Retain the
   license and notices. On Linux or macOS, set its executable bit if the
   extractor did not preserve it.
4. Run `warigari version` and `warigari ui`. The direct executable includes
   the browser assets and requires no Node.js or Go installation.

The ZIP contains the long command name. Create a local shell alias if you want
the `wrgr` shortcut for a direct installation.

### Start at sign-in on Windows

From a verified Windows ZIP extracted at its permanent location, run
`./Setup-Login.ps1` in PowerShell. For an existing installation, extract the
ZIP to a staging folder and pass `-ExecutablePath 'C:\Path\To\warigari.exe'`.
Run this as the Windows user who should start Warigari at sign-in.
After an in-app update from an older version, run this setup from the new
verified ZIP to enable a complete sign-in timeline.

Setup reuses a matching task, preserves its settings and registration, and
backs up a recognized older script before replacing it. A task that runs the
executable directly stays in place. Setup stops if several tasks match or if a
launcher would have to be overwritten without recognizing its contents. A new
task starts the hidden launcher 15 seconds after sign-in and ignores new
instances while the previous launch is still running.

`login-launch.log`, `login-launch-process.log`, and `login-launch-ui.log` are
kept beside the executable, with one previous generation of each. Review the
last observed stages and the first two catalog checks under Diagnostics and
Updates. Open the timeline after sign-in or refresh the runtime status to see
more recent observations. To undo a launcher upgrade, restore its saved script
at `LaunchAtSignIn.vbs`. To disable a new registration, disable the Warigari
task in Windows Task Scheduler.

## Update

Use `wrgr upgrade --check --json` for a read-only release observation. A
package-installed UI checks asynchronously on startup. The Updates panel also
offers an explicit check. A new version appears only after the registry supplies
a compatible launcher and the matching platform package. Stable installs stay on
the stable channel when the registry's latest tag points to a prerelease.

Stop the running UI server in its terminal and finish or stop interrupted
operations. For a supported global package installation, run:

```sh
wrgr upgrade --yes
wrgr version --json
```

The upgrade identifies the running package location and its manager, checks the
release again, backs up readable device metadata, installs the exact target
version, and verifies the resulting launcher and native executable together.
The package manager runs with lifecycle scripts disabled. An ambiguous location
returns instructions for using the original manager. Local project dependencies,
temporary launchers such as npx, and direct binaries use their original
installation workflow.

On Windows, run a pnpm-managed upgrade from PowerShell through the installed
`wrgr.ps1` or `warigari.ps1` shim. pnpm can rewrite an active `.cmd` shim during
installation. Warigari blocks that invocation before replacement. If PowerShell
scripts are restricted, use `pnpm add --global warigari@VERSION` from your
original installation environment after checking the release version.

When moving from v0.5.0 to v0.6.0, keep the same app data directory and workspace
roots. The newer client reads existing catalogs, bindings, backups, and the
two-provider vault format. Finish or resolve interrupted operations before using
the managed updater. The diagnostics view identifies whether the running binary
supports named vault entries and local checkout removal. Update other devices
before downloading a shared vault containing custom entries. To return to an
older binary after creating newer local operation records or vault data, use a
copy of the app data saved before the upgrade.

For local release verification, set `WARIGARI_V05_BINARY` to the absolute path
of the verified previous binary, build the new binary, then run
`node --test tests/upgrade-v05.test.mjs`. The check uses temporary app data and
a temporary workspace.

### Automatic updates for official ZIP installs

Warigari checks GitHub Releases when the local UI process starts and every 15
minutes while it runs. Stable installs follow stable releases. Preview installs
can also receive newer previews. The updater verifies the matching ZIP against
GitHub's SHA-256 digest, checks the executable and embedded UI for the expected
version, OS, CPU, and supported contracts, and backs up readable device state.

Place the executable at a user-writable installation path. Warigari replaces
that executable at the same path, so existing login startup entries still
work. The running UI continues serving its current version. The next launch,
including the next login launch, uses the new version. An update waits for
active or interrupted operations to be resolved and retries on the next check.
Use `ui --no-auto-update` to disable application updates for a session. Catalog
sync has its own setting.

Windows keeps the previous executable beside the installation as
`warigari.exe.previous-<version>.exe`. If replacement is interrupted and the
installation path is missing, restore the previous executable to the original
path. The first preview, `v0.1.0-dev.0`, needs one manual replacement with a
build that supports automatic updates. Download and verify that ZIP, stop
Warigari, and replace the executable at its original location.

Current releases use metadata schema 1. The updater checks advertised API and
schema compatibility. If the registry advertises a newer schema, follow that
release's migration instructions. If a manager fails mid-update, inspect its
original installation and reinstall the desired exact version there. Device
metadata recovery is available through `wrgr storage backups` and the reviewed
restore flow. Read the repository automation guide for exit codes and recovery
semantics.

Warigari 0.2.0 migrates inline execution receipts on the first state mutation.
For a backup, copy the full Warigari data directory, including
`receipt-index/` once it exists. Opening migrated data requires Warigari
0.2.0 or a later build that supports the receipt index. Keep a pre-upgrade
copy of the data directory if you may need to return to an earlier build.

### Upgrade from v0.x to v1.2

Keep the original data directory and the executable's location. Finish running
operations and save a copy of the app data before upgrading. For an official
archive installation, review the release and request the exact version:

```sh
warigari upgrade --check --json
warigari upgrade --target 1.2.1 --yes --json
warigari version --json
```

Restart the background UI to use the new executable. If the managed update is
unavailable, use the verified ZIP installation steps above.

The new binary can open a version 1 catalog. Shared restore profiles require a
version 2 catalog, and catalog migration requires a separate reviewed action.
Upgrade the other devices that share a catalog before publishing a migrated
layout. See [catalog migration and source identity](https://github.com/0disoft/warigari/blob/main/docs/contracts/cli.md#catalog-version-2).
To return to a v0.x binary after migrating data, restore the pre-upgrade data
copy as well.
