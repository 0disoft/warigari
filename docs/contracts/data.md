# Data contracts, version 1

Schemas use JSON Schema 2020-12 and repository-local `$id` URNs. They are not
network resources. [Schemas](../../contracts/schemas/common.schema.json) and
the shared corpus are executable specifications. Validate structure first,
then semantic invariants. Schema-valid does not mean safe to apply to a disk.

## Identity and versioning

IDs use a type prefix plus lowercase UUIDv4: `ws_`, `cat_`, `repo_`, `device_`,
`plan_`, `op_`, `conflict_`, or `req_`. IDs do not change on rename/move. Reject
duplicate IDs, broken references, cycles, and ambiguous sibling placement.

Each document has `format` and `schemaVersion`. CLI/API envelopes have their own
`apiVersion`; package versions are independent. Schema version 1 rejects unknown
fields. Unsupported versions and unknown fields block writes. Do not downgrade,
strip fields, or normalize invalid data into an empty document. Migrations
require an explicit implementation, backup, and round-trip preservation tests.

Hash revisions are `sha256:<64 lowercase hex>`. Git commit references use
`git:<40 or 64 lowercase hex>` and can be null for an uninitialized baseline.
Content revisions cover canonical bytes; they are not wall-clock timestamps.
For a local-state document, exclude the `stateRevision` member from its own hash
input to avoid a self-referential digest. Plan revision fields refer to separately
stored, validated drafts, not arbitrary caller-supplied replacement JSON.
Canonical catalog serialization sorts workspaces/categories/repositories by ID,
uses schema-defined property order, two-space JSON indentation, UTF-8 without
BOM, LF, and a final newline. Ignore-pattern order is meaningful and preserved.
These canonical bytes are implemented in Go and locked with phase-3 golden tests.

Phase 3 implements bounded strict JSON parsing, duplicate-member rejection, and
regular-file reads before schema validation; see the [phase record](../phase-3.md).

## Shared catalog

[catalog.schema.json](../../contracts/schemas/catalog.schema.json) owns:

- Workspace ID and name. No device is marked "the default" in shared data.
- Categories: ID, parent category ID or null, and portable directory name.
- Repositories: ID, category ID or null, directory name, and GitHub identity or
  null for local-only repositories.
- Optional repository tags and a one-line description. Tags have up to 12
  distinct, case-sensitive labels of up to 32 characters each. Descriptions
  have up to 160 characters. Empty metadata is omitted from canonical output.
- Workspace scan exclusions/overrides, with ordered Git-style ignore patterns.

Older version-1 catalogs without repository metadata keep their canonical bytes.
Update clients on all devices before uploading tags or descriptions. Clients
released before these fields were added reject catalogs containing them. Three-way
merge compares the description and the tag list as separate fields. Tags are
sorted before comparison, and concurrent edits to the same field require a choice.

Repository GitHub identity is `{host: "github.com", owner, name}`. Host is fixed
for the first release. No credentials, clone protocol, host aliases, full local
paths, branches, statuses, or commands are shared. Multiple clones of the same
remote are legal if they have distinct IDs and placements. A matching remote
does not authorize automatic adoption of an existing directory.

Paths are derived from category ancestry and repository directory names. A
workspace can have repositories directly at its root. Category and repository
names share one sibling namespace. Empty catalogs are valid before onboarding;
first-use setup creates one default workspace through the normal mutation path.

An existing directory incompatible with portable naming is a discovery candidate
with a diagnostic, not an invalid catalog entry silently repaired on read.

## Device-local state

[local-state.schema.json](../../contracts/schemas/local-state.schema.json) owns:

- Device identity, active workspace, and a local content revision.
- Per-workspace absolute root and selected GitHub account/protocol.
- Relative actual bindings for category/repository IDs, including orphans.
- Last accepted shared catalog content revision and last remote Git revision.
- Unapplied target catalog revision and item-level diagnostics.
- Sync repository identity and selected branch.

The schema recognizes POSIX, drive-rooted Windows, and UNC absolute root shapes.
The native runtime canonicalizes roots, establishes directory identity, and
rejects overlapping configured roots. Phase 5 verifies binding identity before relocation. Relative bindings can
represent pre-existing non-portable names, but cannot contain traversal or
escape the root. Portable catalog names have stricter rules than existing local
bindings.

