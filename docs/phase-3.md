# Phase 3 — Workspace and local persistence

Implemented on 2026-11-17. All filesystem tests use disposable directories.
This phase configures workspaces and persists their metadata; discovery and
project-folder operations retain their original phase 4–5 boundaries.

## Delivered behavior

- First-use reads return an uninitialized, empty workspace list without creating
  application data. Saving the first workspace makes it this device's default.
  The CLI defaults its display name to `Default`; the root must be explicit.
- Multiple workspaces have stable IDs, independent local roots, and a selectable
  device-local default. Scoped mutations require `--workspace`, even when a
  default exists. Catalog order is canonical ID order, not default selection.
- Root configuration accepts an existing readable absolute directory, resolves
  symlinks, records the native directory identity, and rejects filesystem roots,
  overlapping workspace roots, and overlap with private application storage.
  Plans recheck both settings revisions and root identity at application time.
- Root changes update metadata and leave all existing project files in place.
  Roots with existing bindings require later explicit reconciliation and are
  blocked with `USER_SELECTION_REQUIRED`; they are never silently retargeted.
- Actual relative category/repository bindings, orphan state, and pending target
  revisions are persisted and validated against the paired catalog. Newly
  configured roots have empty bindings. Scanning will register real discoveries
  in phase 4; no paths are guessed from the catalog.
- CLI and authenticated HTTP use one Go dispatcher, JSON Schema validator, and
  transactional store. The Svelte UI supports setup, selection, root changes,
  plan review/application, refresh after CLI changes, and explicit recovery.

## Storage and publication

`doctor --json` exposes the actual directory locations. The data directory is
`$XDG_DATA_HOME/warigari` (default `~/.local/share/warigari`) on Linux,
`~/Library/Application Support/warigari` on macOS, and
`%LOCALAPPDATA%\warigari` on Windows. An absolute `WARIGARI_DATA_DIR` overrides
only that directory and isolates tests or separate profiles.

```text
device.json                      Seed identity for staged first-use plans
state.json                       Authoritative paired catalog/local snapshot
.lock                            Persistent cross-process lock file
plans/plan_<uuid>.json            Validated workspace plan and staged draft
backups/snapshot-<sha256>.json    Immutable content-addressed snapshots
pending.json                     Authorized metadata publication intent
initialized                      Evidence that missing state is not first use
recovery.json                    Explicit recovery publication intent
preserved/                       Original bytes/plans retained by recovery
```

The [snapshot schema](../contracts/schemas/snapshot.schema.json) contains the
shared catalog, local state, and durable workspace request receipts in one
publication unit. This prevents mismatched catalog/local files after interruption.
Only the catalog portion is eligible for future GitHub synchronization.

Each operation takes a process-wide filesystem lock through `gofrs/flock`, with
a five-second bounded wait. Separate CLI processes and UI requests therefore
read/check/publish serially. The lock file is never unlinked to avoid split locks.
There is no long network work inside this metadata critical section.

Publication validates the complete target, retains the previous and new immutable
snapshots, and atomically writes `pending.json`. That intent is the commit point.
It then atomically replaces `state.json`, marks initialization, and retires the
intent. Files are flushed before replacement; Unix parent directories are synced.
Windows replacement uses `MoveFileEx` with replacement and write-through flags.
The next ordinary read or mutation completes a matching authorized intent after
an interruption. A dry-run/plan preview refuses unfinished publication rather
than silently completing it. A successful reply is not required for a committed
request to be found on retry.

Files/directories are created with owner-only POSIX modes. Native Windows ACL
behavior remains subject to the user's profile permissions and native CI.
Do not interpret these tests as a power-loss guarantee on every filesystem or as
coordination with external editors that ignore the application lock. Local disks
are the intended application-data location; network/sync-mounted stores are not
verified. Recovery snapshots are retained without automatic pruning in this phase.

## Parsing and compatibility

The runtime uses JSON Schema 2020-12 and semantic graph/path checks directly in
Go. It does not run Node.js for validation. The same positive/negative corpus is
executed by both validators. Unicode NFC and full case folding preserve the
portable naming policy. A bounded ECMAScript-compatible regex engine supports
the checked-in schemas; external schema loading is disabled.

Before validation, strict JSON parsing rejects duplicate decoded member names,
invalid UTF-8, unpaired escaped surrogates, trailing documents, excessive nesting,
and oversized data. Private JSON limits are 8 MiB, 128 nested levels, and 100,000
nodes; HTTP command requests retain their 64 KiB limit. Private reads require
bounded regular files and reject metadata symlinks. Canonical bytes and local
checksums have Go golden/round-trip tests. A local revision excludes its own
`stateRevision` property and the receipt ledger.

