# Phase 9: verify the full automation contract

Implemented on 2026-11-17. External processes now verify discovery, plans,
application, conflicts, Git partial results, selective retry, and two-device
restoration without scraping display text or using browser/HTTP test clients.
The same Go core still owns validation and effects. Documentation remains English.
Nothing was published.

## Delivered interface

`wrgr` and `warigari` retain the existing flag interface and add:

```sh
warigari schema --json --non-interactive
warigari request --file request.json --json --non-interactive
warigari request --file - --json --non-interactive
```

`request` reads exactly one version-1 application request from an ordinary file
or explicitly selected stdin, limited to 64 KiB. It rejects unsupported versions,
unknown/duplicate fields, invalid scopes, invalid IDs, and extra JSON documents.
The existing request schema and shared dispatcher are used; there is no parallel
JavaScript domain engine, shell runner, arbitrary Git argument endpoint, model
API, or recursive request transport. A wrapper `--workspace` or `--request-id` is
rejected because the document owns those fields. Structured login never starts
an interactive browser flow.

Execution of direct mutations requires explicit `--yes`. Planning/dry-run and
already explicit saved-plan/operation selections do not need it. Confirmation
never supplies a removal policy, conflict decision, repository selection, root,
or revision. Missing choices remain errors. The bridge does not retry requests.

`schema` now advertises an `automation` descriptor with request/result schema
URIs, the stdin invocation, byte bound, and confirmation/identity rules. Command
metadata includes supported `requestModes`, `executionConfirmation`,
`replayPolicy`, and output-schema references by mode where available. Scripts can
use argument names directly from schemas instead of translating `categoryId` or
`parentId` to transport-specific flags. Only `implementedCommands` identifies
available capabilities; a command specification alone does not promise runtime
support. `request`, completion, and UI startup remain CLI-specific transports.

The dependency-free [example client](../examples/automation-client.mjs) uses
argument arrays and explicit JSON stdin. It preserves unsuccessful outcomes and
exit codes for inspection, leaves confirmation to its caller, and never retries
unknown outcomes automatically. Its tests execute real native processes. See the
[automation guide](automation-guide.md) for the recommended workflow.

## Audit findings and fixes

1. Several CLI failure paths discarded a valid parsed `--request-id`. Responses
   now retain it, including early flag/confirmation errors. A strictly parsed JSON
   request with a valid ID keeps that correlation even when its command contract
   is invalid. Unreadable, oversized, ambiguous, or invalid-ID input gets a fresh
   response ID; malformed input is never partially executed.
2. JSON removal could use the interactive keep-files default if
   `--non-interactive` was omitted or explicitly false. JSON mode now always uses
   non-interactive safety, so removal requires a policy even with `--yes`.
3. Some global commands ignored `--workspace`; selected clone ignored name/category
   overrides without `--github`; status accepted an unused concurrency flag.
   These combinations now fail before I/O. Application request schemas also reject
   irrelevant global workspace selection, preserving the established optional
   workspace match for `plan show/apply/cancel/resolve`.
4. Login could launch from a non-terminal stdin. Native terminal checks now guard
   the delegated interactive command on Linux, macOS, and Windows. JSON, structured
   requests, explicit non-interactive mode, and non-terminal input return terminal
   login instructions with `AUTH_REQUIRED`, without reading unexpected input.
5. Completion scripts registered only the long alias. Generated Bash, Zsh, Fish,
   and PowerShell scripts now cover both aliases. Raw internal completion remains
   its shell protocol; requesting that internal protocol with JSON returns one
   structured error. `completion SHELL --json` returns the script in an envelope.
   Invalid JSON boolean syntax still produces a structured argument error.
6. Real Git partial results stored typed items under `data.items`, while the original
   result schema required only legacy top-level items. The schema now validates
   the actual durable Git batch and partial-file operation evidence, while keeping
   legacy examples compatible. Mixed successful/cancelled items are representable.
   A file partial result exposes its operation ID and unapplied/physical-change
   evidence; it does not fabricate repository batch items.
7. An interrupted sync result could exit with its network error's class instead
   of 130. Shared exit-code logic now gives partial status precedence 6 and
   cancelled/interrupted precedence 130, regardless of the underlying diagnostic.
   Every cataloged error is checked against its documented exit class.
8. Resolution requests could carry unused placement fields with local/remote/skip
   decisions, or repeat a conflict ID with different choices. These now fail
   schema/semantic validation. `choose-placement` needs an explicit placement
   field. The Go validator and development corpus enforce the same rules.
9. Result-output write failures previously looked successful. JSON output failure
   now returns I/O exit 5 with a sanitized diagnostic. Broken readiness output also stops the foreground server instead of leaving
   it running without a usable launch response. A broken output stream cannot
   contain a complete envelope; it is an explicitly documented transport failure.
   A command whose known result completed before cancellation retains its result;
   UI server shutdown keeps the existing readiness/exit-130 convention.

