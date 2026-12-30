# Architecture

## Selected stack

| Layer        | Selection                                                                             |
| ------------ | ------------------------------------------------------------------------------------- |
| Runtime core | Go 1.27, current supported patch pinned during phase 2                                |
| CLI          | Cobra; equivalent `wrgr` and `warigari` entrypoints                                   |
| UI           | Svelte 5, TypeScript, Vite, and Saylo. Static assets are embedded with Go `embed`.    |
| UI transport | Go `net/http`, JSON requests/results; streamed events planned                         |
| Git          | System Git through argument arrays and bounded subprocesses                           |
| GitHub       | `gh` for authenticated API operations; existing Git/SSH credentials for Git transport |
| Persistence  | Versioned JSON, atomic writes, backups, cross-process locks, operation journal        |
| Distribution | npm launcher and exact-version platform packages containing prebuilt Go binaries      |
| Development  | Bun with frozen lockfile, Go Modules, platform-native CI                              |
| Tests        | Go unit/integration tests, frontend tests, Playwright, shared contract corpus         |

Wails v3 server mode is technically compatible with a browser application. It
is not selected for the initial implementation because native windows are not
part of the accepted scope. A future Wails adapter can reuse application
services without moving domain logic into bindings.

## Ownership

```text
CLI adapter ─────────┐
                     ├── application services ─── domain rules
Local HTTP adapter ──┘             │
       │                          adapters
Svelte UI                 filesystem / Git / gh / local storage
```

Domain rules own IDs, graph validity, portable placement, change comparisons,
and valid state transitions. Application services own plans, locks, batch
coordination, and recovery. Adapters own I/O only. Svelte does not move files,
merge catalogs, resolve credentials, or decide whether a Git result succeeded.
The Node launcher selects and forwards to the Go binary; it owns no domain logic.

Runtime layout:

```text
cmd/warigari/          Cobra entrypoint
internal/domain/      catalog, placement, conflicts, and validation
internal/application/ planning, execution, synchronization, and recovery
internal/adapters/    Git, gh, filesystem, persistence, and HTTP
frontend/             Svelte/TypeScript UI
packages/             npm launcher and platform distribution metadata
contracts/            schemas, command catalog, error catalog, and examples
```

These directories describe phase-2+ ownership; empty runtime scaffolds are not
needed to declare phase 1 complete.

## Command and catalog boundaries in v1.30

Both transports enter `internal/application/dispatch.go` for shared requests.
`request.go` owns wire decoding. Dispatch validates typed requests before
opening storage and computes the digest from the original command, workspace,
mode and arguments. Restore approval keeps that digest when delegating to
`plan.apply`. Workspace reads live in `workspace_queries.go`, while
`workspaces.go` distinguishes preview, persistence and execution of changes.
Catalog, restore and storage commands each have their own handlers.

Within `internal/adapters/storage`, `sync.go` coordinates a catalog preview.
It checks admission and replay under lock, releases the lock for remote
inspection, then checks local revisions again before saving the plan.
`sync_remote.go` owns remote Git operations, `sync_plan_store.go` owns
persisted plan validation and lookup, and `sync_resolution.go` owns comparison
and conflict decisions. Automatic transfers share this planning path.

File operations use a separate journal. `file_journal.go` defines the record
and event format. `file_execution.go` runs approved steps, `file_checkpoint.go`
publishes verified progress, and `file_recovery.go` reconciles interrupted
steps. `file_operations.go` handles explicit operation requests. This split
preserves the journal format and checkpoint order.

In `frontend/src`, `Sync.svelte` owns the active review, approval and focus.
`catalog-placements.svelte.ts` owns paging, request cancellation and selection
across pages. `CatalogConflicts.svelte` collects decisions for the next
preview. `CatalogAutomation.svelte` and `CatalogTransferHistory.svelte`
render automatic checks and transfer outcomes independently.

## Three kinds of state

1. **Shared desired catalog:** portable classifications and repository identities.
2. **Device-local state:** workspace roots, actual bound paths, Git caches,
   selected account, last synchronization baseline, and local application state.
