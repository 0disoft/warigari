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