## Output contracts and replay boundaries

New schemas describe public plan previews, mutation receipts/results, aggregate
Git status, and local synchronization status. Plan list/show/resolve, workspace
and file mutation outcomes, Git work, sync transfer, and placement reporting now
advertise mode-appropriate output references. The external client compiles the
schemas returned by the executable and validates applicable success payloads.
All invocations validate the envelope and process exit, including partial failure.

Schema/capability metadata, specialized account/recovery metadata, and some
introspection replies remain command-specific API-v1 objects where no payload
schema is advertised. They are not falsely labeled as one of the typed execution
journals. The automation descriptor, command modes, policy values, and every
advertised output-schema pointer are checked for drift. This phase does not claim
that arbitrary response data is covered by an unrelated schema.

Replay policy is explicit rather than a universal exactly-once promise:

- Local metadata/file mutations, Git batches, catalog transfers, and private
  creation keep durable outcomes or uncertainty evidence. Preserve the original
  command/body/request ID to inspect known execution; changed content is rejected
  where durable request identity owns that operation.
- Saved plan/operation selections also carry their own IDs. Reapplying completed
  work does not authorize a new selection, remote write, or filesystem action.
- Account selection is an explicitly confirmed idempotent setting, not a
  request-ID ledger for arbitrary historical account changes. Scan/status can
  produce new observations. Recovery is guarded by the exact previewed byte
  digest, rather than a universal mutation replay receipt.
- Cancellation, partial filesystem work, and network effects are not rolled back.
  Inspect journal state after an uncertain transport; do not infer that a missing
  reply means no effect occurred. Interrupted push recovery never re-pushes.

API/schema versions remain 1. New metadata, commands, and output schemas are
additive. Ignored/ambiguous inputs now fail fast, and the result schema accepts
actual existing durable partial payloads; field meanings and error-code classes
were not reassigned. Runtime capability metadata reports phase 9.

## Verification

Locally verified on Linux amd64 with Go 1.27.4, Node.js 26.13.1, and Bun 1.4.4:

| Check                     | Result                                                                             |
| ------------------------- | ---------------------------------------------------------------------------------- |
| `bun run check`           | 113 contract checks, Svelte/TypeScript, and Go vet passed                          |
| `bun run test`            | 129 JavaScript tests and all Go packages passed                                    |
| Shared contract corpus    | 99 cases passed in Go and development checker                                      |
| `bun run test:automation` | Five external-process automation scenarios passed; also included in `bun run test` |
| `go test -race ./...`     | All packages passed with race detection                                            |
| `bun run test:e2e`        | Eight Chromium tests passed                                                        |
| `bun run build:all`       | Six OS/CPU targets cross-built                                                     |
| `bun run pack:local`      | Seven local tarballs generated                                                     |
| `bun run test:packages`   | Isolated npm/pnpm/Bun installs, both aliases and structured stdin passed           |

The automation scenarios cover every implemented command's JSON help and invalid
flag path, correlation/redaction, four completion scripts and real dynamic
completion, bounded strict stdin/files, dry-run persistence, replay/reuse,
confirmation/removal safety, stable IDs through relocation, occupied conflict
resolution, stale-plan rejection despite `--yes`, real partial local pull,
operation inspection/selected retry, and schema-driven two-device private-catalog
transport with explicit conflict/orphan choices. The checked-in client is exercised
as a separate consumer. Sanitized evidence is written to
`dist/automation-smoke.json`; it contains command/status/exit traces, not tokens,
local catalog contents, or private credential data.

Go tests additionally use a reader that panics on unexpected reads, cancelled
contexts, failing result/readiness/completion writers, every error-code class, and real transport/core
recovery fixtures from earlier phases. Browser regressions continue to verify
shared-service UI behavior. Bash completion is syntax-checked on the local Linux
host; generation/query checks do not establish runtime compatibility for every
Zsh/Fish/PowerShell installation.

No real GitHub login/account change, repository creation, remote setup, network
push, project commit, or package publication was performed. All mutated roots and
bare remotes were temporary. Canonical GitHub sync transport uses the development-
only Go adapter fixture; production has no fixture override or arbitrary-URL
switch. Native hosted Windows/macOS/ARM and live GitHub checks remain pending;
cross-builds are not native verification. CI targets Node.js 24; local tests used
Node.js 26. There is no live external LLM/model integration test; the verified
integration boundary is its dependency-free process/JSON protocol.

## Next phase

Phase 10 implements update discovery/notification, installation-manager detection,
`wrgr upgrade`, migration/coordination checks, and first distribution preparation.
Publishing packages, creating releases, or pushing remotes still requires a
separate explicit request.
