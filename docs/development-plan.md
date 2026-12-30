# Development plan

## Progress

| Phase                                                    | State                                                                                                                                                                                          |
| -------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1. Contracts and design                                  | Complete; see the [phase record](phase-1.md)                                                                                                                                                   |
| 2. Execution skeleton and platform packaging             | Implemented and locally verified; native hosted CI pending. See the [phase record](phase-2.md).                                                                                                |
| 3. Workspace and local persistence                       | Implemented and locally verified; native hosted CI pending. See the [phase record](phase-3.md).                                                                                                |
| 4. Discovery and initial registration                    | Implemented and locally verified; native hosted CI pending. See the [phase record](phase-4.md).                                                                                                |
| 5. Classification and recoverable file operations        | Implemented and locally verified; native hosted CI pending. See the [phase record](phase-5.md).                                                                                                |
| 6. GitHub authentication and repository work             | Implemented and locally verified with local remotes and GitHub fakes; live integration and native hosted CI pending. See the [phase record](phase-6.md).                                       |
| 7. Catalog synchronization and second-device restoration | Implemented and locally verified with isolated devices/local bare remotes; live integration and native hosted CI pending. See the [phase record](phase-7.md).                                  |
| 8. Complete the local web UI                             | Implemented and locally verified, including two-device browser setup/scan/upload/restoration with local remotes. Live GitHub and native hosted CI pending. See the [phase record](phase-8.md). |
| 9. Verify the full automation contract                   | Implemented and locally verified with external native processes, strict JSON requests, local Git batches, and two-device adapter fixtures. See the [phase record](phase-9.md).                 |
| 10. Upgrades and first distribution                      | Implemented. Native npm, pnpm, and Bun install and upgrade checks passed on all six targets. Public release remains pending. See the [phase record](phase-10.md). |

Documented commands are not implemented features. Phase completion requires
the exit evidence below. Local development does not authorize publication.

## 1. Contracts and design

Define shared/local data, stable identities, portable placement, CLI and local
HTTP requests/results, structured errors, operation plans, conflicts, and
recovery. Preserve accepted requirements and the remaining implementation
boundaries in English. Publish JSON Schemas, positive/negative examples, and
repeatable contract checks.

Exit: A/B roots can differ; rename/move/remove retain identity; conflicts and
partial application are representable; examples and negative invariants pass;
every accepted requirement is assigned a phase. No runtime feature claim.

## 2. Execution skeleton and platform packaging

Build the Go/Cobra entrypoint, aliases, version/help, embedded Svelte/Vite UI,
loopback server, basic `doctor`, npm launcher, and exact-version platform
packages. Set up Windows/Linux/macOS CI and amd64/arm64 artifact smoke coverage.

Exit: aliases, UI, and binary report one version; packaged execution needs no
Go compiler or Vite. Verify npm/pnpm/Bun local tarball installation before public
publishing. Implement session isolation as the HTTP shell becomes usable.

Requirements: R-001–006, R-050–051. Depends on phase 1.

## 3. Workspace and local persistence

Implement first-use default workspace, multiple workspaces, selection, device
root settings, real path bindings, schema/version validation, atomic writes,
backups, cross-process locks, and recovery from unreadable/interrupted state.

Exit: CLI/UI concurrent changes cannot lose writes; read failures cannot replace
state with defaults; changing a root does not silently move the old root tree.

Requirements: R-010–011, R-025–026, R-032, R-035–036. Depends on phase 2.

## 4. Discovery and initial registration

Implement bounded directory discovery, repository-root detection, stop-at-repo
behavior, remote/local-only/special classifications, ignore rules, exclusions,
permission errors, cross-platform name diagnostics, preview, selection, and
repeat-scan deduplication.

Exit: scan changes no discovered files; errors are visible; nested Git contents
are not imported as categories; repeated registration is idempotent.

Requirements: R-012–015, R-026. Depends on phase 3.

## 5. Classification and recoverable file operations

Implement category/repository editing through plans, identity-based binding,
no-clobber moves, revalidation, explicit conflicts, catalog-only removal,
quarantine and restore, journals, interruption recovery, and unapplied state.

Exit: occupied destinations survive, real path bindings remain accurate after
partial failure, roots/outside paths cannot be removed, and local uncommitted
files survive ordinary relocation. Test cycles, case-only renames, locks,
symlink swaps, and interrupted publication in disposable directories.

Requirements: R-020–027, R-035. Depends on phases 3–4.

## 6. GitHub authentication and repository work

Implement Git/SSH/gh diagnostics, account selection, private repository listing
and creation, clone/fetch/fast-forward-only pull/ordinary push, upstream status,
bounded batch scheduling, cancellation, per-item outcomes, and selective retry.

