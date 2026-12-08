# Accepted requirements

Status: accepted product scope. Implementation follows the phased plan; this
document is not a claim that the features already exist.

## Purpose and distribution

| ID | Requirement |
| --- | --- |
| R-001 | The product is Warigari, distributed under the MIT license. Public documentation and the CLI/API contract use English. The browser UI supports English and Korean. |
| R-002 | `wrgr` and `warigari` expose equivalent CLI behavior. |
| R-003 | Support installation and upgrades through npm, pnpm, and Bun. |
| R-004 | Bundle a local browser UI opened by `wrgr ui`; no separate desktop installer is required. |
| R-005 | Support Windows, Linux, and macOS, with amd64 and arm64 distribution targets and native CI coverage. |
| R-006 | External LLMs and scripts can perform supported management operations through a structured, non-interactive CLI. |

## Workspaces and discovery

| ID | Requirement |
| --- | --- |
| R-010 | Support multiple workspaces, beginning with one default workspace during first-use setup. |
| R-011 | Set each workspace's local root from the CLI or UI; each device may use a different absolute root. |
| R-012 | Discover categories from existing directories and repositories from Git metadata. Stop descending when a Git repository is encountered. |
| R-013 | Show discovery results before registration; repeated scans do not duplicate registered entries. |
| R-014 | Provide configurable exclusions, visible skipped/error entries, and `.warigariignore`. Do not follow symlinks or junctions by default. |
| R-015 | Recognize local-only and special Git structures without pretending they can all be cloned or safely relocated. |

## Classification and files

| ID | Requirement |
| --- | --- |
| R-020 | Add, rename, move, and remove categories and repositories from both UI and CLI. |
| R-021 | Renaming or moving a category updates real directories. Downloaded changes generate corresponding local relocation work. |
| R-022 | Never overwrite an existing destination to resolve a conflict. Let the user choose an explicit resolution. |
| R-023 | Reuse existing repositories only after identity and local binding are verified; a matching remote is not sufficient evidence. |
| R-024 | Catalog removal defaults to keeping files and offers recoverable quarantine. Users can remove only a local GitHub checkout using recoverable quarantine or explicitly confirmed permanent deletion, then clone again from the retained catalog entry. |
| R-025 | Preview mutations, revalidate before execution, record partial work, and recover interrupted operations without inventing success. |
| R-026 | Enforce cross-platform path rules and reject root escapes. Never remove a workspace root or a path outside it. |
| R-027 | Catalog removal on one device never grants permission to delete another device's files. |

## Catalog synchronization

| ID | Requirement |
| --- | --- |
| R-030 | Use a private GitHub repository for catalog transfer. The running local UI checks for remote changes at startup and every five minutes and accepts conflict-free catalog metadata. Each device can explicitly enable automatic uploads for one catalog connection. Automatic uploads require an accepted baseline. |
| R-031 | Select an existing private sync repository or create a new one; preserve unrelated repository files. |
| R-032 | Share category hierarchy, stable IDs, repository identities, and relative placement; keep device roots, bindings, credentials, and caches local. |
| R-033 | Restore directory structure and selectively clone missing repositories. Ordinary directory contents are not uploaded. |
| R-034 | Compare base, local, and remote catalogs by entity identity. Merge independent changes; expose conflicting changes for selection. Never force-push. |
| R-035 | Distinguish downloaded catalog revision from locally applied placement. Report unapplied and failed items. |
| R-036 | Version the file format. Unreadable, unsupported, or unrecognized data blocks writes rather than being normalized away. |

## Git and authentication

| ID | Requirement |
| --- | --- |
| R-040 | Support clone, fetch, pull, and push from UI and CLI, including selected multi-repository batches. |
| R-041 | Show incoming/outgoing commit counts for the current branch and its configured upstream, repository totals, and refresh time. Unknown is not zero. |
| R-042 | Pull is fast-forward-only; do not auto-merge, auto-rebase, auto-stash, reset, or clean. Push is ordinary push. |
| R-043 | Show missing upstream, detached HEAD, divergence, authentication failure, and stale status distinctly. |
| R-044 | Serialize mutations per repository, bound batch concurrency, preserve per-item results, and support retrying failed items. |
| R-045 | Use existing Git credentials or SSH agents and GitHub CLI authentication for repository and catalog operations. |
| R-046 | Keep credentials out of catalogs, plan previews, logs, URLs, and machine-readable output. |
| R-047 | Transfer named credentials, including OpenAI and Cloudflare credentials, through a separate encrypted vault in the connected private catalog repository. Require the recovery code to enroll another device. |
| R-048 | Give a selected vault entry to a trusted local child process only after explicit terminal approval. Store the remembered recovery key with OS protection where supported. |
| R-049 | List names and manage encrypted entries through the authenticated local dashboard and CLI. Accept explicit environment input for non-interactive CLI writes on an unlocked device. |

## UI and upgrades

| ID | Requirement |
| --- | --- |
| R-050 | UI and CLI call the same Go application services and observe the same state and validation rules. |
| R-051 | Bind the UI server to loopback by default, authenticate local sessions, and verify Host/Origin and mutation requests. |
| R-052 | Provide explicit `wrgr upgrade` through the identified package manager. Official ZIP installs automatically check for and install compatible GitHub releases and can disable this behavior. |
| R-053 | Update CLI, embedded UI, and platform binary together. Back up local data before migrations and check schema compatibility. |
| R-054 | Keep JSON command output free of logs, prompts, and update banners. |

## Acceptance scenarios

1. Scan laptop A, select discoveries, upload, then download on B with a different
   root. Recreate ordinary directories and selectively clone repositories at the
   same relative placements.
2. Rename or move a category on A. On B, plan and perform the corresponding
   moves of bound repositories without replacing occupied destinations.
3. Edit the same entity differently on A and B. Expose a conflict without losing
   either version; independent entity edits remain mergeable.
4. Remove an entry on A while keeping or quarantining A's folder. B receives a
   catalog removal and separately chooses what happens to B's folder.
5. Run a batch with successful, failed, and skipped repositories. Report each
   result and return a partial-failure status rather than success.
6. Kill a relocation midway. Reopen state and recover from durable evidence;
   never claim all paths were applied merely because the catalog was downloaded.
7. Upgrade an older installation. Preserve catalog and local settings, reject
   unsupported data versions, and update the embedded UI with the CLI.

## Outside the first release

- Transfer of uncommitted changes or arbitrary directory contents between devices.
- Force push or automatic Git conflict repair.
- A separate native desktop shell, cloud service, user-account backend, agent
  runtime, direct model API integration, or unattended credential-bearing shell runner.
- Automatic relocation/removal/recreation of linked worktrees, submodule
  internals, or bare repositories. Discovery must explain these limitations.
