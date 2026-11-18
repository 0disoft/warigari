# Phase 8: complete the local web UI

Implemented on 2026-11-17. The browser workbench now connects first setup,
discovery, a hierarchical project view, reviewed changes, manual catalog
transport, second-device restoration, Git work, and recovery. The application
still uses the same Go services as the CLI. No packages were published.

## Delivered behavior

- Desktop and mobile navigation reaches workspaces, projects, catalog sync,
  recovery/history, GitHub setup, and diagnostics/update status. The active
  section is identified for assistive technology. Ordinary section hashes survive
  reload; bootstrap secrets are still consumed and removed.
- A three-step guide distinguishes starting from existing local folders from
  downloading another computer's catalog before creating unrelated workspace IDs.
  It reports rootless workspaces, pending placements, and retained local folders
  from core responses, without inferring success from catalog receipt alone.
- The project view is a nested category/repository hierarchy, with expand/collapse,
  path search that retains matching ancestors, and a needs-review filter. Desired
  paths, actual paths, and identity/placement status are supplied by Go. Editing,
  parent selection, removal, binding, conflict selection, and previews reuse the
  existing planner and executor.
- Workspace selection is preserved across refresh while its ID remains present.
  Rootless downloaded workspaces link to explicit root attachment and do not
  start scan/Git/file-management services prematurely. Root changes refresh the
  selected workspace's current metadata rather than retaining an old object.
- UI mutations notify other panels to reread core state. A single **Refresh
  workbench** action rereads local state after CLI changes. Automatic panel reads
  wait for that panel's active work, preserve new previews, and do not disable
  controls during a click. They perform no Git fetch or catalog transfer.
  GitHub account metadata is refreshed automatically only after explicit account
  inspection; startup does not inspect authentication values.
- Git work supports selected missing-repository clone alongside fetch, pull,
  and push. Counts display known/unknown and freshness, with observation and fetch
  timestamps. History loads on entry, keeps retry selections separate for each
  operation, and previews the selected retry paths/errors before application.
- Sync exposes local-root assignment, pending placements, selective cloning,
  field/structural conflict choices, retained orphan decisions, and durable
  outcomes. An in-flight sync request can be stopped; completed/uncertain effects
  remain visible in history and are never automatically replayed.
- Diagnostics shows local tool availability and application paths. Update status
  shows the installed version and explicitly reports **not checked / unavailable
  in this development build**. Update lookup, notifications, manager selection,
  and `wrgr upgrade` remain phase 10; the UI does not invent a latest version.

See the [UI guide](ui-guide.md) for the everyday setup and restoration sequence.

## Shared-state and transport boundaries

`frontend/src/changes.ts` is an invalidation signal, not a state store or domain
implementation. It notifies after an executed mutation attempt, including an
uncertain transport failure. Observers reread validated Go views. Read-only calls
and plan preparation do not broadcast mutations. This avoids refresh loops and
never authorizes new network effects. External CLI changes require the explicit
refresh action; no filesystem watcher, cross-tab event stream, periodic Git fetch,
or automatic catalog sync was added.

Panel reads that follow a mutation must not clear a preview created afterward,
or momentarily disable a form between pointer-down and click. This was verified
against the existing multi-step editing/recovery browser test after fixing both
cases. Retained previews remain subject to Go's revision and native-identity
checks at apply time; UI invalidation cannot bypass stale-plan rejection.

The local HTTP shell previously had a 30-second response-write deadline while
Git subprocesses could legitimately run for up to two minutes each. After session,
Host/Origin/CSRF checks, bounded body decoding, and command validation, command
responses now clear that short deadline. Request cancellation, shared operation
leases, and core subprocess deadlines remain in effect. Other HTTP paths retain
the shell's ordinary timeouts. A Go test verifies the deadline is cleared only
for authenticated, validated commands, never malformed or unauthenticated input.
This remains a synchronous command API; no streaming progress API is claimed.

## Browser journey fixture