3. **Operation evidence:** plans, conflicts, preconditions, completed actions,
   quarantine receipts, and interrupted work.

A newer desired catalog does not prove the filesystem was updated. Local
bindings continue to describe the real path until a move succeeds. A downloaded
deletion leaves a local orphan binding until the user chooses keep/unlink or
quarantine on that device. See [data contracts](contracts/data.md).

## Storage boundaries

Use platform-appropriate configuration, data, and cache locations.
`doctor --json` exposes resolved directories; tests override data with isolated
temporary roots. Never assume that Unix dot-directories are correct on Windows
or macOS. A user's workspace is not initialized as a Git repository by Warigari.

The private sync transport uses an owned bare Git object cache in application
data, outside project scan roots; remote files are never checked out. Drafts,
bindings, and accepted baseline content are separate local metadata. Only the
`catalog.json` tree entry changes in a catalog commit; unrelated remote paths
and modes are preserved.

An offline workspace transfer wraps one standard catalog workspace in a
separately versioned document. Export keeps portable identities and paths.
Import previews collisions against the local catalog, then verifies the document
and snapshot digests under the writer lock before committing metadata. The
existing root-assignment and project-restore flows handle local placements.

Saved restore selections are device-local, versioned metadata files keyed by
workspace ID. They store repository IDs and last-reviewed relative paths.
Reads compare selected IDs with the current catalog and observe only those
checkout locations. A selection revision prevents overwriting another local
editor's changes. Selecting projects never starts Git or changes project files.

A locally approved restore group records the selection revision, plan ID, and
journal key in a separate versioned file. The existing Git and filesystem
journals and receipts determine whether work completed. Reopening progress
recovers evidence for published work. Running another plan still requires a
fresh review and explicit approval.

Versioned restore manifests associate a revision with a catalog path and
canonical remote. Revision clones check out and verify the requested commit in
the existing staging area before the no-replace publish step. Interrupted
publication rechecks the clone before accepting it. An alternate clone takes a
new sibling path and preserves the existing binding. Git-only `.repos` imports
preview catalog additions, reuse matching paths and identities, and pass their
versions to the same restore review. New GitLab mappings use deterministic
repository IDs and become discoverable only after the catalog commit.

Restore overviews project selection, manifest, and profile evidence onto
one placement model for the workbench and CLI. The previous-attempt state
comes from existing journals, approval records, and receipts. A new profile
approval checks for unresolved earlier work on the same placements. Reopening
the overview can reconcile already-published work through the existing
recovery path; it starts no clone or Git transport.

The credential vault stores a versioned AES-256-GCM document under its own
local lock and remote tree entry. Associated data binds the document to the
configured repository and branch. A separate random recovery code unlocks the
vault. Windows DPAPI, macOS Keychain, and Linux Secret Service can optionally
remember the key. GitHub CLI checks
the selected account and private repository. Upload uses the observed branch
head as a compare-and-swap precondition and writes only the encrypted file.

The dashboard vault endpoint requires the local session and CSRF token for
writes. It accepts credentials only in request bodies and returns entry names
and status. The endpoint and vault CLI call the same Go operations. An edit
from the dashboard checks the reviewed local vault revision before applying
changes. The CLI can read a named environment variable for a confirmed write.
A human can approve a local child process to receive one named credential
through its environment. The accepted encrypted baseline is stored by digest
alongside local vault metadata. Merge reviews expose only entry names and
change states. A merge binds the base and both vault revisions to the observed
branch head, requires explicit choices for overlapping changes, and applies
locally. Publishing a merge uses the existing upload confirmation.

Maintain durable baselines and journals. Acquire cross-process locks in a fixed
order (catalog, workspace IDs in sorted order, then repository IDs in sorted
order). Do not hold a global writer lock throughout unrelated network work;
prepare from a revision, acquire locks, recheck, then publish atomically. A
failed read or lock never enables writing a default empty state.

## Runtime and packaging

