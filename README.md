# Warigari

Warigari keeps a developer's project layout portable across laptops. Scan an
existing folder, organize its repositories, upload the catalog to a private
GitHub repository, and restore the layout on another computer.

**Development version: v1.33.0.**

Open **Overview → Update workspace** to check Warigari and the catalog,
fetch tracked branches and review clean fast-forwards. Open **Last update
report** to review only failed projects after a partial update. The workflow is
available with [workspace update](docs/contracts/cli.md#workspace-update).

Open **Overview → Repository locations → Compare locations** to compare
registered folders with other local checkouts of the same remote. Review
a missing binding before reconnecting it in place. The equivalent read-only
command is [workspace health --locations](docs/contracts/cli.md#workspace-health).

In **Set up this computer**, inspect full or incremental Git packages,
review imports, restore missing projects and compare the resulting environment.
Download a local JSON setup report. See the [device migration guide](docs/device-migration.md)
for private HTTPS checkouts, selective metadata recovery, profile workspaces
and the behavior of independent clone groups.

Move selected Git histories on removable storage with
[offline transfer](docs/contracts/cli.md#offline-transfer). Preview object
size, use a full package as an incremental base, restore missing checkouts
and compare the two environments without contacting the Git host.

Plan up to 2,048 projects in device setup. Warigari reviews ordered clone
groups of at most 128 and checkpoints each result. Combine shared profiles,
choose the download limit, and check [setup progress](docs/contracts/cli.md#device-setup).
Repeated local inspections reuse parsed declarations after checking the file
identity and content again.

Use **Projects → More actions → Preview project environment** to check
runtime versions, open a prepared terminal or editor, and save optional
project requirements. See [project activation](docs/contracts/cli.md#project-activation)
for command execution, sharing and inventory.

Start with **Set up this computer** or `wrgr setup inspect --json`. Review
a workspace, selected projects or a saved session and resume from local
checkpoints. Reconnect-only mode never approves a clone. See the
[setup commands](docs/contracts/cli.md#device-setup).

Open Overview to see workspace health and recommended next steps from recorded
data. Inspect selected projects on demand with no automatic installations,
clones or pushes. The CLI exposes the same report via `wrgr workspace health`.

Check runtime requirements across projects, review isolated mise installations
and verify restored checkouts against a profile. Export the results locally
from [Development environment](docs/ui-guide.md#verify-a-development-environment).

Review cached Git activity in Overview, verify published work and save selected
checkouts as a work session. On another device, sync the catalog and review
the pinned commits in Shared restore profiles. Compare saved branches and
commits with each local checkout and filter for differences before resuming. See [device handoff](docs/ui-guide.md#hand-off-work-to-another-device).

Migration rehearsal can now check remote access in resumable batches, retry
failed routes, and open a fresh restore review for selected projects without
changing the saved selection. See the [migration guide](docs/ui-guide.md#rehearse-a-migration).

Warigari supports CLI and local UI project management, private catalog
synchronization, and second-device restoration. The CLI exposes strict JSON
automation and an updater for verified global npm, pnpm, and Bun installs.
The v0.6.0 restore guide shows which projects are already connected, previews
matching checkouts or a fresh clone, and surfaces placement conflicts beside the
selected project. The [installation guide](docs/install.md) covers v0.5.0
compatibility and the local upgrade check.
In v0.7.0, the project list loads before automatic Git inspection checks the
current page and selected repositories. Recovery history loads in pages, and
first publication applies Git ignore rules before reviewing candidate files.
In v0.8.0, the vault can use OS credential stores, provide one named credential
to a terminal-approved program, and review synchronization conflicts by entry.
In v0.9.0, workspace layouts can travel in an offline JSON file. The restore
guide reopens projects selected on this device and flags catalog moves,
missing entries, and occupied locations.
In v0.10.0, the restore guide checks only the visible page of project paths.
Review a saved selection together, choose matching local checkouts individually,
or preview and approve a batch of new clones with the required parent folders.
In v0.12.0, use workspace readiness to check the selected projects, installed
tools, and explicitly named vault entries before starting work. A device-local
GitLab.com mapping lets a catalog project use the same reviewed checkout and
clone flows as existing GitHub projects.
In v0.13.0, the local UI and `wrgr workspace restore-review` use the same
read-only review for saved selections and explicitly selected repositories.
Repeated reviews in the running workbench reuse Git config parsing while
checking for new folders, changed remotes, and alternate checkouts.
In v0.14.0, approved restore groups retain their progress on this device.
The workbench shows completed work after restart and reviews remaining projects.
Workspace readiness also offers an explicit Git read-access check for individual
GitHub and GitLab.com projects.
In v0.15.0, selected GitLab mappings can be moved between devices in a
separate transfer file. Import previews show conflicts and require explicit
approval. Operation history reuses journal summaries for repeat page queries.
In v0.16.0, first publication reviews a GitHub description, homepage URL, and
topics before the first push. The UI and CLI also offer explicit metadata skipping.
In v0.17.0, catalog transfer recovery explains what happened from saved records.
Warigari can register GitHub forks and verify the route to an existing checkout.
In v0.18.0, the workbench guides restore using reviewed local evidence and pages
pending catalog placements on the server.
In v0.19.0, restore can use manifests with verified Git commits, and Git .repos
files can be imported and exported through the restore planner.
In v0.20.0, the UI loads diagnostics when requested, and Git batches distinguish
cancellation from interrupted operation history.
In v0.21.0, saved and pinned restore guidance is shared across CLI and UI.
Workspace bundles can combine the layout, verified commits, and selected GitLab
mappings, and commit capture reuses remote checks with bounded concurrency.
In v0.22.0, folder discovery can register GitLab.com checkouts directly. An
optional readiness report shows declared project tools and Dev Container files
from verified checkouts.
In v1.2.0, a shared restore profile pins independent checkouts across
workspaces. Review and approve a restore, reopen its recorded progress,
and reuse Git transfers for eligible placements of the same source. See the
[major upgrade guide](docs/install.md#upgrade-from-v0x-to-v12).
In v1.2.1, schema validation no longer treats regex timeouts as invalid data
during archive upgrades or automatic catalog checks. Embedded catalogs use
their declared schema version for validation and error reporting.
In v1.3.0, Windows archives provide opt-in sign-in setup. The Diagnostics and
Updates view shows the latest launcher stages, process creation time, and
the results of the startup and first periodic catalog checks. See the
[Windows sign-in guide](docs/install.md#start-at-sign-in-on-windows).
In v1.4.0, each device can opt in to uploading catalog changes after a minute
without edits. The automatic upload uses the same conflict checks and transfer
history as a manual upload.
In v1.5.0, the same worker schedules automatic downloads and uploads. The
Catalog sync page and `wrgr sync automatic-status --json` show the latest
check, pending uploads, retry times, and transfers that need review.
In v1.6.0, saved selections, exact-commit manifests, and shared profiles show
the same restore states and previous-attempt evidence. Review the remaining
placements after reopening the workbench or use `wrgr workspace restore-overview`.

In v0.11.0, `wrgr operation history` pages through file, Git, and catalog
operations together. The workbench rereads affected views after changes from
another tab or CLI process while keeping open forms.
Hosted runners verified npm, pnpm, and Bun on Linux, Windows, and macOS on x64
and ARM64. Local release artifacts include six direct archives and seven package
tarballs. Direct archives are available from GitHub Releases.

## Product

- Windows, Linux, and macOS.
- Equivalent `wrgr` and `warigari` commands; `wrgr ui` opens the bundled web UI.
- Multiple workspaces, beginning with one default workspace.
- Existing-folder discovery; scanning stops at each Git repository.
- Classification changes move real folders without overwriting existing data.
- Manual catalog transfers, automatic downloads, and optional automatic uploads using a private GitHub repository.
- Selective and batch clone, fetch, fast-forward-only pull, and ordinary push.
- Machine-readable CLI contracts for external LLMs and scripts.
- Package-manager installation, update notifications, and `wrgr upgrade`.

Uncommitted file transfer between computers is outside the first release.

## Start reading

| Document                                            | Purpose                                                                           |
| --------------------------------------------------- | --------------------------------------------------------------------------------- |
| [Requirements](docs/requirements.md)                | Accepted scope and acceptance scenarios                                           |
| [Architecture](docs/architecture.md)                | Go, Svelte, local HTTP, packaging, and ownership                                  |
| [Development plan](docs/development-plan.md)        | Ten phases, dependencies, and exit criteria                                       |
| [Operational policies](docs/policies.md)            | Authentication, discovery, paths, Git, deletion, and synchronization              |
| [Encrypted credential vault](docs/credential-vault.md) | Sync, use, and merge named credentials across devices |
| [Data contracts](docs/contracts/data.md)            | Shared catalog and device-local state                                             |
| [Operation contracts](docs/contracts/operations.md) | Plans, conflicts, preconditions, and recovery                                     |
| [CLI contract](docs/contracts/cli.md)               | Commands, flags, JSON, errors, and exit codes                                     |
| [HTTP contract](docs/contracts/http-api.md)         | Local UI transport and session boundary                                           |
| [Phase 1 record](docs/phase-1.md)                   | Deliverables, validation, and deferred implementation                             |
| [Phase 2 record](docs/phase-2.md)                   | Runtime, UI, packaging, evidence, and platform limits                             |
| [Phase 3 record](docs/phase-3.md)                   | Workspace setup, transactional storage, plans, and recovery                       |
| [Phase 4 record](docs/phase-4.md)                   | Discovery, ignore rules, selected registration, and evidence                      |
| [Phase 5 record](docs/phase-5.md)                   | Classification, no-clobber moves, quarantine, and interruption recovery           |
| [Phase 6 record](docs/phase-6.md)                   | GitHub setup, Git operations/counts, bounded batches, and selective retry         |
| [Phase 7 record](docs/phase-7.md)                   | Private catalog merge/transport, device roots, placement, and orphan decisions    |
| [Phase 8 record](docs/phase-8.md)                   | Connected UI, project tree, shared refresh, and full browser restoration journey  |
| [Phase 9 record](docs/phase-9.md)                   | CLI audit, strict JSON transport, output contracts, and external-process evidence |
| [Automation guide](docs/automation-guide.md)        | Schemas, explicit choices, exit codes, replay, and a tested client                |
| [Phase 10 record](docs/phase-10.md)                 | Update behavior, coordination, and release evidence                               |
| [Install and update](docs/install.md)               | Package and direct executable workflows                                           |
| [UI guide](docs/ui-guide.md)                        | First setup, restoration, Git work, and recovery                                  |

## Install and update

Use the direct release archives or build the local packages from source. The
public package installation commands apply once a release is published.
Check availability with `wrgr upgrade --check`. For a verified global package
install, stop the UI and use `wrgr upgrade --yes`. See the
[installation guide](docs/install.md) for exact-version confirmation and direct
binary replacement.

## Build and run

Development prerequisites: Go 1.27.5, Node.js 24 or later, and Bun 1.4.5.
Installed packages use a prebuilt Go executable and need no Go compiler or Vite.
Git and `gh` are detected by diagnostics but are not needed for version/help/UI.

```sh
bun install --frozen-lockfile
bun run build
bun run cli version --json
bun run cli ui
```

Both `wrgr` and `warigari` are registered by the installable launcher package.
The checkout command above does not modify your global installation. For headless
use, run `bun run cli ui --no-open` and open the private launch file printed in
the terminal. Do not share that file. Stop the foreground server with Ctrl+C.

## Configure a workspace

Choose an existing root folder. Workspace creation saves its configuration;
scanning and folder operations are separate explicit actions. The first saved workspace becomes this computer's default.

```sh
bun run cli workspace list --json
bun run cli workspace create --name Default --root /absolute/existing/projects --plan --json
bun run cli plan show plan_<uuid> --json
bun run cli plan apply plan_<uuid> --json --non-interactive
bun run cli ui
```

Replace `plan_<uuid>` with the exact ID returned by the preview. A direct creation
can use `--yes` instead of `--plan`. `workspace select --workspace ws_<uuid> --yes`
changes the local default. `workspace set-root --workspace ws_<uuid> --root
/absolute/existing/other --plan` previews a metadata reassociation; old folders
stay in place. Windows accepts native absolute paths such as `C:\Projects`.

Use `storage status` and `storage backups` to inspect metadata. Recovery requires
a selected backup, a raw-byte digest preview, and explicit confirmation; see the
[CLI contract](docs/contracts/cli.md) and [phase record](docs/phase-3.md).
The UI provides the same preview/apply and recovery workflows. An absolute
`WARIGARI_DATA_DIR` selects an isolated metadata profile; workspace roots must
remain outside it.

## Discover existing projects

```sh
bun run cli scan --workspace ws_<uuid> --json
bun run cli scan register --workspace ws_<uuid> --scan scan_<uuid> \
  --candidate candidate_<sha256hex> --plan --json
bun run cli plan apply plan_<uuid> --json
```

Use the IDs returned by prior commands. Repeat `--candidate` to select more
items; required parent categories are included automatically. Repositories stop
traversal, while exclusions and unsupported structures remain visible. The UI
provides the same scan/selection/preview workflow. See [phase 4](docs/phase-4.md)
for `.warigariignore`, configurable defaults, limits, and local-only classification.

## Organize and recover locally

```sh
bun run cli category list --workspace ws_<uuid> --json
bun run cli category add --workspace ws_<uuid> --name Personal --plan --json
bun run cli plan apply plan_<uuid> --json
bun run cli repo move repo_<uuid> --workspace ws_<uuid> --category cat_<uuid> --plan --json
bun run cli operation list --json
bun run cli operation show op_<uuid> --json
bun run cli operation resume op_<uuid> --json
```

Use the returned stable IDs. Review the plan before applying it. A blocked
placement offers explicit alternatives and never overwrites an existing folder.
Catalog removal can keep files or move selected subtrees into recoverable
quarantine. Local checkout removal keeps the catalog entry and offers either
quarantine or separately confirmed permanent deletion. See the
[CLI contract](docs/contracts/cli.md) for checkout removal and [phase 5](docs/phase-5.md)
for recovery and placement workflows.

## Inspect and work with Git

```sh
bun run cli repo status --workspace ws_<uuid> --json
bun run cli repo fetch --workspace ws_<uuid> --repo repo_<uuid> --plan --json
bun run cli plan apply plan_<uuid> --json
bun run cli operation list --json
bun run cli auth status --json
```

Use actual returned IDs. `pull` and `push` use the same review/apply flow. Pull
requires a clean working tree and only fast-forwards. Counts without a recent
fetch remain stale; unavailable counts are unknown, never zero. Clone can use
`repo clone --github owner/repository --category root --plan` before applying.
See [phase 6](docs/phase-6.md) for authentication, private repository creation,
selection limits, cancellation, and explicit retry of unsuccessful items.

## Synchronize and restore a layout

```sh
bun run cli sync connect --repository owner/private-catalog --plan --json
bun run cli plan apply plan_<uuid> --json
bun run cli sync upload --plan --json
bun run cli plan apply plan_<uuid> --json
# On another device, connect first and then download the catalog
bun run cli sync download --plan --json
bun run cli plan apply plan_<uuid> --json
bun run cli sync status --json
bun run cli workspace attach --workspace ws_<uuid> --root /absolute/existing/projects --plan --json
bun run cli plan apply plan_<uuid> --json
bun run cli category place cat_<uuid> --workspace ws_<uuid> --plan --json
bun run cli plan apply plan_<uuid> --json
bun run cli repo clone --workspace ws_<uuid> --repo repo_<uuid> --plan --json
```

Select your GitHub account explicitly before connecting. Replace placeholders
with returned IDs and review each plan. On a new device download before creating
an unrelated workspace, then attach its shared ID to your own root. Place parent
categories first. Catalog acceptance does not move/delete local folders or clone
unselected repositories. `workspace reconcile` reports desired/actual placements;
`category place` and `repo place` create reviewed per-item plans. Remote deletions
retain local orphan bindings for explicit keep-files or quarantine decisions.
See [phase 7](docs/phase-7.md) for private creation, conflict resolution, interrupted
transfers, per-device restoration, and verified boundaries.

## Automate through JSON

```sh
bun run cli schema --json --non-interactive
bun run cli request --file request.json --json --non-interactive
bun run test:automation
```

Use IDs and modes from the returned schemas. The request document owns identity
and workspace selection. Direct mutations require explicit confirmation; saved
plans, removal policies, conflict choices, and revision guards remain binding.
See the [automation guide](docs/automation-guide.md) and tested
[example client](examples/automation-client.mjs). No built-in model API is needed.

## Verify

```sh
bun run check
bun run test
bunx playwright install chromium
bun run test:e2e
```

After installing Chromium, `bun run verify` runs build, checks, tests and browser
tests in order and records their output in `dist/verify-*.log`.

Package-manager smoke tests use temporary prefixes and locally served tarballs:

```sh
bun run build:all
bun run pack:local
bun run test:packages
```

The checks cover contracts, types, Go services/security, native JSON output,
launcher selection, and browser behavior. They use disposable folders and do not access GitHub or the user's project
folders. Filesystem mutation tests relocate only temporary fixtures. See the
[phase 10 record](docs/phase-10.md) for the native package matrix. The
full browser journey builds a development-only Go fixture with local Git
transports; it is excluded from distribution packages.

## Contributing

Read [CONTRIBUTING.md](CONTRIBUTING.md) before making changes. Project
documentation, code comments, and public interfaces are written in English.

## License

[MIT](LICENSE), copyright 2026 Warigari contributors.
