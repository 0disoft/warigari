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

For a direct binary, download and verify the new archive. Stop Warigari and
replace the executable at its original location. Keep a copy of the prior
executable and your metadata backup until you have opened the updated UI.

Current releases use metadata schema 1. The updater checks advertised API and
schema compatibility. If the registry advertises a newer schema, follow that
release's migration instructions. If a manager fails mid-update, inspect its
original installation and reinstall the desired exact version there. Device
metadata recovery is available through `wrgr storage backups` and the reviewed
restore flow. Read the repository automation guide for exit codes and recovery
semantics.