Unreadable, malformed, unknown-field, or unsupported-version data never becomes
an empty replacement state. Future formats/versions block writes and restoration.
No migration or compatibility downgrade is implemented yet.

## Plans, retries, and recovery

Workspace mutations accept `--plan` or `--dry-run`. A stored plan records a full
draft, exact metadata actions, device/workspace IDs, base/target revisions, and
root evidence. `plan apply` reconstructs and validates the change before writing;
it does not execute caller-selected paths or trust a modified draft. Only
catalog/local metadata publication actions are executable in phase 3.

A fresh dry-run creates no application directory, identity, or saved plan.
An existing store may create/open its coordination lock. `--plan` stores a plan
and device seed but does not initialize a workspace. Direct CLI mutations require
`--yes`; applying an explicit plan ID is confirmation of that reviewed plan.
`plan cancel` is idempotent by plan ID and cannot cancel a committed change.

Use `--request-id req_<uuid>` to retry an uncertain workspace execution or plan
application with identical input. The committed snapshot stores its result
receipt; conflicting input yields `REQUEST_ID_REUSED`. Reapplying a committed
plan returns its recorded outcome without creating a second workspace. Receipts
describe that historical outcome; query `workspace list` for current settings.
Full file/Git operation journals and their status commands belong to later phases.

`storage status` diagnoses the current file; `storage backups` lists validated
snapshots with their revisions, workspace counts, and saved-file timestamps.
The UI exposes recovery when workspace reading fails. Recovery previews a chosen
backup and the current raw-byte digest. Confirmation must repeat that exact digest
(or explicitly confirm absence). It preserves current bytes and prior journals,
archives saved plans, and publishes through a separate recovery intent so an
interruption can finish safely. Existing project directories are never touched.

This byte-digest recovery flow is an explicit exception to ordinary domain plans,
which require readable base state. It can recover malformed known-format state;
it refuses unknown fields and future schemas instead of stripping them. Files
that cannot be read/preserved safely, or a damaged device seed, need manual
inspection outside this command.
Requests found only in later valid backups are retained as reverted receipts so
an old retry cannot recreate a workspace after a rollback. Restored-away requests
require new review and a new request ID. Recovery is not an uncommitted-file backup.

## Local verification

Verified locally on Linux amd64 with the pinned Go/Bun dependencies:

| Check                         | Result                                                            |
| ----------------------------- | ----------------------------------------------------------------- |
| `bun run check`               | Contract checks, Svelte/TypeScript checks, and Go vet passed      |
| `bun run test`                | 94 JavaScript tests and all Go packages passed                    |
| Shared schema/semantic corpus | 74 cases passed in both Go and the development checker            |
| `go test -race ./...`         | All packages passed with race detection                           |
| `bun run build:all`           | Linux, macOS, Windows × amd64/arm64 built successfully            |
| `bun run test:e2e`            | Three Chromium tests passed; desktop/mobile screenshots inspected |
| `bun run pack:local`          | Seven local tarballs generated with licenses and notices          |
| `bun run test:packages`       | npm, pnpm, Bun installed isolated tarballs; both aliases passed   |

Storage tests cover fresh/dry-run behavior, first-use plans, concurrent writers,
request and plan replay, stale/replaced roots, modified/cancelled plans, persisted
actual bindings, blocked bound-root retargeting, corrupt/missing/linked files,
unknown fields and future snapshot/seed/plan/journal versions, cancellable lock
waits, interrupted publication/recovery, digest-guarded restoration, and retained
reverted receipts. Native integration runs ten concurrent changes across separate
CLI processes and HTTP requests against one store and checks that none are lost.
Browser tests cover first setup, plan application, CLI refresh, selection, root
settings, explicit recovery, session reload/logout, and narrow-screen overflow.

No live project root or GitHub repository was used for mutation tests. Hosted CI
is configured to repeat native checks on all six targets, but has not run.
Native Windows/macOS execution remains pending; cross-builds alone do not verify
native filesystem, locking, ACL, package-manager, or browser behavior.

## Deferred work

Discovery, ignore rules, Git inspection, binding registration, classification
edits, folder moves/deletion, private catalog synchronization, authentication,
batch Git operations, and upgrades remain assigned to phases 4–10. `workspace
remove`, `plan resolve`, operation status, and SSE are still unavailable. Package
publication, remote creation, and pushes were not performed.