Development uses Go and Bun. End users do not compile Go or run Vite. The npm
launcher requires Node.js LTS (initial floor: Node.js 24); installing it using
Bun does not remove that launcher requirement. System Git is required for Git
operations, and `gh` is required for the first release's GitHub setup/API flows.
Direct release binaries provide an alternative without the Node launcher.

Publish amd64/arm64 packages for Windows, Linux, and macOS at exactly the root
package version. Resolve binaries from installed platform dependencies, never
through an unpinned first-run download. Missing optional platform packages yield
an actionable error. Keep signal forwarding, argument boundaries, stdout/stderr,
and exit status intact. Platform artifacts require native smoke tests; cross
compilation alone does not establish support.

## Local UI boundary

`wrgr ui` serves the embedded assets and application API on `127.0.0.1`. It
remembers the port for the local data profile, opens the default browser, and
prints the address and stop instructions. It remains a foreground process when
the browser tab closes. `--no-open` skips opening a browser tab.

Use a one-time browser bootstrap secret followed by an HttpOnly SameSite session
cookie and explicit CSRF protection. Validate Host and Origin, reject wildcard
CORS, keep tokens out of logged URLs, and authenticate event streams. The API
accepts entity IDs and validated operations, not an unrestricted filesystem or
shell endpoint. Detailed requests are in [HTTP contracts](contracts/http-api.md).

## Sources behind the stack decision