Exit: missing upstream, dirty state, divergence, detached HEAD, stale/unknown
status, authentication failures, and partial batches are reported accurately.
No automatic stash, reset, clean, merge, rebase, or force push.

Requirements: R-031, R-040–046. Depends on phase 5. GitHub integration tests use
only an explicitly selected disposable repository; ordinary tests use local bare
remotes and command fakes.

## 7. Catalog synchronization and second-device restoration

Implement private sync repository connect/create, manual upload/download,
baseline-aware entity merge, explicit conflict resolution, guarded push,
placement reconciliation, selective clone, and per-device deletion choices.

Exit: test two isolated device states with different roots, partial clones,
category moves, occupied destinations, concurrent edits, deleted-vs-modified
entities, failed moves/clones, rejected pushes, and unsupported schemas. Catalog
receipt and actual filesystem application are separate outcomes.

Requirements: R-027, R-030–036. Depends on phases 5–6.

## 8. Complete the local web UI

Expose workspace setup, scanning, category tree, edits, move/remove previews,
conflicts, unapplied items, Git/batch results, sync setup, diagnostics, and
update status. Reuse core services; do not duplicate rules in Svelte.

Exit: browser-based first setup → scan → upload → second-device restoration is
covered by end-to-end tests, and CLI changes refresh correctly in the UI.

Requirements: R-004, R-011, R-020, R-040, R-050–051. Depends on phase 7.

## 9. Verify the full automation contract

The CLI contract applies from phase 2. This phase checks the complete surface:
JSON envelopes, non-interactive behavior, stable IDs, plan/application revisions,
stale-plan rejection, batches, errors, exit codes, schemas, and shell completion.

Exit: an external script can discover, plan, apply, diagnose conflicts, and retry
without scraping display text or blocking on an unexpected prompt. A generic
`--yes` cannot select deletion or bypass stale-plan checks.

Requirements: R-006, R-025, R-044, R-054. Depends on phases 7–8.

## 10. Upgrades and first distribution

Implement update notification, install-manager detection, `wrgr upgrade`, UI
coordination, migration backup/compatibility, package-manager install/upgrade
tests, direct binaries, and user guides. Inspect package-name availability again
before publishing; an earlier registry 404 does not reserve a name.

Exit: CLI/UI/platform versions stay aligned and upgrade preserves existing
catalogs and device settings. Test supported OS/CPU artifacts. Package publishing,
release creation, and remote pushes require a separate explicit request.

Requirements: R-003, R-005, R-052–054. Depends on phase 9.

## Encrypted credential vault

The dashboard and CLI support listing names and managing named credentials.
Both surfaces can upload and download the encrypted vault explicitly and review
conflicting changes by entry. The CLI sends one named credential to a
human-approved child process. Windows DPAPI, macOS Keychain, and Linux Secret
Service can remember the key. The recovery code remains available in every
environment.

Requirements: R-045–049. Verify with two isolated stores and fake credentials,
including rejected recovery codes, concurrent updates, a lost upload reply,
entry conflicts, a stale merge review, and an unavailable encrypted baseline.

## Milestones and validation

- **Local management:** phases 1–5; scan and safely reorganize existing projects.
- **Core product value:** phases 6–7; A uploads and B restores safely.
- **First usable distribution:** phases 8–10; complete UI, automation, upgrades.

Run focused meaningful checks per phase, then required integration checks at its
exit. Use isolated roots and fake credentials. Expand testing when new behavior
or a failure warrants it, not by repeating already-passing checks unchanged.
Record actual evidence and limitations; do not treat a checklist as proof.

### v1.39.0 — Local update scope

- 1A partitions all repositories by verified link, missing binding, device
  exclusion or review. The CLI and Overview share the same 194-repository
  fixture shape with 11 linked and 183 unlinked. Lost and orphaned bindings
  stay in review. This does not change automatic update selection.
- 1B distinguishes an active Git operation from a special layout or
  unverifiable checkout. Tests cover simultaneous lock and layout markers,
  wrong origin and a moved folder. Both marker types still block writes.

### v1.40.0 — Saved report verification and lookup

Implemented opt-in whole-selection coverage and indexed completed pages.
Run `WARIGARI_MEASURE_UPDATES=1 go test -v ./internal/adapters/storage -run '^TestCompletedPageMeasurements$'`.
The Linux x64 comparison used the same fixture on v1.38.0 and v1.40.0
(with the new coverage option only on v1.40), 1,000 journals, a registered
workspace with no remaining checkouts, and no Git calls. The final comparison alternated
builds and reversed order on successive rounds with two pinned CPUs.
Four runs per build, five warm-ups per run, 360 first pages without
hints and 720 filtered requests per size. Times measure the storage API
with a warm OS file cache. A temporary harness sampled Linux process
read bytes (rchar, excluding its own counter read) outside timed regions.

