# Phase 1: contracts and design

Date: 2026-11-17 (Asia/Seoul).

Status: complete. Runtime implementation (phase 2) has not started.

## Deliverables

- Accepted requirements with stable IDs and phase traceability.
- Selected Go/Cobra/Svelte/TypeScript/Vite/local-HTTP architecture.
- Authentication, discovery, portable paths, conflict/removal, Git/batch,
  manual synchronization, and upgrade policies.
- JSON Schema 2020-12 for catalog, local state, plans, requests, results,
  Git status, operation evidence, quarantine receipts, and shared definitions.
- Closed command and error catalogs with typed request arguments and exit classes.
- English contributor instructions, MIT license, and ten-phase development plan.
- Inspectable positive/negative examples and development-only validation tests.
- Cross-platform contract CI configuration; actual remote CI execution is pending
  a future GitHub repository and push.

## Validation

The verification command is `bun run check` after `bun install --frozen-lockfile`.
Local results: **75 tests passed, 0 failed**, on Linux amd64 using Node.js
26.13.1 and Bun 1.4.4. The lockfile install passed without changes. Contract CI
is configured for Node.js 24 on Ubuntu, Windows, and macOS, but those hosted
runs have not executed. No native-runtime support claim follows from local
contract validation.

The checked inventory contains 39 accepted requirements, 43 command definitions,
44 stable error codes, 9 JSON schemas, and 62 inspectable cases (21 valid,
41 invalid). Tests also exercise derived placements on POSIX/Windows roots,
pending/orphan bindings, Unicode case folding, traversal rejection, reserved
administrative paths, dependency graphs, truthful batch outcomes, command/error
catalog alignment, requirement traceability, and local Markdown links.

The checker uses Node.js and Ajv in development only; the future Go runtime must
pass the same examples. Contract checks do not access GitHub or mutate project
folders. Schema/semantic evidence is deliberately separate from later native
I/O, transport, and recovery integration tests.

## Deliberate boundaries

At the end of phase 1, no published package, executable CLI, UI server, GitHub
repository, authentication flow, scanner, filesystem move/delete, Git runner,
or synchronizer existed. Later runtime progress is recorded separately in the
[phase-2 record](phase-2.md). No user's existing Workduck checkout or project
catalog was modified.

Native filesystem identity/link/race checks, strict byte-level JSON parser
limits, canonical serialization/hash golden tests, real journal publication,
Git transport, and platform artifacts are exit evidence for later phases.
The API's envelope and request argument shapes are specified now; per-command
result payloads and SSE event schemas are extended with their implementations.

Before publishing, recheck package-name availability and set the actual upstream
repository/module identifiers. A registry 404 is not a name reservation.
