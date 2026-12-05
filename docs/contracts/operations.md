# Plans, conflicts, and operation evidence

## Plan lifecycle

Mutations are planned by common application services, whether requested from
CLI or UI. Plans are local documents, never instructions imported from GitHub.
The [plan schema](../../contracts/schemas/plan.schema.json) defines a versioned
snapshot with a plan ID, workspace, creation time, state, catalog/local revisions,
target catalog/local draft revisions, typed actions, preconditions, conflicts, and explicit
removal intent. Plan generation may write local plan metadata but does not
change the catalog or discovered project files. `--dry-run` does not even store
a plan; `--plan` stores one for later review/apply.

Plan states: `ready`, `blocked`, `applied`, `partially-applied`, `failed`,
`cancelled`, `interrupted`. A blocked plan cannot be applied. A resolution
produces a fresh plan/revision, not an in-place bypass. An applied plan cannot
be replayed to perform the operation again; return its recorded outcome.

Before applying: acquire locks, verify the current revisions and every relevant
file identity/destination condition, and compare with the stored plan. Return
`PLAN_STALE` when observations changed. A timestamp or user confirmation alone
cannot establish freshness. Authentication/permissions are checked at execution
time, not cached as proof in a plan.

## Actions

Actions have stable IDs within the plan and a closed vocabulary:

- `catalog-write`: publish the validated target catalog draft by revision.
- `local-state-write`: publish a validated device-local draft by its target
  revision; covers root/account/selection changes without placing an arbitrary
  absolute path in a filesystem action.
- `mkdir`: create one missing ordinary category path.
- `move`: relocate a bound ordinary category/repository, no clobber.
- `bind` / `unbind`: update an explicit local identity association.
- `quarantine`: move an explicitly selected local subtree to recoverable storage.
- `purge`: permanently delete a verified local checkout after moving it to the
  operation's own staging directory. This leaves the repository catalog entry.
- `restore`: restore an entity from its bound quarantine receipt to an absent
  destination; the caller cannot supply an arbitrary quarantine source.
- `clone`: clone a selected GitHub repository to an absent relative path.
- `git-fetch` / `git-pull` / `git-push`: perform the closed Git operation.
- `sync-upload` / `sync-download`: apply the selected catalog transport operation.

No action contains a shell command, raw Git arguments, credentials, an arbitrary
absolute path, or an executable callback. Paths resolve inside the bound
workspace; quarantine and deletion staging use core-generated reserved paths. A move
action for a category may cover descendants; do not independently move the same
subtree twice. Staging/cyclic/case-only moves require internal journal steps
with no-overwrite checks, not undocumented user actions.

Preconditions are typed observations (`source-identity`, `destination-absent`,
`binding-revision`, `git-head`, `remote-head`) and opaque non-secret evidence
digests. They are rechecked, never interpreted as arbitrary code. Plans bind to
`deviceId`; a plan from another device cannot be applied.

Removal intent can be `keep-files`, `quarantine`, or `permanent-delete`.
`permanent-delete` applies only to local checkout removal. Risky or unknown
repository state requires explicit `acknowledgeRisk: true` on the plan.
Force push, overwrite, reset, clean, automatic stash, and automatic merge or
rebase are outside these plans.

## Conflicts

Each conflict has an ID, stable code, affected entity IDs, redacted contextual
paths, and allowed choices. Initial codes cover occupied destinations, ambiguous
existing repositories, concurrent catalog edits, delete-vs-modify, incompatible
names, missing sources, unsupported Git structures, and changed observations.

Choices can be `skip`, `keep-local`, `use-remote`, `bind-existing`, or
`choose-placement`, only where applicable. `bind-existing` needs explicit path
selection and identity inspection. Placement resolution must be revalidated
against the full catalog and real filesystem. No choice is named "overwrite".

## Execution and results

The [result envelope](../../contracts/schemas/result.schema.json) carries a
single command result and optional per-item results. Operation state is one of
`succeeded`, `partially-succeeded`, `failed`, `cancelled`, or `interrupted`.
Mixed success/failure cannot return overall success. Skipped items are explicit.
Cancellation does not retroactively undo completed network or file work.