| Rows | First p50 / p95 µs, old → new | Filter p50 / p95 µs, old → new | Mean allocated bytes, first / filter, old → new | Approx. bytes read per request, both |
| --- | --- | --- | --- | --- |
| 100 | 7989 / 9801 → 6673 / 9292 | 281 / 522 → 215 / 357 | 2068971 / 226988 → 1842588 / 105624 | 56,863 |
| 500 | 9812 / 10999 → 8213 / 9564 | 646 / 1303 → 396 / 492 | 4090948 / 916848 → 3489269 / 318669 | 271,263 |
| 2000 | 17701 / 20016 → 14567 / 17546 | 2570 / 4265 → 1169 / 1387 | 12058019 / 3662324 → 9877360 / 1129646 | 1,076,263 |

2A passed the last-page, filtered, legacy and empty-selection cases.
2B initially exceeded the 5% first-page regression limit at 100 rows
(+6.7%). Opening the history directory once per scan while retaining
per-entry checks brought all sizes within budget. Repeated filter p95
improved by 32–67%. These results exclude browser rendering, network
time and native Windows latest lookup. Native cross-platform timings
remain unmeasured.

### v1.41.0 — Review changed plans

- 3A shares selection and checkout comparisons between review and execution.
  Tests isolate catalog additions, placement changes, exclusion and policy
  revision changes, restart, upstream movement, dirty trees and divergence.
- 3B retires the old approval under the update lock and restricts the new
  plan to unstarted eligible targets. The 129-row checkpoint fixture models
  128 completed projects and one real checkout. A separate two-checkout
  test exercises finalized Git work before the outer checkpoint. Browser
  fixtures cover both sides of Git journal finalization. Native verification
  outside Linux remains pending.

### v1.42.0 — Sync and restore review

- 4A separates saved project state and controls from connection and approval.
  Tests delay an overview, request another scan, switch workspaces and edit
  the saved selection from another tab. On a Linux fixture with one attached
  workspace, three paired browser runs on v1.41 and v1.42 each recorded
  six requests entering Catalog sync and three more opening Project to
  restore (inventory, selection and outcome), excluding the background
  change feed. Waiting for the sync view to settle before opening the picker
  avoids counting late history responses against the picker.
- 4B shares placement evidence and recommendations across saved projects,
  exact commits, profiles and setup. The browser matrix uses two real local
  copies, a dirty worktree, alternate paths and a simulated previous attempt
  at 390 and 1365 pixels in all six locales. Native tests outside Linux
  remain pending.

### v1.43.0 — Session handoff verification

- 5A groups up to 2,048 checked placements into at most 16 independently
  reviewed sessions. TestSessionGroups exercises 129 and 2,048 placements,
  filtering, deterministic ordering and reuse. Browser coverage includes
  a save whose response is lost after persistence.
- 5B compares one revision at a time against verified local checkouts.
  TestWorkSessionTransferAndReview covers connected and offline devices,
  changed revisions, exclusions, wrong origins and local commits.
  The workspace transfer browser suite uses separate data directories.
  Comparison never transfers local files or unpublished commits.


### v1.43.0 release review

The final Linux x64 storage comparison used the v1.38.0 baseline and the
same 1,000-journal workload described in 2B. Each size alternated 90 initial
requests and 180 filters per build after warm-up, with no Git calls.
Times are p50 / p95 in microseconds. Allocations are mean bytes per request.

| Rows | Initial, old → new | Filtered, old → new | Allocated, initial, old → new | Allocated, filtered, old → new | Approx. read bytes |
| --- | --- | --- | --- | --- | --- |
| 100 | 7602 / 10318 → 6351 / 8778 | 263 / 512 → 200 / 387 | 2067640 → 1843539 | 227130 → 105607 | 56863 |
| 500 | 10393 / 11894 → 8480 / 10150 | 625 / 1467 → 386 / 443 | 4091574 → 3489529 | 916672 → 318668 | 271263 |
| 2000 | 23034 / 26988 → 19359 / 23336 | 3698 / 6613 → 1446 / 1752 | 12055634 → 9878104 | 3663645 → 1129617 | 1076263 |

The first-page and repeat-filter budgets passed on this machine. Browser
timing is a separate measurement. Use a v1.38.0 build as
`WARIGARI_UPDATE_BASELINE` for the browser comparison. A Linux test of the
no-proof journal scan exercises the Windows fallback logic. Native execution
on the other five targets still requires the platform matrix.