The new end-to-end test launches two independent metadata profiles and browser
contexts. Both run the actual embedded assets, authenticated loopback HTTP,
application dispatcher, Go merge/validation, journals, native folder operations,
and real Git against disposable bare repositories. There are no mocked browser
API responses. Only external GitHub account/API responses and canonical GitHub
transport destinations are injected.

`tests/support/uiserver/main.go` is excluded by a `warigari_e2e` build tag and is
built as an isolated development fixture by the browser test. It accepts an
explicit local fixture file; it is not the production CLI and is not shipped in
platform packages. Its Git adapter disables every protocol except local file
transport, rewrites only the fixture project source, and rejects other GitHub
identities. The production executable has no fixture flag, fixture environment
switch, or arbitrary-URL override. `scripts/e2e.mjs` removes the old fixture
executable before each browser run so it embeds current UI/core sources.

The browser journey covers:

1. Create A's first workspace through preview/confirmation; scan existing
   categories and a repository; select and register discoveries without moving
   their files; display their hierarchy.
2. Explicitly select the fake account, connect the private catalog, and upload
   through a reviewed sync plan.
3. On B, connect/download before workspace creation; attach the same shared ID
   to a different local root; create parent categories and clone only the selected
   missing repositories, first individually and then through selected Git clone.
   The other instance remains uncloned until explicitly selected. A's uncommitted
   file does not appear on B.
4. Rename a category on A, transfer it to B, show pending actual placement,
   preserve an occupied destination, then apply a fresh placement plan after
   removing only that test-created obstacle. B's uncommitted file survives.
5. Make conflicting category-name edits on A and B; show a blocked download,
   require an explicit remote choice, accept metadata without moving B's folder,
   then apply its separately reviewed placement.
6. Add a category using the production CLI and refresh all panels from one UI
   action. Verify tree search retains ancestors, expand/collapse works, the
   needs-review filter uses core state, and mobile navigation fits the viewport.
7. Show installed/update status without a network update query. Save desktop
   and mobile screenshots of the restored state.

Earlier browser tests continue to cover session bootstrap/reload/logout,
unauthenticated access, metadata recovery, repeated discovery, no-clobber file
conflicts, keep-files/quarantine/restore, real local Git fetch, and dirty-pull
failure, operation-scoped retry selection, and hash navigation after reload. The full browser suite now exercises the phase-8 setup-to-restoration
exit scenario rather than relying only on Go integration evidence.

## Verification

Locally verified on Linux amd64 with Go 1.27.4, Node.js 26.13.1, and Bun 1.4.4:

| Check                   | Result                                                                |
| ----------------------- | --------------------------------------------------------------------- |
| `bun run check`         | Contract checker, Svelte/TypeScript, and Go vet passed                |
| `bun run test`          | 111 JavaScript tests and all Go packages passed                       |
| Shared contract corpus  | 87 cases passed; no schema changes were needed                        |
| `go test -race ./...`   | All packages passed with race detection                               |
| `bun run test:e2e`      | Eight Chromium tests passed, including the two-device browser journey |
| `bun run build:all`     | Six OS/CPU targets cross-built                                        |
| `bun run pack:local`    | Seven local tarballs generated                                        |
| `bun run test:packages` | npm, pnpm, and Bun isolated installs and both aliases passed          |

Screenshots were inspected at desktop and 390-pixel mobile widths. These checks
are not a comprehensive assistive-technology audit or support claim for every
browser. UI domain rules remain in Go; platform file/Git behavior still needs
native Windows/macOS/ARM CI. Cross-builds are not native verification. CI targets
Node.js 24; this local run used Node.js 26.

No real GitHub account change/login, repository creation, remote setup, network
push, package publication, or project commit was performed. The full browser
journey uses local remotes and injected GitHub responses, not a live GitHub
account. No ordinary project dependencies/scripts were installed or run.

## Next phase

Phase 9 verifies the complete automation surface: machine-readable discovery,
plans, revisions, stale/error handling, selected batches/retry, exit codes,
completion, and non-interactive behavior. Update functionality and first public
distribution remain phase 10 and require their own verification/publication scope.
