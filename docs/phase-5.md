# Phase 5: classification and recoverable file operations

Implemented on 2026-11-17. This record supersedes the phase-3/4 statements that
folder relocation and binding reconciliation are unavailable. Those records
remain historical evidence for their original phase boundaries.

## Delivered behavior

The shared Go executor now manages categories and existing repositories through
reviewable plans. CLI and bundled UI use the same validation, conflict choices,
file primitives, state checkpoints, and recovery journals. Category/repository
IDs survive rename and reparenting. A category move covers its descendants once.
Ordinary relocation preserves repository administration and uncommitted files.

Available operations:

- Category add, rename, move, combined edit, and subtree removal.
- Existing repository registration, rename, move, combined edit, explicit native
  identity binding, and removal. Registration does not clone or initialize Git.
- Desired/actual placement inspection with identity verification, unapplied
  placement, and orphan bindings.
- Explicit placement conflict resolution into a fresh plan: skip, choose another
  placement, or adopt an existing ordinary directory for a new category when
  that choice is offered. Existing repositories require explicit matching binding.
- Keep-files removal, recoverable quarantine, and receipt-bound subtree restore.
- Workspace removal preserving the workspace root and unbound root files.
- Operation inspection, explicit resume, and stopping without rollback.
- Explicit reconciliation of original bound directories after a workspace root
  has been moved externally. This changes root configuration only.

A preview never moves a project folder. Applying a blocked plan fails. Creating
an empty category uses a private staging directory before its final no-replace
placement. Case-only renames also use two journaled native moves through staging.
Classification cycles, occupied swaps, and automatic overwrite are rejected.

## Native identity and filesystem boundary

A binding optionally stores `directoryIdentity`, a digest of the native filesystem
identifier. Registration and explicit binding establish this evidence. Legacy
version-1 bindings without it remain readable but cannot authorize relocation;
rescan/register the explicit selection, or use `repo bind`, first. Matching only
a GitHub remote, display name, or relative path is insufficient.

Before moving a selected tree, inspect every contained directory with a
20,000-entry, 64-level, 30-second bound. This is independent of ordinary scan
exclusions: an unregistered repository inside a category still matters for safe
relocation and quarantine risk. Directory identity and relevant Git fingerprints
are checked again at apply/resume. Regular project-file bytes are not hashed or
modified, so ordinary uncommitted file edits do not invalidate placement plans.

Known Git locks/in-progress markers, linked or special Git administration,
worktrees/submodule administration/external object stores, nested volumes,
uninspectable structures, and nested reserved Warigari directories block moves.
Source and parent links are rejected. Child links are carried as opaque entries;
their targets are not traversed or rewritten. Moving a relative link can change
its interpretation; Warigari preserves its bytes and does not repair project links.

The final operation uses anchored source/destination parent handles and a native
exclusive rename: Linux `renameat2(RENAME_NOREPLACE)`, macOS
`renameatx_np(RENAME_EXCL)`, Windows a handle-relative native rename with replacement
disabled. Even an existing empty directory is preserved. Unsupported native
operations, sharing/permission failures, and cross-volume relocation fail; no
copy-and-delete or replacement fallback exists. Revalidation cannot provide a
universal lock against external processes or an atomic snapshot of a changing
tree. Hosted native Windows/macOS validation is still required.

`workspace set-root --reconcile-bindings` verifies the same recorded native
folders and repository identities at an already existing new root. It supports
an externally relocated original tree; it does not adopt unrelated new clones,
copy files, move the old root, or reconcile reserved interrupted staging paths.

## Removal and restoration

`keep-files` removes the selected catalog entries and local associations while
leaving folders untouched. Category removal includes its catalog descendants.
Non-interactive deletion requires an explicit `--keep-files` or `--quarantine`,
even with `--yes`. Interactive default is keep-files; no terminal prompt is added.

Quarantine moves selected bound top subtrees to
`.warigari/trash/<operation-id>/<entity-id>` beneath the original workspace.
The workspace root is never a move target. Removing a workspace does not collect
unbound files directly beneath its root. Files inside an explicitly selected
category travel with that subtree, including unregistered content.

Git status/upstream counts remain phase-6 work. Any repository found in a
quarantine subtree therefore has `status-unknown` risk and needs explicit
`acknowledgeRisk` / `--acknowledge-risk`. Generic confirmation cannot supply it.
Completed quarantine steps produce local receipts with original paths, native
identity evidence, acknowledged risks, and restore state. There is no automatic pruning or cross-device deletion.
The v1 list excludes purged copies. Use `trash inspect` for live directory
identity checks and terminal restoration or purge outcomes. Missing entries
are distinct from inaccessible or replaced entries. Recoverable identifies
the stored directory and does not guarantee an available restore destination.

As of v1.35, `trash purge` only prepares a review. Applying that saved plan
moves the selected copy into operation-owned staging and deletes it there.
Links, special files, unreadable content, unverified mount boundaries and
trees exceeding 20,000 entries block review. Hashed relative names, identities,
modes and file contents are compared before staging and before deletion.
An interrupted deletion may resume with a subset of those entries. New or
changed content blocks resumption. Do not modify the private staging area
during a deletion. The checkout path, catalog, backups and OS trash are
outside the purge target.

Restore accepts an operation/entity receipt, never an arbitrary reserved source.
It verifies recorded identities and restores to an absent original or explicitly
chosen relative destination under the workspace root or a registered category.
Catalog IDs and repository identity are retained. Missing parents must be restored
first or replaced by an explicit existing destination. A removed workspace shell
can be recreated at its original verified root. Occupied restoration destinations
remain untouched. Restore state is derived from completed journal steps.

## Durable execution and interrupted work

