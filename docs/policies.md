# Operational policies

These policies are accepted implementation targets. Filesystem-dependent and
network guarantees require the later phase tests; phase-1 schemas alone do not
establish them.

## Authentication and onboarding

Use Git's configured credential helpers or SSH agent for transport. Use `gh`
for GitHub login, account diagnostics, repository listing, visibility checks,
and creation. Warigari owns no token vault. `auth login` delegates to a user-
visible gh browser flow; non-interactive commands return `AUTH_REQUIRED`.

Record the selected GitHub host/account in device state and detect account
changes. GitHub CLI may fall back from the OS credential store to a file;
diagnostics must report this distinction without reading or printing tokens.
Do not silently reconfigure global Git authentication. GitHub selection must
verify repository privacy and access; creation explicitly requests private
visibility. Preserve existing content and refuse an incompatible occupied
`catalog.json`. Missing API permissions and unavailable credentials are errors,
not evidence that a repository does not exist.

Initial full GitHub setup requires `git` and `gh`. Credentials and host-specific
SSH aliases are local; catalog GitHub identities contain only host/owner/name.
Existing Git transport preferences stay local. Unsupported remote providers are
reported by discovery rather than silently converted to GitHub.

## Discovery

Scanning produces candidates and diagnostics, not mutations to discovered
folders. An explicit selected registration plan changes the catalog and local
bindings. Repeated scans compare canonical local roots and bindings before
creating IDs; they never infer identity solely from a remote URL.

At each directory, detect a repository root using Git-aware checks (including a
`.git` file). Stop traversal at a discovered repository. Never mistake every
subdirectory inside a repository for a new repository because Git searches
parents. If the workspace root itself is a repository, report
`SCAN_ROOT_IS_REPOSITORY` and request a parent or a different scan root; do not
silently descend through its Git boundary.

Default excluded directory names, case-insensitively:

```text
.git node_modules vendor .venv venv __pycache__ .cache .svelte-kit
.next .nuxt dist build target .warigari
```

Show exclusions and permit explicit user overrides except for Warigari internal
state and Git administrative data. Include empty ordinary directories. Do not
exclude all hidden directories automatically. Workspace-root `.warigariignore`
uses Git-style patterns; CLI excludes are local additions. `.gitignore` is not
implicitly the classification scanner's ignore list. Negating an exclusion
requires that parent directories remain traversable. Scan policy precedence:
mandatory internal exclusions, explicit CLI overrides, `.warigariignore`, then
defaults. Persist shared default overrides and patterns in the catalog so a new
device can explain the same policy. Do not upload unrelated root files merely
to synchronize ignore settings.

Do not follow symlinks or Windows junctions. Detect permission failures, invalid
Git metadata, unsupported remotes, and path incompatibilities, retaining other
discoveries with an explicit incomplete result. Support cancellation and bounded
work; runtime resource limits are implemented in phase 4 and reported by
`doctor`; see the [phase record](phase-4.md) for exact bounds and validation. Local-only Git repositories can be registered but are not clonable.
Linked worktrees, submodule internals, and bare repositories are discoverable
diagnostics, not automatic move/delete/recreate targets in the first release.

## Portable names and placement

Store category parent relationships and one directory name per entity. Derive
paths rather than maintaining a second mutable full-path field. A repository
may be directly under the workspace root (`categoryId: null`). Categories and
repositories share the same sibling filesystem namespace.

Portable components are nonempty, at most 255 UTF-8 bytes and 255 UTF-16 code
units, NFC-normalized, and exclude `/`, `\\`, `:`, `<`, `>`, `"`, `|`, `?`, `*`,
control characters, `.`/`..`, and trailing spaces/dots. Reject Windows device
names (including device names with an extension), `.git`, and `.warigari`.
Unicode letters and interior spaces are valid. Global IDs are immutable
prefixed UUIDv4 strings; display names are never identity keys.

Reject same-sibling collisions using NFC-normalized Unicode default case folding
in the native runtime. The contract corpus includes non-ASCII collision cases.
Actual destination filesystem checks remain mandatory, since portable checks
cannot model every volume's name equivalence or path limit. Existing names that
fail policy are shown as candidates requiring an explicit rename; discovery
never silently normalizes or renames them. Case-only moves use a journaled
temporary staging name and the same no-overwrite checks.

Local roots are absolute and canonicalized for the current device. Shared paths
and plan-relative paths use `/`, never absolute/drive/UNC paths or `..` segments.
Recheck every ancestor and its resolved destination immediately before a write;
lexical prefix tests are insufficient against symlinks/junctions. Roots cannot
overlap on one device. Network/removable filesystems require capability checks;
an unsafe operation is blocked rather than emulated with clobbering copies.