The journal records per-action intent and durable evidence before final
publication. Store actual successful paths immediately and reconcile an
interrupted action from disk before continuing. A catalog can be accepted while
some physical work remains unapplied. Do not roll back unrelated successful
Git pushes or assume multi-path atomicity.

[operation.schema.json](../../contracts/schemas/operation.schema.json) fixes
the durable operation snapshot and ordered action evidence. Sequence numbers
strictly increase; observation/completion times cannot move backward. Failed
entries need an error; successful terminal operations cannot hide unfinished
recorded actions. The executor must additionally check the journal against its
immutable plan and cannot omit planned work to manufacture success.

[quarantine-receipt.schema.json](../../contracts/schemas/quarantine-receipt.schema.json)
binds recoverable removal to a device, workspace, operation, entity, original
relative path, time, risk acknowledgment, and restore state. The quarantine
location is derived by the core from the IDs, not accepted as a caller-provided
absolute path.

## Deterministic phase-1 scenarios

The contract corpus demonstrates different device roots, a pending relocated
binding, an orphan after remote removal, a ready move plan, a blocked destination,
a partial batch, schema rejection, and graph/path semantic rejection. Later
integration tests must exercise the physical operations, journal transitions,
race checks, Git transport, and interrupted recovery described here.

## Implemented phase-3 metadata executor

Workspace plans stage catalog/local-setting publication only. The executor checks
the paired draft, device/workspace IDs, base and target content revisions, exact
metadata action list, and native root identity. It reconstructs the target from
typed arguments and never trusts an edited replacement draft. Stale, cancelled,
or modified plans cannot publish. Durable workspace receipts handle lost replies
and repeated plan application. The separate snapshot publication/recovery intents
are implemented. Phase 5 adds the file executor described below; Phase 6 adds Git action
execution. See [phase 3](../phase-3.md) for the actual commit point
and explicit raw-byte recovery protocol.

Phase 4 extends this same metadata executor with `scan.register`. A saved scan is
local source evidence, not an arbitrary replacement catalog. Registration derives
selected entries and required parents, checks current bindings/remote identity,
and revalidates the source and root-policy fingerprints before publishing.
See [phase 4](../phase-4.md) for selection, repeated scans, and incomplete results.

## Implemented phase-5 file executor

The private workspace-plan wrapper adds typed file observations, native directory
identities, parent guards, and internal staging steps. Applying reconstructs the
plan from typed arguments under the existing store lock. Edited drafts, stale
revisions, changed directory/Git evidence, or occupied targets block application.
Public actions describe catalog intent first, physical work and bindings next,
and final local publication last. Internal two-step case renames remain one
public move action.

Before project placement changes, save a private `file-operation` intent with the
immutable plan, base snapshot, explicit request, pending step, and accepted
checkpoint byte digests. Accept the desired catalog before executing folder
moves; each completed native step then checkpoints the actual binding. New empty
categories are created in reserved staging so their native identity can be
recorded before final placement. Its observed local revision can differ from the
preview's target local revision: runtime directory identity is not known at
preview time. The final receipt reports the actual published revision.

Read-time reconciliation infers only a journaled pending step from native source
and destination identities. It never moves the next folder automatically. If no
catalog checkpoint or physical step was published, reading an interrupted intent
does not accept its desired catalog. `operation resume` explicitly revalidates
remaining steps. `operation cancel` stops further work without rollback; the
catalog, verified actual locations, and unapplied items remain inspectable. A
cancelled case rename can be replanned from its journal-owned reserved stage.
Unknown or ambiguous evidence blocks mutation and is preserved for inspection.

An active/interrupted operation blocks other state-changing work until resumed
or stopped. Request receipts prevent duplicate application. Replaying a completed
plan under a new request cannot write an alias receipt across an active operation.
Metadata backup recovery cannot restore stale binding locations that contradict
recorded physical file history. A backup is not a filesystem rollback.