- [Go embed](https://pkg.go.dev/embed)
- [Go net/http](https://pkg.go.dev/net/http)
- [Svelte overview](https://svelte.dev/docs/svelte/overview)
- [Wails server mode](https://wails.io/guides/server-build/)
- [npm package metadata](https://docs.npmjs.com/cli/v11/configuring-npm/package-json/)

## Phase-3 storage implementation

`internal/domain` provides typed catalog/local data, strict parsing, canonical
bytes, and JSON Schema plus semantic validation. `internal/application` dispatches
validated requests from both adapters. `internal/adapters/storage` owns native
root evidence, an interprocess lock, immutable backups, atomic snapshot writes,
and publication/recovery intents. Its workspace transaction code accepts only
validated metadata actions; no project mutation or Git transport is present.
The single data-store lock covers these short local transactions; fine-grained
workspace/repository locks are added when file/network operations require them.
See the [phase record](phase-3.md) for evidence and platform limits.

The current snapshot records a content-addressed root for execution receipts.
The receipt index stores bounded nodes under `receipt-index/` and supports
direct request and plan lookup. A commit writes and verifies the new nodes
before publishing the snapshot through the existing write journal. Earlier
snapshots with inline receipts remain readable. The first state mutation
migrates those records and keeps the old snapshot intact.

Preserve `receipt-index/` alongside `state.json` and `backups/` when copying
the data directory. Backup snapshots reference immutable nodes in that
directory. Recovery keeps later request IDs as reverted so they cannot execute
again. Use a build that understands the receipt index when opening migrated data.

## Phase-4 discovery implementation

`internal/adapters/discovery` provides bounded rooted reads, native directory
identity shared with root validation, Git-style matching, and read-only Git config
classification. It executes no Git transport. `storage.Scan` scans outside the
metadata lock and checks revisions before persisting local evidence. Registration
uses the existing metadata planner/executor and revalidates selected physical
identities and ancestors under the lock. CLI, HTTP, and Svelte selection flows
all use this core. See the [phase record](phase-4.md) for guarantees and limits.

Restore review checks selected paths and prior placements first, then looks for
other checkouts within the same discovery limits. Every review rechecks directory
entries and ignore rules. The running process reuses only remote classification
for identical Git config bytes. Restore connections and cloning still use the
reviewed planner and its fresh filesystem checks.

## Phase-5 file execution

`fileops` owns rooted inspection, native directory identity, anchored parent
handles, and exclusive rename primitives. The shared storage executor derives
classification plans and persists immutable intent plus actual-path checkpoints
under the existing cross-process store lock. The CLI and Svelte management and
history panels call the same dispatcher; neither implements move policy.

Linux uses `renameat2(RENAME_NOREPLACE)`, macOS uses
`renameatx_np(RENAME_EXCL)`, and Windows uses a directory-handle-relative native
rename with replacement disabled. Cross-volume copying is not implemented.
Case-only moves stage beneath `.warigari/staging/<operation>/<entity>`;
quarantine lives beneath `.warigari/trash/<operation>/<entity>` in that workspace.
These reserved directories are excluded from discovery and future synchronization.

`repo.remove-checkout` moves a verified GitHub checkout to quarantine. Its
binding is cleared after the move and the catalog entry keeps the same identity.
Restoring the receipt can rebind the same entry if it still points to that
remote and has no replacement checkout. Restore keeps current catalog metadata.
Explicit permanent deletion stages the checkout under `.warigari/deleting`,
clears its binding, then deletes the staged tree. An interrupted purge can be
resumed against the same staged directory identity. Permanent deletion creates
no quarantine receipt and does not descend into links or mounted filesystems.

Desired catalog publication and actual file placement are separate checkpoints.
A read reconciles a pending step's physical outcome but does not execute new
moves. Explicit resume revalidates remaining work; cancellation preserves partial
application. Legacy bindings require explicit identity verification. The
[phase record](phase-5.md) documents execution order, fault tests, limits, and
native platform evidence still required before a release.

## Phase-6 Git and GitHub execution

`gitclient` owns bounded argument-array subprocesses, local status, conservative
pull/push policy, GitHub metadata whitelisting, and process cancellation. The
shared storage executor owns saved Git plans, durable per-item batches, native
binding checks, clone staging/publication, status caches, explicit retry, and
selected API-account metadata. CLI and Svelte adapters call the common dispatcher.

Git journals reserve overlapping identities/paths under the store lock, while a
per-operation process lock spans network work outside the global lock. Active or
interrupted work blocks folder/settings mutation. Independent Git work can still
run concurrently. A clone plan records any missing parent categories. After
staging Git work, the executor rechecks the parent path and stages the missing
suffix around the clone. It records native directory identities before a single
no-replace rename publishes them together. Reconciliation uses the recorded
identities to restore a lost metadata checkpoint.
Git work is never replayed automatically after process loss. See
[phase 6](phase-6.md) for evidence, resource bounds, and external-process limits.

### Shared restore profile transfers

An approved profile run can reuse temporary Git objects across missing
placements with the same source ID, origin, upstream route, and eligible
HTTPS authentication configuration. It clones the origin into a disposable
bare repository and fetches unique upstream pins together when needed. Each
placement uses its own no-hardlink local clone with the catalog origin restored.
The executor verifies the exact pin and uses the existing no-replace
publication and Git and profile journals. Completed checkouts have no object
alternates and can operate after scratch cleanup.

Scratch repositories belong to one worker and are removed on normal completion
or cancellation. A fresh approved run never reads a previous worker's
scratch directories. A process killed without cleanup can leave temporary
files for the operating system's temporary-directory cleanup. This
optimization covers Git objects. External checkout filters such as Git LFS
still run for each checkout as configured.

Local acceptance with Git 2.53 on Ubuntu (WSL) compared three placements
using the same 4 MiB fixture and two pinned commits. The ordinary path
made three remote clone requests, received 12,587,550 pack bytes, and took
1.773 s. Sharing made one remote clone request, received 4,195,850 pack bytes,
and took 1.465 s. Timing covers approval and execution on this machine.
The fixture used the local Git file transport to count Git pack payloads.
It exercised both paths without live GitHub or GitLab traffic.

## Phase-7 synchronization implementation

The shared domain layer owns field-level three-way merge by stable IDs and
validation of the resulting complete graph. Structural invalidity becomes an
explicit whole-catalog conflict. Storage captures a validated baseline and
remote evidence in typed `sync-plans/` and intent-before-effect journals in
`sync-operations/`. A private cache OS lock serializes transport; the metadata
writer lock is held only for local preparation, revalidation, and publication.
Active/interrupted sync evidence blocks conflicting file/settings/Git writes.

Bare Git plumbing reads ordinary validated catalog blobs and commits one tree
entry, without remote checkout or automatic line merge. Ordinary push uses the
captured parent; its SHA is journaled before push. Explicit recovery verifies
remote ancestry rather than replaying upload. Baseline contents, merged catalog,
local settings, and acceptance receipt share the existing snapshot WAL. Download
baselines the observed remote while retaining unpublished local deltas.

The local UI process checks the connected private branch at startup and every
five minutes. It skips fetching an already accepted head and uses the same
merge, revalidation, and journaled acceptance as manual download. Conflicts
remain available for manual review. The browser reads worker activity from an
authenticated loopback endpoint and refreshes the shared views after acceptance.

One scheduler runs background downloads and uploads for the active local data
profile. A scheduled check has priority when both transfers become due. The
scheduler re-reads the pending upload after a download can change its baseline.
Ordinary lock contention or a stale snapshot defers work for one minute without
shifting the periodic check. Interrupted transfers still require reviewing the
existing journal. A scheduler never replays a recorded push.

Automatic catalog upload is off by default. A separate device-local setting
records consent for the repository, branch, account, and transport. The local UI
worker waits for the same dirty catalog revision for one minute against an
accepted baseline. It reuses the sync compare, transport lease, remote
revalidation, non-force push, and operation journal. Admission rechecks consent
and the revision under the store lock. A catalog migration still needs its own
approved job. Automatic uploads contain ordinary catalog metadata, and a
conflict requires a reviewed comparison.

Downloaded workspace IDs may lack roots until `workspace.attach`. Acceptance
keeps actual bindings and turns removed ones into local orphans. Physical
application uses reviewed `category.place`/`repo.place` plans and selected phase-6
clones. `workspace.reconcile` reports intent versus actual placement, rather
than executing a hidden bulk move. Orphan actions use owned original metadata
and native identity; quarantine/restore reuse the existing file executor.
The browser and `sync placements` share a metadata index keyed by the local
snapshot digest. Pending items, recorded bindings, and root assignments have
separate counts. Searching and paging never require a full scan of workspace
folders. Choosing recorded placements verifies only the folders on that page.
The existing `sync status` command remains the exhaustive inspection.
See [phase 7](phase-7.md) for protocol details, resource limits, recovery, and
local evidence versus live/native checks still pending.

## Phase-8 browser workbench

Svelte presents shared Go views as a searchable category hierarchy, guided
onboarding/restoration, reviewed edits, Git selection/results, catalog sync,
recovery, and diagnostics. The UI rereads panels after executed mutation attempts.
The authenticated activity poll also compares opaque observations of device
metadata and operation journals, so a different tab or CLI process can trigger
the relevant reads. The observer shares samples across tabs and never scans
project folders. Quiet refresh preserves current forms, and manual refresh still
works. A connection interruption triggers a fresh read when the service returns.
The UI stores no domain catalog and starts no background Git or sync work.
Rootless shared workspaces require attachment before local management mounts.

The Projects table queries a snapshot-indexed Go tree. Search, sibling sorting,
folder expansion and page boundaries are calculated before producing rows.
The ordinary query checks native directory identities for up to 40 visible
rows and their distinct ancestors. Explicit attention filtering or placement
status sorting can check additional candidates when their live identity changes
the result. Git filters use the existing private status observations. Opening
an edit or clone form loads its category and repository choices on demand.
The original catalog listing commands still return the full workspace.

The activity observer separates catalog contents, local placements, Git status
cache publications, and operation journals. It reads a snapshot only when its
file stamp changes and never inspects project folders. Project rows refresh on
catalog or placement changes. A Git status publication can update the visible
status without refreshing the unfiltered tree. Journals refresh the relevant
history and restore progress.

Saylo loads the English base catalog and Korean translation from
`frontend/locales/`. Both are embedded with the UI. The Svelte store changes the
locale without remounting the workbench. Browser preferences stay on loopback.
Use `bun run check:ui` to check both catalogs and regenerate typed message keys.
The Vite build requires complete translations, and the Vite dev server can
refresh translation copy in mounted components. Go command IDs and response
fields keep their existing values.

Authenticated validated command responses clear the HTTP shell's short write
deadline to accommodate core-bounded Git operations; other request/session/time
limits and cancellation remain. The full browser journey uses actual embedded
assets/HTTP/core plus a build-tagged external-adapter fixture, never a production
remote override. See [phase 8](phase-8.md) and the [UI guide](ui-guide.md).

## Phase-9 process automation

A bounded CLI request adapter decodes the existing strict application request
and dispatches to the same Go services as HTTP. Wrapper confirmation is explicit
transport authorization, never a source of removal/merge/selection domain choices.
Native terminal detection prevents delegated login on piped input. Advertised
command policies/modes and output-schema references drive external clients.
The checked-in Node client only transports explicit requests and inspects outcomes;
it owns no domain state and performs no automatic retry. Process tests exercise
production CLI behavior and reuse the build-tagged external-adapter fixture for
private transport, without an HTTP/browser client. See [phase 9](phase-9.md).

## Phase-10 release path

Go checks bounded registry metadata and serves update status to CLI and local
HTTP. The launcher identifies and delegates to the current global package
manager. A temporary native helper holds OS leases and the state lock,
verifies readable schema, and stores a snapshot backup before replacement.
The manager installs an exact version with scripts disabled. The launcher checks
the new binary and its embedded UI before reporting success. Direct executable
ZIPs are generated locally with a checksum manifest. See [phase 10](phase-10.md).

## Repository host identity

`internal/adapters/gitremote` canonicalizes supported Git remote identities
and constructs clone URLs. Restore, clone, and transport checks share the
repository source resolver in the storage adapter. Catalog v1 retains its
device-only GitLab mapping in the private `git-remotes` directory. Catalog v2
records the origin as a shared source when registering a new GitLab clone.
A disagreement between a shared GitLab origin and an older device mapping
requires review. The resolver preserves a fork's separate origin and upstream.
GitLab discovery uses `glab` for paged API reads, while Git HTTPS and SSH
retain their own credentials and verification. A reviewed clone stores the
source and optional branch in its plan and verifies them before binding.

## Migration rehearsal

The rehearsal reads a catalog workspace or validates an existing bundle and
passes its placements to the same checkout and destination inspection as
restore reviews. An alternate root uses only that folder's own evidence.
Bundle import comparison, remote read probes, project tool declarations,
and vault availability reuse the existing ownership boundaries. Network
checks are explicitly requested after releasing the metadata lock. The
report returns to the regular import or restore approval flow before any
workspace or project state changes.

Checkout identity and remote matching share one observation path across
readiness, restore and profile review. Each checkout has its own Git status
deadline under the request context. Rehearsal reuses the binding observation
and verifies directory identity and Git evidence before reading status.
Remote progress cursors bind a route selection to the source snapshot, root
identity, and ordered routes. They carry no authorization. Only fresh probes
supply access results. The UI retains prior results for the current series.

## Operation history index

History queries reuse a versioned device-local index of validated journal
summaries. The index compares native file identity and change time, including
when a writer restores the ordinary modification time. It is rebuildable from
the three original journal directories. The CLI reads summary pages, and the
workbench loads original detail for the visible page and records needing
attention. Reconciliation and other recovery actions verify original journals.

## Work sessions

The activity dashboard reads binding-matched Git observations from the existing
project index. A handoff explicitly verifies the remote and checks local status
against the captured HEAD. Saving runs the checks again and binds the approval
digest to the pins, source branches and local snapshot.

A session uses the existing v2 restore profile history. Creation time and
branch labels live in a separate session-<digest>.json file keyed by profile
ID and revision. The profile commit makes the prepared local metadata visible.
The uploader adds the matching file to the same Git tree as the pins. Other
clients preserve unrelated tree entries. Readers validate the optional metadata
against the current revision using the accepted commit in the local sync cache.
Only the approved restore profile controls filesystem changes.

## Catalog check evidence in v1.34

The authenticated workbench requests expanded evidence on GET /api/v1/auto-sync
with the X-Warigari-Check-Details header set to 1. Each catalog record carries
a trigger (startup, interval, retry, manual or unknown) and, when known, a
connection digest. The digest uses the upload preference's destination identity
and excludes the accepted and remote revisions. The live response scopes
lastAttempt and lastSuccess to the current instance and destination. The latter
means current or applied. nextRegularAt and nextRetryAt are independent.
A historical interval without a trigger is ambiguous. The legacy source field
still reports interval for scheduled retries. The default response and the
closed ui.check-history v1 contract omit new evidence fields.

The sync review controller ties a preview to its request, route, selected
entities, connection and revisions. The server still revalidates approvals.
Importing .repos metadata refreshes the parent view before requesting pinned
checkout plans.

## Device placement policy in v1.36

The private, versioned `placement-policy.json` file is scoped to a device.
Each entry identifies a workspace and repository placement by stable IDs.
Catalog migration, upload, export and backup of shared definitions never read
the file. A policy change atomically replaces only this document and rotates
its revision. Missing policy means an empty set. Invalid, foreign or newer
documents block policy-dependent operations without being rewritten.

The default placement view prunes unbound ancestors only when all their
children are omitted. Existing bindings, empty folders and shared parents
remain visible. The unfiltered placement query preserves the v1 result shape.
Saved restore selections are projected through the current policy on read.
Approvals incorporate its revision, including an exclude/undo cycle. A pin
or explicit restore request for an excluded repository requires new review.

## Saved workspace updates in v1.37

The private `workspace-update-index.json` stores disposable per-workspace
candidate IDs. A successful checkpoint invalidates the process cache. The
next latest lookup rebuilds its hint under the store lock. For at least
128 entries on Linux and macOS, a directory-relative pass fingerprints
names, native file identities, sizes and change and modification times.
This remains linear in the number of journals. A match avoids sorting
and decoding other workspaces. An unreadable entry, directory replacement,
unsupported platform or missing evidence uses the original scan, ordered
by descending modification time and then descending plan ID. Unknown
index versions remain untouched. Every selected journal is read again.

`workspace.update-page` reads the latest or specified saved report. It
returns counts across all states and up to 12 matching rows in source
order. Supply the returned plan ID and revision to continue. A changed
revision resets the filter and page. The process retains one decoded
report without pending groups and verifies its source bytes on every
read. Reports with pending groups use the existing Git journal recovery
path. Only the full journal can authorize apply or retry. Live checks,
planning, apply and retries retain their full result contracts.

Starting in v1.38, `includeFlow: true` requests verification evidence from
the same journal used for the page. Project observations follow the
filter and page, while counts cover the run. The default response and
legacy journals omit `flow`. The projection copies observations before
merging recovered outcomes, so filtered reads cannot change cached data.
Only inspection of the current intent returns a resumable review token.
Unknown fields in saved update journals or automatic check history block
rewrites to protect data written by newer versions.

For local measurements set `WARIGARI_MEASURE_UPDATES=1` for the storage
tests and `WARIGARI_UPDATE_BASELINE` to a trusted v1.36 executable for
the saved update browser test. Both use five warmups and 30 samples.

## Workspace update continuation in v1.38

An update stores one current intent per workspace under the private
`workspace-intents` directory. The intent records the device, original target
IDs, placement fingerprints, network limit, application version and policy
and connection fingerprints. Catalog checks and installed application changes
can interrupt planning. The navigation link carries only the workspace ID.
Reopening a workspace inspects the intent without fetching or pulling.

A review digest binds the local version and UI instance, intent generation,
operation mode, current revisions and selected target IDs. Resume consumes
that generation under the store lock and plans only the intersection of
the saved selection and the currently eligible repositories. New projects
require a separate run. The resumed review keeps the original concurrency
limit. Application installation, catalog acceptance and fast-forward approval
remain independent. A fresh UI process must review an older UI plan again.
A CLI invocation still requires explicit apply and checks the saved version,
configuration, policy, branch, checkout and pinned upstream evidence.

The separate `workspace.update-flow` result distinguishes local observations,
successful fetches and failed checks. A saved plan retains its original
observations. Its recovery path merges finalized Git batches without replaying
them. The summary links retries by parent plan ID and omits checkout roots,
raw Git errors, remote URLs and credentials. A missing observation is unknown.
Version 1.37 journals without intent evidence remain readable through the
original report commands. Starting a separate update replaces the pending
selection for that workspace, but keeps prior plan journals.

## Local update scope in v1.39

`workspace.update-scope` is a read-only projection of the catalog, device
policy and current checkout evidence. Each registered repository contributes
to exactly one count. Only unbound placements can be excluded. An orphaned
binding, inaccessible root or failed identity check requires review. An
operation marker takes precedence over a special layout. The projection
uses local Git configuration, never fetches, and is not a selection or an
authorization token. Existing update journals and GIT_IN_PROGRESS remain
unchanged. Inspect the current scope separately from historical reports.

### Completed update projections (v1.40)

The single read cache indexes completed, group-free reports by row state
and observation ID. It computes coverage against the recorded target IDs
before compaction. Duplicate, missing and undated success observations
provide no positive evidence. Latest lookup still verifies directory
evidence or scans journals. Direct page reads size the bounded buffer
from the open file and recheck the digest every time. Only the read cache
merges final outcomes into its private decoded intent before publication.
A compact completed page skips selection diffs that would be discarded,
but reloads live runtime, connection and policy information. Pending groups,
approval, apply and retry do not use the completed projection.

## Reviewing changed updates in v1.41

The selection and checkout comparisons are shared by preview and apply.
Review diagnostics are opt-in. The checked time describes the local review,
independently of the remote fetch timestamp. Checkout inspection uses the
saved group IDs and reviewed tips. Execution retains the update lock, fresh
Git plan fingerprint comparison, Git admission checks and pinned-tip guard.

Replanning acquires the same plan lock as apply and reads the full journal.
Only a matching finalized Git batch can advance the checkpoint. Unknown
outcomes stop recovery. The next selection intersects unstarted ready rows,
original target IDs and current eligibility. A later group with an existing
journal blocks replanning. The old journal records retirement before the
replacement intent is written. A crash between writes leaves the old approval
unusable. Inspect History and start a separate review if no replacement was
saved. Only retired journals are written as version 2. Older strict readers
reject them rather than replaying them. Active and completed journals retain
the version 1 format.

## Restore review ownership in v1.42

The Sync view owns connection state, plan approval, focus restoration and
post-operation refresh. SavedProjects and its per-view controller own the
inventory, draft selection, save, overview and progress. A preview reuses
the SyncReview ticket and its workspace, revision and selection scope.
Changing workspaces or requesting a newer overview discards late replies,
even if the user returns to the same workspace. A selection notification
suspends approval until the saved revision has been read again. A repeated
notification for the same save preserves the overview. The Go executor
still verifies the selection revision, directory identity and plan.

RestorePlacementRow renders the Go next action, path, available Git evidence,
diagnostic and previous attempt for saved, pinned, profile and setup reviews.
The setup projection uses the existing selection or profile inspection.
It is excluded from persisted setup records and the approval digest. Reopening
recorded progress does not probe connected checkouts again just to fill a
display field. Previously recorded progress cannot prove a current HEAD.

### Grouping and comparing handoffs

GroupedHandoff orders verified pins by placement ID. Each batch ID identifies
its exact pins and branch labels. Matching current work sessions supply the
profile ID and revision on retries. Each save still needs an independent
review. There is no cross-batch transaction or new catalog format.

CompareSession uses local Git reads with lazy fetching and transports disabled.
It reuses profile placement inspection, checks the device policy and catalog
again, and scopes previous outcomes to the compared revision. An offline
snapshot carries comparison evidence only. Its revision check detects
inconsistent pins but does not authenticate its sender. It cannot supply
paths, install profiles, approve a job or change a checkout.

Setup stores profile revisions separately in a local `.json.revisions`
file under `setups`. The evidence is usable only with the corresponding
record digest, profile ID and revision. Missing or mismatched evidence
cannot establish a setup result. The version 1 setup record, progress
response and approval digest keep their original shapes.