Changing a root changes local binding configuration; it is not implicit approval
to move the entire old tree. Inspect the new location and reconcile bindings.

## Changes, removal, and recovery

Every meaningful mutation goes through the shared planner. Validate identity,
catalog/local revisions, source identity, destination absence, permissions, and
special Git structure before executing. Revalidate after acquiring locks. A
global `--yes` cannot choose deletion, permit overwrite, or bypass preconditions.

Ordinary repository moves preserve the entire folder, including uncommitted
files and `.git`. Detect known active Git locks and platform file locks. Do not
claim universal detection of all processes using a folder. Initially block
cross-volume relocation rather than silently performing copy-and-delete.

Catalog removal defaults to keeping files. Local removal is an explicit
`quarantine` policy: inspect dirty/untracked state and outgoing commits, require
explicit acknowledgment when risky or unknown, and move to the workspace's
reserved `.warigari/trash/<operation-id>/` area with a receipt. Reject roots and
outside paths. Do not follow links. Do not automatically purge quarantine.
Restoration is another no-clobber plan. Quarantine is outside discovery and
catalog synchronization. Permanent deletion is a separate, explicitly confirmed
local checkout policy. It removes only the selected verified checkout and leaves
the catalog intact. It never purges previously quarantined folders.

Removing a category removes its selected catalog subtree; show all descendant
repositories and local paths first. A remote deletion never carries a device-
local deletion instruction: another device retains an orphan binding and must
explicitly choose keep/unlink or quarantine. Remote metadata cannot authorize
local file removal.

Journal per-action intent and outcome before publishing completion. An operation
may be `partially-applied`, `failed`, or `interrupted`. Keep actual bindings at
the last verified location. Do not claim transactionality across directories or
Git/network boundaries. Recovery rechecks the source and destination and offers
resume/restore/manual resolution; rollback is not assumed to be possible.

## Git and batches

Use the system Git binary with argument arrays, no shell concatenation, bounded
output, timeouts, and cancellation. Repo hooks/config remain Git's behavior;
Warigari does not install dependencies or run project scripts automatically.

Pull is explicitly `--ff-only` with automatic stash disabled even if configured
globally. Block dirty/untracked working trees, in-progress Git operations,
missing upstream, detached HEAD, and divergence instead of guessing. Push is an
ordinary push to the current branch's selected/configured upstream; never force
and never infer a new upstream silently. No automatic reset, clean, merge,
rebase, stash, or branch switching.

Status compares HEAD with its configured upstream. `incoming`/`outgoing` are
null when unavailable, not zero. Offline cached values retain their refresh
timestamp and stale flag. Fetch updates status without pulling working files.
Initial batch parallelism is 4 (configurable 1–16); at most one mutating command
runs per repository. Continue independent items after failure, report every
selection, support cancellation, and retry only explicitly selected failed
items after fresh planning where appropriate.

## Catalog upload/download

One private GitHub repository can hold multiple workspaces in `catalog.json`.
Use a dedicated local checkout in application data. Never make the project root
itself a sync Git repository. Stage only the catalog file and do not execute
remote hooks, templates, scripts, or ignore files from the sync repository.

Compare a durable base catalog, local draft, and fetched remote by immutable ID.
Identical or independent field edits can merge. Conflicting field edits,
delete-vs-modify, missing parents, cycles, and resulting path collisions require
resolution even when raw JSON text would merge. Revalidate the complete merged
catalog. Do not expose automatic Git JSON merge as domain conflict resolution.

Upload fetches the selected branch, validates and resolves against its exact
head, prepares one catalog commit, and uses ordinary push. A changed head or
rejected push causes a new comparison; never force. Retain the draft and base
until the accepted remote commit is confirmed. A lost reply is reconciled by
reading remote state rather than blindly replaying a write. Use a local commit
identity for this owned bare cache; never change global user identity.

Download fetches and validates into a draft, resolves catalog conflicts, then
plans physical reconciliation. Metadata acceptance and physical application
have distinct revisions/outcomes. Unselected missing repositories remain
uncloned. Ordinary directory contents are never transmitted. An orphan or
blocked binding remains explicit until locally resolved. No automatic
background catalog synchronization.

Catalogs are readable JSON in the private repository, not end-to-end encrypted.
Store no credentials, absolute roots, machine SSH aliases, or local command
output. Unknown fields/versions must block a write, not be discarded.

## Updates

Check for updates without auto-installing; keep banners out of JSON stdout.
`upgrade` identifies the actual launcher/install location and package manager.
Do not guess when multiple installs or an ambiguous manager are present. Delegate
to the matching npm/pnpm/Bun installation, pin all package components to the same
target version, verify the new version, and report failure accurately.

