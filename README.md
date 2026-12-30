# Warigari

Warigari keeps developer project layouts portable across machines. It scans local project folders, organizes Git repositories safely without overwriting files, synchronizes the layout through a private GitHub repository or offline archives, and restores workspaces on another computer through reviewed plans.

[한국어](docs/ko.md) · [简体中文](docs/zh-Hans.md) · [हिन्दी](docs/hi.md) · [Español](docs/es.md) · [Français](docs/fr.md) · [Install](docs/install.md) · [UI guide](docs/ui-guide.md) · [CLI contract](docs/contracts/cli.md) · [Device migration](docs/device-migration.md) · [Automation](docs/automation-guide.md) · [Contributing](CONTRIBUTING.md)

Current version: `v1.43.0` (MIT). Targets Linux, macOS, and Windows on x64 and ARM64.

## Features

- **Workspaces and discovery** — Multiple workspaces with a per-device default. Folder scans stop at each Git repository, respect `.warigariignore`, and can register GitHub (including forks) and GitLab.com checkouts.
- **Safe local organization** — Category and repository moves, keep-files removal, recoverable quarantine, placement conflict resolution, and durable operation history with resume and cancel. Existing folders are never overwritten.
- **Git operations** — Selective and batch `status`, `clone`, `fetch`, fast-forward-only `pull`, and ordinary `push`, plus reviewed first publication (ignore rules, file selection, and repository metadata). No force-push, auto-stash, auto-merge, or auto-rebase.
- **Catalog sync and device handoff** — Private GitHub catalog storage with manual upload/download, automatic downloads, optional automatic uploads, entry-level conflict review, work sessions, and shared restore profiles pinned to exact commits.
- **Device setup and offline transfer** — Resumable device setup (up to 2,048 projects in groups of 128), workspace health and repository location comparison, workspace update checks with selective failure retry, migration rehearsal, `.repos` import/export, workspace bundles, and full or incremental offline Git transfer ZIPs.
- **Environments and credential vault** — Runtime inspection (`node`, `python`, `bun`, `go`), isolated `mise` installations, `.warigari-environment.json` activation (`environment shell`/`exec`), and an encrypted credential vault backed by OS credential stores.
- **CLI, local UI, and automation** — Equivalent `wrgr` and `warigari` commands, a bundled Svelte web UI (`wrgr ui`, localized in `en`, `ko`, `zh-Hans`, `hi`, `es`, and `fr`), strict JSON request execution backed by schemas, and verified upgrades for global npm, pnpm, Bun, and direct archive installs.

Uncommitted file transfer between machines is out of scope.

## Install and update

Install from a direct release archive on GitHub Releases or build from source. Global npm, pnpm, and Bun packages use a Node.js launcher (Node.js `>=24`) with optional platform packages; direct ZIP executables bundle the UI and require no Node.js or Go installation. Git and `gh` are used for Git and GitHub workflows, not for `version`, `help`, or the local UI.

```sh
wrgr upgrade --check
wrgr upgrade --yes   # Stop the running UI first
```

See [docs/install.md](docs/install.md) for package managers, direct executable setup, SHA-256 verification, automatic ZIP updates, and Windows sign-in startup.

## Build and run from source

Prerequisites: Go `1.27.5` (`go 1.27.0` module requirement), Node.js `>=24`, and Bun `1.4.5`.

```sh
bun install --frozen-lockfile
bun run build
bun run cli version --json
bun run cli ui
```

The checkout command does not modify global installations. For headless use, run `bun run cli ui --no-open` and open the private launch file printed in the terminal (do not share that file). Stop the foreground server with `Ctrl+C`.

## Usage

Commands below use `bun run cli`; installed builds expose equivalent `wrgr` and `warigari` binaries. Replace placeholder IDs (`plan_<uuid>`, `ws_<uuid>`, `repo_<uuid>`, etc.) with IDs returned by prior commands.

### Configure a workspace

Workspace creation saves configuration without scanning or moving files. The first workspace becomes the local default. Set an absolute `WARIGARI_DATA_DIR` to isolate metadata.

```sh
bun run cli workspace list --json
bun run cli workspace create --name Default --root /absolute/existing/projects --plan --json
bun run cli plan show plan_<uuid> --json
bun run cli plan apply plan_<uuid> --json --non-interactive
```

Pass `--yes` instead of `--plan` to create directly, `workspace select --workspace ws_<uuid> --yes` to change the local default, or `workspace set-root --workspace ws_<uuid> --root /absolute/existing/other --plan` to preview a metadata root change without moving folders. Windows accepts native absolute paths such as `C:\Projects`. Inspect metadata backups with `storage status` and `storage backups`.

### Discover and organize projects

