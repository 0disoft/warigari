# Warigari CLI packages

This is a development build of Warigari. The package bundles a native Go
executable and its local Svelte UI. No compiler or Vite server is required on
the installation machine. The Node launcher requires Node.js 24 or later.

Implemented through phase 10:

```sh
wrgr --help
warigari version --json
wrgr doctor --json
wrgr schema --json
wrgr completion bash
wrgr ui
wrgr ui --no-open
wrgr workspace list --json
wrgr workspace create --name Default --root /absolute/existing/projects --plan --json
wrgr plan show plan_<uuid> --json
wrgr plan apply plan_<uuid> --json
wrgr storage status --json
wrgr storage backups --json
wrgr scan --workspace ws_<uuid> --json
wrgr scan register --workspace ws_<uuid> --scan scan_<uuid> --candidate candidate_<sha256hex> --plan --json
wrgr category list --workspace ws_<uuid> --json
wrgr category add --workspace ws_<uuid> --name Personal --plan --json
wrgr repo move repo_<uuid> --workspace ws_<uuid> --category cat_<uuid> --plan --json
wrgr operation list --json
wrgr trash list --workspace ws_<uuid> --json
wrgr repo status --workspace ws_<uuid> --json
wrgr repo fetch --workspace ws_<uuid> --repo repo_<uuid> --plan --json
wrgr auth status --json
wrgr operation retry op_<uuid> --repo repo_<uuid> --json
wrgr sync status --json
wrgr sync connect --repository owner/private-catalog --plan --json
wrgr sync upload --plan --json
wrgr sync download --plan --json
wrgr workspace attach --workspace ws_<uuid> --root /absolute/existing/projects --plan --json
wrgr category place cat_<uuid> --workspace ws_<uuid> --plan --json
```

Both aliases are equivalent. `doctor` reports dependency availability and
platform directories without creating settings or inspecting credential values.
Git and GitHub CLI are needed for later Git/GitHub features, not for help or the
local runtime screen or workspace configuration. Replace the plan placeholder with
the returned ID. Direct workspace mutations require `--yes`; root changes never
move existing project files. The UI supports workspace setup and metadata recovery.
Discovery and selected registration save metadata and verified bindings without
changing project files. The root .warigariignore and explicit exclusions control
scanning; special Git structures stay diagnostic-only. Classification edits, guarded folder moves, keep-files removal, quarantine,
restore, and durable operation resume/cancel are available through CLI and UI.
Occupied folders are never overwritten. Explicitly review a plan before applying
it; non-interactive removal needs --keep-files or --quarantine. Quarantining
repositories needs --acknowledge-risk because quarantine conservatively treats repository risk as unknown.
Git status/counts, clone, fetch, fast-forward-only pull, ordinary push, captured
batches, cancellation, selective retry, account setup, and private repository
listing/creation are implemented. Manual private catalog upload/download,
baseline-aware conflicts, root attachment, separately reviewed placement/clones,
and explicit local orphan decisions are implemented. Global npm, pnpm, and Bun upgrades are implemented. Native Windows/macOS verification and live GitHub integration remain
pending. Use --plan to review Git work, --repo ID or --all for an explicit
mutation selection, and operation show to inspect durable per-item outcomes.

`ui` runs in the foreground on an available loopback port. It opens a one-time
authenticated browser link. For `--no-open`, open the private `open.html` file
whose path is printed in the terminal. The file contains a secret and must not
be shared or uploaded. The server never prints that secret. Press Ctrl+C to
stop; closing a tab does not stop the server. Normal shutdown removes the
temporary launch file. A forced kill can leave a private stale file; the link
stops being valid with that server process.

Platform packages are exact-version optional dependencies. Do not omit optional
dependencies. The launcher does not download a binary on first run. Missing or
mismatched platform packages yield an actionable error. Package names and the
`@warigari` scope must be verified/secured before a public release; local
tarball testing does not reserve them.

License: MIT.

Catalog synchronization is manual and global. Select a GitHub account first.
Download restores shared IDs without copying another device's roots or files;
attach a local root and separately review category placement and selected clones.
Remote removals preserve local folders. Inspect transfer history before retrying
an uncertain write; resume verifies a recorded push rather than repeating it.

The UI includes guided setup/restoration, a nested searchable project hierarchy,
reviewed moves/removal and conflicts, pending placements, selected Git batches,
recovery history, and diagnostics. One **Refresh workbench** action observes CLI
changes. Navigation remains available on narrow screens. The bundled UI checks release availability on package startup.
The development-only browser transport fixture is not included in these packages.

Structured automation can submit one strict application request through
`warigari request --file FILE|- --json --non-interactive`. Discover supported
commands/modes and confirmation/replay policy with `schema`. The document owns
request/workspace IDs. Direct mutation requires explicit `--yes`; removal,
conflicts, captured selections and stale-plan checks remain mandatory. JSON
always uses non-interactive safety. Completion scripts support both aliases.

Use `wrgr upgrade --check --json` to inspect the current release, then stop any
running UI and use `wrgr upgrade --yes` to upgrade the verified global location.
Scripts can pass `--target VERSION` to require the reviewed release. Upgrade
backs up readable state and verifies the resulting executable and embedded UI.
