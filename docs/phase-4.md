# Phase 4 — Discovery and initial registration

Implemented on 2026-11-17. Discovery inspects existing folders; registration
publishes catalog entries and actual bindings. Neither operation moves, deletes,
clones, or modifies discovered project files.

## Delivered behavior

- `scan --workspace ID` produces a saved, device-local discovery snapshot with
  candidates, stable candidate references, proposed entity IDs, source evidence,
  applied policy, limits, skipped entries, and diagnostics.
- Ordinary directories, including empty and hidden directories, become category
  candidates. Regular files are not imported. `.gitignore` is not a scanner policy.
- A `.git` directory or file is a traversal boundary. Git internals and nested
  working-tree folders are never imported as categories. Bare repository marker
  sets also stop traversal. A repository at the workspace root returns
  `SCAN_ROOT_IS_REPOSITORY` and requires another root.
- Ordinary repositories are classified as GitHub, local-only, unsupported remote,
  or ambiguous remotes. A single unambiguous GitHub owner/name can be recorded.
  Unsupported remotes can be explicitly registered as local-only. Conflicting
  remote identities require reconciliation; no remote is guessed from its name.
- Linked worktrees, submodule Git files, separate Git directories, bare repositories,
  malformed metadata, configuration includes/extensions/custom worktrees, and
  linked Git administration are visible but blocked from automatic registration.
- Invalid portable names and sibling Unicode case-fold collisions stay visible
  with diagnostics. Discovery never normalizes or renames existing folders.
- `scan register` selects up to 128 candidates. Required category ancestors are
  included automatically; selecting a category does not select its descendants.
  A blocked or missing parent blocks that selection.
- Repeated scans match actual bindings by path, kind, desired placement, and
  repository identity. Re-registering unchanged bound entries retains IDs and
  does not add duplicates. Matching remote URLs alone never authorize adoption.

## Ignore policy