```sh
bun run cli scan --workspace ws_<uuid> --json
bun run cli scan register --workspace ws_<uuid> --scan scan_<uuid> \
  --candidate candidate_<sha256hex> --plan --json
bun run cli plan apply plan_<uuid> --json

bun run cli category list --workspace ws_<uuid> --json
bun run cli category add --workspace ws_<uuid> --name Personal --plan --json
bun run cli repo move repo_<uuid> --workspace ws_<uuid> --category cat_<uuid> --plan --json
bun run cli plan apply plan_<uuid> --json

bun run cli operation list --json
bun run cli operation show op_<uuid> --json
bun run cli operation resume op_<uuid> --json
```

Repeat `--candidate` to register multiple projects; parent categories are included automatically. Blocked placements offer explicit alternatives and never overwrite existing folders. Catalog removal can keep files or move selected items into recoverable quarantine; local checkout removal keeps the catalog entry and supports quarantine or separately confirmed permanent deletion.

### Check local update scope

In **Overview**, compare locally linked repositories with those not yet linked,
excluded on this device, or in need of review. Run
`wrgr workspace update-scope -w WORKSPACE_ID --json` for the same breakdown.
This read-only inspection does not fetch, change bindings or approve a pull.
Use **Recheck folders** after finishing a Git operation. See the
[UI guide](docs/ui-guide.md) for recovery actions.

### Continue a workspace update

Open **Overview → Update workspace** to review a paused selection after
restarting or accepting a catalog. **Return to workspace update** keeps
the workspace selected. Check additions, removals and device exclusions
before fetching the remaining original targets. Pull requires a new approval.

```sh
wrgr workspace update-flow -w WORKSPACE_ID --start --fetch --concurrency 4 --json
wrgr workspace update-flow -w WORKSPACE_ID --json
wrgr workspace update-flow -w WORKSPACE_ID --resume INTENT_ID --review REVIEW_DIGEST --json
wrgr workspace update-flow -w WORKSPACE_ID --report PLAN_ID --json
```

Use `workspace update-page --include-flow` to read verification evidence for
only the visible rows with the same journal revision. Older journals omit
this evidence. A matching tracking branch only describes the local Git refs.
Check the fetch status and timestamp before treating the remote as verified.

The first command saves a selection without contacting Git. Resume uses the
latest inspection digest. Omit `--fetch` at start to check local tracking
information only. The shared summary reports verified fetch times, checked
and accepted catalog commits, local HEAD transitions and retry origins.
To approve a reviewed fast-forward plan, use
`wrgr workspace update -w WORKSPACE_ID --apply PLAN_ID --yes --json`.

### Choose projects for this device

In Catalog sync, choose **Exclude on this device** for an unlinked repository.
Overview, Catalog sync and Set up this computer show the excluded count and
**Return to pending**. Neither action clones or removes files. For a linked
checkout, review local checkout removal separately. Other devices retain
their own choices. A changed policy requires a fresh placement or restore review.

```sh
wrgr workspace exclusions --json
wrgr workspace exclude REPOSITORY_ID --workspace WORKSPACE_ID --expect-revision REVISION --json
wrgr sync placements --summary --json
wrgr sync placements --summary --include-excluded --json
wrgr workspace exclude REPOSITORY_ID --workspace WORKSPACE_ID --expect-revision NEW_REVISION --undo --json
```

Use the returned revision for each change. The initial token is `initial`.

### Delete a quarantined copy

To permanently delete one quarantined copy, verify the receipt and review
the original path first. **Local files and unpushed commits in that copy
will be lost irreversibly.** Only apply the saved plan after checking it.

```sh
wrgr trash inspect --workspace ws_<uuid> --json
wrgr trash purge op_<uuid> <entity-id> --workspace ws_<uuid> --acknowledge-risk --plan --json
wrgr plan apply plan_<uuid> --json
```

For a migrated v2 catalog, use `wrgr job submit plan_<uuid> --workspace ws_<uuid> --yes --wait --json` for the final approval.


### Work with Git

```sh
bun run cli repo status --workspace ws_<uuid> --json
bun run cli repo fetch --workspace ws_<uuid> --repo repo_<uuid> --plan --json
bun run cli plan apply plan_<uuid> --json
bun run cli auth status --json
```

`pull` and `push` follow the same review-and-apply flow. `pull` requires a clean working tree and only fast-forwards. Counts without a recent fetch stay marked stale; unavailable counts are reported as unknown rather than zero. Use `repo clone --github owner/repository --category root --plan` to clone a new repository.

### Sync and restore across devices

```sh
# Connect a private catalog and upload from the first device
bun run cli sync connect --repository owner/private-catalog --plan --json
bun run cli plan apply plan_<uuid> --json
bun run cli sync upload --plan --json
bun run cli plan apply plan_<uuid> --json

# Download and attach on another device
bun run cli sync download --plan --json
bun run cli plan apply plan_<uuid> --json
bun run cli sync status --json
bun run cli workspace attach --workspace ws_<uuid> --root /absolute/existing/projects --plan --json
bun run cli plan apply plan_<uuid> --json
bun run cli category place cat_<uuid> --workspace ws_<uuid> --plan --json
bun run cli plan apply plan_<uuid> --json
bun run cli repo clone --workspace ws_<uuid> --repo repo_<uuid> --plan --json
```