Bindings preserve actual locations until operations succeed. If an ID is removed
remotely, mark its local binding `orphaned` rather than requiring a now-missing
catalog reference. It remains locally actionable until explicitly retained and
unlinked or quarantined. Local removal policy is not a shared tombstone action.

Cached Git status, execution journals, and quarantine receipts are local. Their
runtime persistence is separate from the durable configuration snapshot; they
must follow the API status/operation contracts and never enter the shared
catalog. `stateRevision` changes on binding/configuration writes, not on every
status cache refresh, so ordinary status reads do not invalidate all plans.

## Semantic checks beyond JSON Schema

1. Unique typed IDs across the document and valid same-workspace references.
2. Acyclic category trees.
3. Portable component validation and category/repository sibling collision checks.
4. Valid active workspace and unique local root/binding selections.
5. Relative local paths without traversal; no overlap or path escape on disk.
6. Non-orphan bindings refer to the selected catalog entity when paired with a
   catalog; orphan IDs need not still exist remotely.
7. Complete merged catalogs are validated after 3-way comparison, including
   cross-entity constraints that individually valid edits can violate.

The development checker implements portable graph/name/reference rules and
lexical path checks. It deliberately does not claim native volume equivalence,
file identity, ancestor-link checks, or real path canonicalization. The Go core
must pass the same corpus and add native filesystem tests in phases 3–5.

## Implemented phase-2 result payloads

The `version`, `doctor`, `ui-ready`, and `local-session` schemas define the
implemented payload shapes. Commands with a typed result expose its URN through
`resultDataSchema` in the command catalog. Version/schema discovery also returns
`implementedCommands`, so a documented future command cannot be mistaken for an
implemented capability. The native runtime tests validate its actual output
against these payload schemas, as well as the shared envelope.

## Implemented phase-3 persistence

[snapshot.schema.json](../../contracts/schemas/snapshot.schema.json) publishes a
catalog/local-state pair and workspace transaction receipts as one private atomic
unit. [workspace-plan.schema.json](../../contracts/schemas/workspace-plan.schema.json)
stores validated staged drafts separately. Device seed, pending publication, and
recovery intent schemas describe private coordination data. None enter the future
shared GitHub catalog. Snapshot validation also checks paired references and the
local-state checksum; structural schema examples alone do not authorize execution.

[workspace-list.schema.json](../../contracts/schemas/workspace-list.schema.json)
defines the implemented listing, including nullable revisions/device identity
before onboarding, active selection, configured roots, counts, and unapplied state.
It does not imply a directory was scanned or a repository's Git status was read.
See the [phase record](../phase-3.md) for byte limits and commit/recovery behavior.

## Implemented phase-4 discovery snapshots

[scan.schema.json](../../contracts/schemas/scan.schema.json) describes private
saved discoveries: typed scan/candidate IDs, workspace/device and base revisions,
source evidence, policy, resource limits, completeness, candidates, and diagnostics.
Candidate paths can represent names that fail portable policy; such entries are
visible and cannot be registered. Proposed entity IDs are distinct from existing
verified bindings. Scan snapshots never enter the future shared sync repository.

Registration extends metadata plans/receipts with `scan.register`, publishes
selected category/repository entries and actual bindings atomically, and rechecks
source identity before commit. The returned `resultingPaths` is the resulting
workspace binding list, including previously registered entries. It is not an
implicit selection of every path. See [phase 4](../phase-4.md).

## Implemented phase-5 bindings and operation views

Bindings may contain `directoryIdentity`, a SHA-256 digest of native directory
identity. Phase-5 registration, creation, explicit repository binding, and restore
populate it. Older version-1 bindings without this optional field remain readable
but cannot authorize physical moves until explicitly verified again. Matching a
remote or a relative name alone never establishes local identity.

The catalog-view schema includes desired/actual relative paths, current identity
verification, unapplied placement, and orphan bindings. Content revisions remain
separate from physical evidence. A new category's directory identity is learned
at execution, so its receipt's local revision can differ from the staged preview.