File plans retain typed observations and an immutable intended catalog/local
draft. Applying reconstructs them under the existing cross-process store lock,
compares observations/actions/target drafts, and rejects stale settings or disk
evidence. No caller-supplied replacement catalog is trusted.

Execution ordering:

1. Prepare core-owned reserved directories and, for new empty categories, an
   identity-bearing staged directory. Save a private file-operation intent with
   the base snapshot, immutable plan, request, native steps, and accepted state
   digests before project placement changes.
2. Publish the desired catalog and actual old/staged bindings. Desired placement
   can now be accepted while physical placement remains unapplied.
3. Persist each step's pending intent, recheck source/tree/parent evidence, perform
   its exclusive native rename, and save completion plus the observed binding.
4. Publish the final receipt and account for every public action before marking
   the operation succeeded. A case-only intermediate step is not public success.

A new directory's native identity is learned during execution. Consequently the
final observed local revision can differ from its preview target local revision;
the receipt reports the actual published revision. Catalog revisions still
identify the intended portable content, rather than proving placement occurred.

The existing snapshot publication WAL recovers before file journals. Reading
state or operation history reconciles only a pending step's observed native
outcome and may publish its actual binding; it never executes another rename.
An unpublished intent with no completed physical work does not accept the desired
catalog merely because it was read. Remaining work requires `operation resume`.
Ambiguous source/destination identities preserve evidence and block mutation for
manual inspection instead of guessing.

An interrupted operation blocks other mutations until resumed or stopped.
`operation cancel` stops future work without reversing completed moves or rolling
back the accepted catalog. Actual and desired locations stay visible. A stopped
case rename can be replanned using its journal-proven staging binding. If other
metadata changes invalidate the old operation, create a fresh placement plan;
do not bypass revisions to resume it. Failed partial execution returns its
operation ID and a non-success envelope/exit code.

Durable receipts prevent repeating a completed request or plan after a lost
reply. Preparing and applying are distinct requests. Unknown journal versions,
fields, malformed evidence, or unrecognized state changes block writes. Metadata
backup recovery refuses stale bound paths conflicting with recorded file history;
a metadata backup does not undo physical moves.

Reserved empty staging can remain if interrupted before the file intent is saved.
Such unowned leftovers are preserved, not automatically adopted or deleted.
There is no transaction across multiple folders and no universal power-loss
promise for every filesystem. There is no undo of unrelated external edits.

## CLI, UI, and automation

See the [CLI contract](contracts/cli.md#implemented-phase-5-local-management) for
exact commands and flags. Both aliases expose the same surface. `schema` and
`version` enumerate actual implemented capabilities. LLMs/scripts should list
stable IDs, plan explicitly, inspect conflicts, resolve only offered choices,
apply the resulting plan, and inspect durable operation evidence on interruption.
A supplied workspace must match an existing plan. No raw shell or Git argument
execution is exposed.

The UI adds category/repository management beneath the selected workspace,
actual/desired placement and verification status, review/apply, explicit conflict
choices, deletion policy and risk acknowledgment, global operation history,
resume/stop controls, and receipt-bound restore preview/apply. Refresh placement
and history after commands from another client; this phase has no live event
stream or complete phase-8 navigation/tree experience.

New schemas cover private file-operation evidence, catalog views, operation
views/lists, and trash lists. Optional native binding evidence and operation
receipts preserve compatibility within schema version 1. Runtime guards exceed
structural schema checks; schema examples are not executable authority.

## Verification

Verified locally on Linux amd64, using only disposable workspace/data fixtures:

| Check                   | Result                                                        |
| ----------------------- | ------------------------------------------------------------- |
| `bun run check`         | Contracts, Svelte/TypeScript, and Go vet passed               |
| `bun run test`          | 102 JavaScript tests and all Go packages passed               |
| Shared contract corpus  | 80 cases passed in Go and the development checker             |
| `go test -race ./...`   | All packages passed with race detection                       |
| `bun run build:all`     | Six OS/CPU targets built                                      |
| `bun run test:e2e`      | Five Chromium tests passed; desktop/mobile evidence inspected |
| `bun run pack:local`    | Seven local tarballs with licenses/notices generated          |
| `bun run test:packages` | npm, pnpm, Bun isolated installations and both aliases passed |

Filesystem tests cover existing empty/occupied destinations, destination races,
subtree binding updates, stable IDs, cycles, case-only staging, known Git locks,
parent-link replacement, preserved local content, explicit adoption, keep-files,
quarantine risk/restore, workspace root preservation, stopped staging replanning,
root reconciliation with identity mismatch, stale metadata backups, unknown file
journals, and request replay across an interrupted operation. A Linux second-volume
fixture confirms native rename failure preserves the source and creates no copy.

Fault injection exercises intent publication, before rename, after rename, and
after binding checkpoint. Tests reload and explicitly resume, then replay the
plan without repeating its physical move. CLI/HTTP integration validates actual
schemas and public action completion. Browser integration covers previews,
rename, occupied conflict resolution, keep-files removal, explicit adoption,
quarantine and restore, mobile width, and browser errors.

Cross-builds are not native test results. Windows/macOS filesystem, junction,
sharing/permission behavior, and browser/package tests await hosted CI. Windows
symlink tests do not assume elevated privileges. Node.js 24 is configured in CI;
local verification used the installed newer Node runtime. Nothing was published,
no GitHub repository was created, and no remote push was performed.

## Next phase

Phase 6 adds GitHub authentication/setup and real repository work: clone, fetch,
fast-forward-only pull, ordinary push, upstream counts, bounded batches, and
per-item outcomes. Catalog upload/download and second-device restoration remain
phase 7. Upgrade notifications and `wrgr upgrade` remain phase 10.