Select your GitHub account explicitly before connecting. On a new device, download before creating an unrelated workspace, then attach the shared workspace ID to a local root and place parent categories first. Accepting a catalog never moves/deletes local folders or clones unselected repositories. Remote deletions leave local orphan bindings for explicit keep-files or quarantine decisions. Check automatic sync state with `sync automatic-status --json`, inspect desired vs. actual layout with `workspace reconcile`, and review saved/pinned restores with `workspace restore-review` and `workspace restore-overview`.

### Device setup, updates, health, and offline transfer

```sh
wrgr setup inspect --json                                      # Local readiness and checkpoints
wrgr workspace update -w ws_<uuid> --check --json              # Check app, catalog, and tracked branches
wrgr workspace update-page -w ws_<uuid> --include-flow --json              # Latest saved report, counts and 12 rows
wrgr workspace update-page -w ws_<uuid> --report plan_<uuid> --state failed --page 2 --revision sha256:<digest> --json
wrgr workspace health --workspace ws_<uuid> --locations --json # Compare registered paths with local checkouts
wrgr transfer export --workspace ws_<uuid> --repo repo_<uuid> --output dev.warigari --json
wrgr environment inspect --workspace ws_<uuid> --repo repo_<uuid> --json
```

These workflows are also available in the local UI under **Overview**, **Set up this computer**, and **Projects → More actions → Preview project environment**:

- [Device setup](docs/contracts/cli.md#device-setup) — Plans up to 2,048 projects in checkpointed groups of 128, including reconnect-only mode and shared profile bundles.
- [Workspace update](docs/contracts/cli.md#workspace-update) — Fetches tracked branches, reviews clean fast-forwards, shows the latest report, and retries only failed projects.
- [Workspace health](docs/contracts/cli.md#workspace-health) — Summarizes recorded state, runs on-demand inspections, and compares repository locations across local checkouts.
- [Offline transfer](docs/contracts/cli.md#offline-transfer) — Exports, inspects, imports, restores, and compares full or incremental Git bundles over removable storage without contacting the Git host.
- [Project activation](docs/contracts/cli.md#project-activation) — Inspects runtime requirements, installs isolated `mise` toolchains, and runs `environment shell`/`exec` against a checkout.
- [Device migration guide](docs/device-migration.md) and [UI guide](docs/ui-guide.md) — Private HTTPS checkouts, device handoff, work sessions, migration rehearsal, and selective recovery.

### JSON automation

```sh
bun run cli schema --json --non-interactive
bun run cli request --file request.json --json --non-interactive
bun run test:automation
```

Discover supported commands, schemas, and confirmation rules through `schema`. Direct mutations require explicit confirmation; saved plans, removal policies, conflict choices, and revision guards remain enforced. See [docs/automation-guide.md](docs/automation-guide.md) and [examples/automation-client.mjs](examples/automation-client.mjs).

## Verification

```sh
bun run check
bun run test
bunx playwright install chromium
bun run test:e2e
```

`bun run verify` runs build, checks, tests, and browser tests in sequence and writes logs to `dist/verify-*.log`. To smoke-test local distribution packages:

```sh
bun run build:all
bun run pack:local
bun run test:packages
```

Automated checks use disposable temporary folders and local Git transports; they do not touch GitHub or your project directories.

## Documentation

| Document | Purpose |
| --- | --- |
| [Requirements](docs/requirements.md) | Scope and acceptance scenarios |
| [Architecture](docs/architecture.md) | Go core, Svelte UI, local HTTP, and packaging |
| [Development plan](docs/development-plan.md) | Milestones, dependencies, and exit criteria |
| [Operational policies](docs/policies.md) | Auth, discovery, paths, Git, deletion, and sync rules |
| [Credential vault](docs/credential-vault.md) | Encrypted named credentials across devices |
| [Data contracts](docs/contracts/data.md) | Shared catalog and device-local state schemas |
| [Operation contracts](docs/contracts/operations.md) | Plans, conflicts, preconditions, and recovery |
| [CLI contract](docs/contracts/cli.md) | Commands, flags, JSON envelopes, errors, and exit codes |
| [HTTP contract](docs/contracts/http-api.md) | Local UI transport and session boundary |
| [Automation guide](docs/automation-guide.md) | Schemas, exit codes, replay, and client guidance |
| [Install and update](docs/install.md) | Package and direct executable workflows |
| [UI guide](docs/ui-guide.md) | Setup, restoration, Git work, and recovery in the workbench |
| [Device migration](docs/device-migration.md) | Private checkouts, offline bundles, and recovery flows |

Historical milestone records are kept in `docs/phase-1.md` through `docs/phase-10.md`.

## Contributing

Read [CONTRIBUTING.md](CONTRIBUTING.md) before submitting changes. Documentation, code comments, and public interfaces are written in English.

## License

[MIT](LICENSE), copyright 2026 Warigari contributors.