`file-operation.schema.json` defines private durable coordination around the
public operation schema. The runtime additionally validates immutable plan/base
checksums, request/operation/device/workspace associations, step ordering, path
boundaries, and public action accounting. Structural examples are not executable
authority. Output schemas `operation-view`, `operation-list`, and `trash-list`
describe inspection responses. Snapshots retain optional operation IDs and a
project-file-change flag in durable request receipts. Private journals, native
identities, quarantine receipts, roots, and bindings never enter the shared
catalog or future sync repository.

## Implemented phase-6 private Git state

`git-plan` binds a public plan to typed Git arguments, root/native identity,
captured repository targets/status, and a validated draft. `git-batch` adds a
durable execution/request/device identity, captured selection, item states,
observations, clone-stage evidence, and cancellation. Runtime checks also bind
targets/actions/placements/native bindings back to the draft and rederive plans
from current state before execution. Structural examples are not executable plans.

`git-cache` stores a status observation with native source identity separately
from setting revisions. Git-status version 1 gains optional worktree/HEAD,
observation timestamp, remote name, and merge-ref fields; old examples remain
readable. Unknown counts remain null. File and Git operation views are a tagged
shape union; operation-list includes a separate optional `gitOperations` array.

`github-profile` records only the explicitly selected login. `github-write`
records request/account/owner/name/private result and pending/succeeded state to
prevent blindly repeating repository creation. No credentials, raw remote URLs,
or subprocess transcripts are stored. These documents, caches, stages, roots,
and bindings are local and never enter the shared catalog or future sync checkout.

## Implemented phase-7 private synchronization state

Shared catalog schema remains version 1. The private
[snapshot schema](../../contracts/schemas/snapshot.schema.json) adds optional
`syncBase`, containing the validated last accepted remote catalog. Runtime
validation requires its canonical hash to match local sync
`acceptedCatalogRevision`. An accepted pointer with missing contents blocks
writes. Upload baselines the confirmed merged catalog; download baselines the
observed remote, preserving unpublished local differences. Existing local-only
snapshots without a sync connection need no baseline. Global sync receipts omit
`workspaceId`; ordinary workspace receipts retain that required association.

[sync-plan.schema.json](../../contracts/schemas/sync-plan.schema.json) defines
private `warigari.sync-plan` version 1: ID/device, command/arguments/request digest,
base initialization and snapshot, selected configuration, remote head/catalog
presence/content, target catalog, explicit decisions, and conflicts. The complete
draft is rederived from captured baseline/local/remote data. Conflict IDs bind
their values and accept only explicit local/remote decisions. Plan state is
ready, blocked, or cancelled; execution history is separate.

[sync-operation.schema.json](../../contracts/schemas/sync-operation.schema.json)
defines private `warigari.sync-operation` version 1 with the immutable typed plan,
request/digest, state, recorded raw commit SHA, start/finish, cancellation,
`metadataAccepted`, and sanitized diagnostic. Internal remote-head/commit fields
are raw Git object IDs; local sync's published `remoteRevision` retains the
existing `git:` prefix. Succeeded transfer requires acceptance evidence.
Unknown schemas/fields and mismatched plan derivation block writes.

Plans live in `sync-plans/`, journals in `sync-operations/`, and the owned bare
cache plus staged catalog blobs in `sync-cache/`. These are private local state,
not uploaded catalog files. No automatic pruning is implemented. Accepted roots
and actual bindings remain device-local. Removed IDs retain orphan bindings;
optional file-draft `orphanSource` preserves owned original workspace metadata
for explicit quarantine/restoration without guessing identities.

## Phase-9 automation payload schemas

`mutation-result` describes local receipt/change evidence and the execution
unions used by plan application. `plan-preview` describes public workspace/file,
Git, catalog, and private-creation previews, including list references.
`git-status-list` describes core repository observations/totals; `sync-status`
describes connection, rootless workspaces, pending placement, and orphans.
These reference existing domain schemas rather than treating private drafts as
public preview wrappers. Mode-specific command metadata points to the applicable
output type. The result envelope also accepts typed durable partial Git batches
and partial-file evidence while retaining legacy top-level batch examples.
See [phase 9](../phase-9.md) for coverage and unadvertised metadata boundaries.