Back up local data before migrations. Never rewrite the shared catalog merely
because the executable was upgraded. An old binary may diagnose an unsupported
catalog but cannot write it. Coordinate with an active UI/operation before
replacement. Native release binaries receive an explicit supported update path
or release instructions; they are not silently treated as npm installations.
Registry-name availability is checked again before public release.

## References

- [GitHub CLI authentication](https://cli.github.com/manual/gh_auth_login)
- [GitHub CLI Git setup](https://cli.github.com/manual/gh_auth_setup-git)
- [GitHub repository creation](https://cli.github.com/manual/gh_repo_create)
- [Git ignore rules](https://git-scm.com/docs/gitignore)
- [Git worktrees](https://git-scm.com/docs/git-worktree)
- [Git pull](https://git-scm.com/docs/git-pull)
- [Windows names and paths](https://learn.microsoft.com/en-us/windows/win32/fileio/naming-a-file)

## Phase-5 implementation boundaries

Local classification editing, native no-replace relocation, explicit placement
conflicts, keep-files removal, quarantine, restoration, and durable interrupted
work are implemented. Category cycles and occupied swaps are rejected. Case-only
renames use a journaled private stage. Roots are never move/remove targets;
workspace removal preserves the root and unbound files directly beneath it.

Move inspection visits the selected subtree, including nested unregistered Git
repositories, with a 20,000-entry / 64-level / 30-second bound. Source/parent links
are blocked; child links are carried as opaque entries without following their
targets. Nested volumes, special Git administration, known Git locks/in-progress
markers, and uninspectable data block relocation. Regular project-file bytes are
not hashed or modified. Ordinary uncommitted edits survive same-volume renames.
This is not universal process-lock detection or an atomic external-filesystem
snapshot; permissions and native file sharing rules can still reject execution.

Git working-tree and upstream counts are not read yet. Any repository in a
quarantine subtree therefore carries `status-unknown` risk and requires explicit
acknowledgment. Keep-files removal does not move the retained folder. Receipts
are local and never imply authorization on another device. Restore preserves
occupied destinations and requires identity matching against recorded evidence.

Root changes with bindings need explicit `--reconcile-bindings` and matching
native directories at the new root. This supports an externally relocated tree,
not adoption of new clones by matching names/remotes. Interrupted work must be
resumed or stopped before another mutation. Stopping preserves completed work;
manual disk changes that cannot be identified from evidence remain blocked.
See [phase 5](phase-5.md) for recovery procedures and local verification evidence.

## Phase-6 implementation boundaries

Git/GitHub setup, status/counts, clone/fetch/fast-forward-only pull/ordinary push,
selected bounded batches, cancellation, durable outcomes, and selective retry
are implemented. Mutations select at most 128 repositories, concurrency defaults
to 4 with range 1–16, subprocess output is bounded to 1 MiB per stream, and each
subprocess has a two-minute deadline. Status reads do not fetch; recent successful
Warigari fetch establishes a five-minute observation-age freshness window.

API account selection explicitly switches gh and detects drift; Git transport
still uses the user's Git credentials/SSH setup. Private listing is bounded to
100 entries. Repository creation previews are separate from saved Git-work plans;
a durable request intent prevents blind creation replay. Live GitHub integration
has not been performed. No token vault, automatic authentication configuration,
catalog synchronization, or upgrade behavior was added. Quarantine continues to
require unknown-risk acknowledgment for repository subtrees. See
[phase 6](phase-6.md) for exact evidence and native-platform limitations.

## Phase-7 implementation boundaries

Private connect/create, manual baseline-aware upload/download, explicit field
and structural conflicts, ordinary guarded push, and durable transfer recovery
are implemented. Upload records its commit before push; uncertain outcomes are
verified by ancestry without replay. Download acceptance never authorizes a
local move, clone, or deletion. Root assignment and per-entity placement are
explicit plans; selected clones reuse phase-6 batching. Remote removals retain
local orphan bindings until an explicit keep-files/quarantine decision.

The bare object cache never checks out remote contents. Only a validated normal
`catalog.json` blob is read/replaced; unrelated tree entries are preserved.
Unsupported data, missing accepted baseline contents, or disappearance of a
previously accepted remote catalog block writes. Same-repository/branch reconnect
preserves baseline; an explicitly changed connection starts a new comparison.
A stopped transfer does not roll back remote effects or replay on resume.
See [phase 7](phase-7.md) for exact commands, retained evidence, resource bounds,
recovery choices, and pending live GitHub/native-platform verification.