Quarantine receipts are derived from completed journal steps. Only recorded top
subtrees can be restored; callers cannot name arbitrary reserved sources. Native
identity and repository identity must still match. Restoration can restore a
removed workspace shell at its original verified root. Missing category parents
must be restored first or replaced by an explicit destination under an existing
registered category/root. No automatic pruning or permanent deletion is provided.

See [phase 5](../phase-5.md) for limits and tested interruption boundaries. Native
no-replace is required; unsupported filesystems and cross-volume moves fail
without a copy/delete fallback. These journals do not claim a transaction across
multiple directories or universal power-loss durability on every filesystem.

## Implemented phase-6 Git work

Git uses a separate typed `git-plan`/`git-batch` journal, sharing the public plan
and command schemas. A selected batch can record item-level preflight failures
while independent items execute. Explicit upstream observations, stable IDs,
root/native identity, and captured actions are revalidated. Overlapping repository
mutations reserve identities/paths; network work releases the global metadata
lock while holding a per-operation process lock. Settings/folder changes wait
until active/interrupted work is resolved.

Clone stages privately and publishes through native exclusive rename plus an
actual binding checkpoint. Read-time operation inspection can recover a completed
placement; it never replays Git transport. Other interrupted network effects
require inspection, explicit stop, and a fresh selective retry plan. Cancellation
preserves completed work. Exactly-once remote effects across a lost process are
not promised. Private GitHub creation has its own pre-call request intent and
refuses to replay an uncertain outcome. See [phase 6](../phase-6.md).

## Implemented phase-7 catalog transfers and restoration

Sync uses typed private plans and operation journals rather than putting Git
commands in caller-supplied actions. Prepare captures baseline/local/remote
contents and exact head; resolve records stable-ID field choices and validates
the full graph. Apply rechecks local revisions and remote evidence. Upload
records the commit before ordinary explicit-branch push; a rejected race leaves
local accepted state unchanged. Baseline, catalog, settings, and receipt publish
atomically through the metadata WAL after confirmed remote acceptance.

The cache OS lock serializes transport while the metadata lock is released for
network work. Active/interrupted transfer evidence guards settings/file/Git
mutations. Resume checks a recorded commit's remote ancestry without re-pushing;
metadata-WAL receipts can complete acceptance bookkeeping without network replay.
Cancellation remains requested while a live worker owns the cache. Acceptance
checks the flag again under lock. Remote effects are not rolled back; uncertain
evidence may need an explicit stop after the worker exits and a new comparison.

Acceptance changes desired catalog intent, not actual folders. `workspace.attach`
adds a local root for an accepted ID. `workspace.reconcile` is read-only.
`category.place` and `repo.place` reuse the native no-clobber journal, identity and
revision checks, parent-first requirements, partial checkpoints, and explicit
placement conflict decisions. Missing repository clones use phase-6 selective
batches and per-item retry. These are separate reviewed plans, with no automatic
all-folder reconciliation during download.

Remote deletions preserve local bindings as orphans. `orphan.remove` explicitly
unlinks or quarantines a selected orphan subtree with captured original metadata
from owned history. It cannot remove a still-shared or non-orphan binding.
Removing the last orphan association of a deleted shared workspace preserves
root/files and updates the local default safely. Quarantine restoration can
recreate its original workspace shell and catalog subtree through a new guarded
plan. See [phase 7](../phase-7.md) for recovery and tested boundaries.
## Reading operation history

Use `warigari operation history --json` or the `operation.history` command over
the local HTTP API or structured CLI request. Results have up to 20 summaries
from the file, Git, and catalog journals in one page, including work still in
progress. Each summary gives the recorded operation ID, kind, command, state,
and available follow-up command names. Use `--operation ID` for an exact
lookup or `--cursor CURSOR` with a returned `next` or `previous` value. The date
filters `--from` and `--until` take RFC 3339 timestamps, with an inclusive
start and exclusive end.

Follow-up commands still require their usual selection, planning, and
revalidation. Use `operation show` for full details and repository IDs when
planning a Git retry. Existing `operation list` and `operation show` results
retain their original shapes.