Mandatory case-insensitive exclusions are `.git` and `.warigari`. They cannot be
disabled or negated. Other defaults are the names in the
[operational policy](policies.md#discovery), matched case-insensitively.

`--include-default NAME` disables a configurable default exclusion;
`--exclude-default NAME` restores it. Names must be from the closed default list.
Both flags are repeatable, and contradictory overrides fail validation.

The workspace-root `.warigariignore`, when present, supplies the shared ordered
patterns for that scan. When absent, configured catalog patterns are used. An
explicit registration saves the effective patterns and default overrides in the
workspace catalog. Blank lines and comments are not copied into the catalog;
escaped leading `#` remains a literal pattern. Root-file bytes are fingerprinted
for later revalidation. A linked, oversized, or unreadable policy file blocks
discovery rather than silently ignoring its rules.

Repeated `--exclude PATTERN` arguments add higher-priority, device-local rules.
They remain in the private discovery snapshot and are not copied into the shared
catalog. The UI offers additional patterns and configurable-default inclusion.

Patterns are case-sensitive; default-name exclusions are case-insensitive.
Patterns use Git-style slash paths, ordered negation, anchored rules, directory
rules, `*`, `?`, bracket/POSIX classes, escapes, and `**`. Escaping is implemented
with the same semantics on all platforms rather than delegating to Windows path
globbing. A pruned parent cannot be reopened by a descendant negation. Matcher
tests compare representative directory paths directly with `git check-ignore`.
Only the root ignore file is read; nested policy files are not implicitly loaded.

## Bounded, read-only inspection

Top-level discovery limits are exposed by `doctor --json`. Additional fixed
inspection/selection bounds are listed here:

| Resource                                | Bound                                  |
| --------------------------------------- | -------------------------------------- |
| Inspected directory entries             | 20,000                                 |
| Candidates                              | 1,000                                  |
| Top-level diagnostics                   | 1,000, with omitted count              |
| Directory depth                         | 64                                     |
| Discovery / registration revalidation   | 30 seconds each                        |
| Git config subprocess                   | 2 seconds; 64 KiB output               |
| Root policy, Git HEAD/config/file reads | 64 KiB per file                        |
| Effective ignore patterns               | 1,000 total; 2,048 UTF-8 bytes each    |
| Explicit registration selection         | 128 candidates plus required ancestors |

Cancellation propagates from the CLI context or browser AbortController. Entry,
candidate, depth, time, and permission limits are visible as incomplete results.
Skipped links and policy exclusions are deliberate omissions. A successful scan
query can have `complete: false`; that field never means every candidate is
registerable, and `complete: true` does not claim every folder was included.
Healthy selections from an incomplete scan may still be reviewed and registered.

Git is needed to parse repository configuration, not to list ordinary directories.
Only bounded configuration bytes are passed to `git config --file - --no-includes`.
No network, credential-helper, hook, status, fetch, or project script is invoked.
Git environment overrides and global/system configuration are excluded from this
parser process. Raw remote URLs, credentials, Git output, and external Git-file
targets are never returned or persisted; only canonical GitHub identity, structure,
diagnostics, and evidence hashes are retained. Multiple URLs must agree on one
identity, or the candidate is blocked. Host aliases and URL rewrites are not
resolved through account configuration in this phase.

Rooted reads reject links in path components, inspect regular-file identity, and
bound reads. Directory identities use native filesystem identifiers, shared with
workspace root validation. Discovery is not an atomic filesystem snapshot:
uncooperative external changes can occur while enumeration runs. Registration
therefore repeats inspection of every selected path and required ancestor before
metadata publication. Project writes remain outside this phase entirely.

## Plans, persistence, and stale work

Discovery runs outside the metadata lock. Before saving its snapshot under
`scans/scan_<uuid>.json`, it reacquires the store lock and verifies workspace
revisions and root identity. A concurrent setting change returns `PLAN_STALE`.
Scans are retained locally without automatic pruning and are not sync data.

`scan register --plan` and `--dry-run` reuse the shared metadata planner.
An explicit `plan apply ID` or direct registration with `--yes` confirms the
selection. The saved plan binds scan/candidate IDs, workspace/device, base/target
revisions, proposed entity IDs, directory identity, Git metadata fingerprints,
and ignore-file evidence. Applying it reconstructs the target, checks exact
publication actions and drafts, and rejects changed sources, changed Git config,
linked/replaced ancestors, changed policy, stale settings, and conflicting IDs.
It never accepts an arbitrary replacement catalog.

Registration writes category parents, repository placement/identity, actual
relative bindings, effective shared scan settings, and applied revisions as one
transaction. Known applied bindings retain correct applied status when unrelated
catalog additions change its content revision; existing unapplied/orphan bindings
are not silently reconciled. Root changes with bindings remain blocked until
phase 5 provides explicit reconciliation.

The phase-3 lock, snapshots, backups, publication journal, and durable request
receipts also cover registration. Repeating an uncertain execution with the same
`--request-id` returns its receipt. Reapplying a committed plan does not register
twice. A newly generated scan observes current bindings; an old scan whose base
revisions changed requires a fresh scan unless returning an existing receipt.
Unknown fields and unsupported private scan versions block registration.

## CLI and local UI

```sh
wrgr scan --workspace ws_<uuid> --json --non-interactive
wrgr scan --workspace ws_<uuid> --exclude 'temporary/**' --include-default vendor --json
wrgr scan register --workspace ws_<uuid> --scan scan_<uuid> \
  --candidate candidate_<sha256hex> --plan --json
wrgr plan show plan_<uuid> --json
wrgr plan apply plan_<uuid> --json --non-interactive
```

Replace placeholders with actual returned IDs. Repeat `--candidate` for additional
explicit selections. `scan` itself is a query and does not accept `--plan` or
`--dry-run`; it writes only its private result snapshot. `scan register` supports
both preview modes. `schema` advertises the implemented commands and the
[scan schema](../contracts/schemas/scan.schema.json).

The bundled UI lets users choose a configured workspace, edit local scan options,
run/cancel discovery, inspect skipped/error/special entries, select candidates,
review resulting registered paths, apply a plan, and refresh counts. Registered
items are labeled on subsequent scans. Policy edits invalidate the old preview,
and changing the selected workspace discards the prior panel's pending result.
The Go core remains authoritative for registration eligibility and stale plans.

## Verification

Verified locally on Linux amd64:

| Check                   | Result                                                          |
| ----------------------- | --------------------------------------------------------------- |
| `bun run check`         | Contracts, Svelte/TypeScript, and Go vet passed                 |
| `bun run test`          | 96 JavaScript tests and all Go packages passed                  |
| Shared contract corpus  | 75 cases passed in Go and the development checker               |
| `go test -race ./...`   | All packages passed with race detection                         |
| `bun run build:all`     | Six OS/CPU targets built successfully                           |
| `bun run test:e2e`      | Four Chromium tests passed; desktop/mobile evidence inspected   |
| `bun run pack:local`    | Seven local tarballs with licenses/notices generated            |
| `bun run test:packages` | npm, pnpm, Bun installed isolated tarballs; both aliases passed |

Native hosted Windows/macOS tests remain pending; cross-builds alone do not
verify native filesystem, junction, permissions, package-manager, or browser
behavior. Windows symlink tests do not assume elevated link privileges.

Tests use only disposable roots and Git fixtures. They cover boundary stopping,
local/GitHub/unsupported/ambiguous/special structures, credential redaction,
ignore precedence and Git comparison, defaults, hidden/empty directories,
non-portable/colliding names, links, permission failures, bounded work,
cancellation, selected registration with ancestors, stable repeated IDs,
unchanged source bytes, stale policy/config/directory/settings, and unknown scans.
CLI/HTTP integration and Chromium exercise the actual bundled implementation.

## Remaining boundaries

Category/repository editing, explicit conflict resolution/adoption, filesystem
moves and quarantine, private GitHub catalog synchronization, real clone/fetch/
pull/push, Git counts, and upgrades remain in phases 5–10. No package publication,
remote creation, or push was performed. Native platform CI is configured but
has not run in this local-only checkout.

## References

- [Git ignore pattern specification](https://git-scm.com/docs/gitignore)
- [Git config parser](https://git-scm.com/docs/git-config)
- [Go rooted filesystem access](https://pkg.go.dev/os#Root)
