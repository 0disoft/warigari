# Phase 2: execution skeleton and platform packaging

Date: 2026-11-17 (Asia/Seoul).

Status: implemented and locally verified. Hosted native CI has
not run because no GitHub repository/push has been requested. Cross-compilation
does not establish native Windows, macOS, or arm64 runtime support.

## Delivered surface

- Go 1.27.4 and Cobra 1.10.2 runtime, with package.json as the embedded version
  source and the public command/error/schema catalogs embedded in the binary.
- `version`, `--version`, help, `doctor`, `schema`, and shell completion. Known
  later command groups fail with `FEATURE_UNAVAILABLE`; no catalog or project
  mutation is implemented accidentally as a successful placeholder.
- Shared read-only application services for CLI and local HTTP.
- Bundled Svelte 5 / TypeScript 6 / Vite 8 UI. TypeScript 6 is pinned because
  the current Svelte checker requires a separate compatibility setup for TS 7;
  that complexity is unnecessary for this phase.
- Foreground `ui`, random or selected loopback port, `--no-open`, redacted JSON
  readiness, private one-time launch file, and graceful normal shutdown.
- Single-use bootstrap, session expiry/logout/reload, Host/Origin checks, CSRF,
  rate/request limits, and CSP. The screen is explicit about later features.
- Exact-version npm launcher/platform packages, two equivalent aliases, and
  local tarball packing without lifecycle scripts or first-run downloads.
- MIT project license and preserved third-party runtime/UI notices in every
  installable package.
- Six-target build matrix and native CI configuration; hosted evidence remains
  pending. Scope/package names have not been reserved or published.

## Reproduce locally

```sh
bun install --frozen-lockfile
bun run build
bun run check
bun run test
bunx playwright install chromium
bun run test:e2e
```

Run the workbench from the checkout:

```sh
bun run cli version --json
bun run cli doctor --json
bun run cli ui
```

This does not install aliases into the user's global environment. Package alias
verification uses isolated temporary install prefixes and a loopback registry:

```sh
bun run build:all
bun run pack:local
bun run test:packages
```

The fixture registry serves only locally generated tarballs. The smoke test
does not publish, modify user package-manager settings, or use user global
install prefixes. It runs both installed aliases with only Node's directory on
PATH, excluding Go, Git, gh, and Vite from executable discovery. Test tooling
uses npm 12, pnpm 12, and Bun 1.4.4; production minimum manager versions are not
inferred from those three samples.

## Evidence

Verified locally on Linux amd64 using Go 1.27.4, Node.js 26.13.1, Bun 1.4.4,
npm 12.2.2, and pnpm 12.21.0:

| Check | Evidence |
| --- | --- |
| Frozen dependency installation | Passed without lockfile changes |
| Contract/runtime/launcher JavaScript tests | 85 passed, 0 failed |
| Go tests with race detector | 18 passed (including subtests), 0 failed |
| Svelte/TypeScript checking | 0 errors, 0 warnings |
| Go vet | Passed |
| Chromium end-to-end | 2 passed: bootstrap, refresh/reload/logout, direct-visit recovery, narrow layout |
| Build targets | linux/darwin/windows × amd64/arm64 all compiled |
| Package artifacts | 7 local tarballs: one launcher and six exact-version platform packages |
| Isolated package installations | npm, pnpm, and Bun; both aliases returned the expected version |

The current corpus has 13 schemas and 67 inspectable examples (25 valid,
42 invalid). Implemented result payloads are checked against their schemas.
Real-browser tests also confirm the bootstrap fragment disappears, session
cookie attributes work on loopback HTTP, and browser refresh retains the local
session. HTTP tests cover replay, concurrent bootstrap, wrong Host/Origin,
missing CSRF, expiry/logout, oversized/unknown JSON, and restricted static files.

Screenshots and generated packages live in ignored build/test directories;
reviewable copies can be exported without including launch files or sessions.
The hosted matrix covers all six native runner targets, with Chromium on the
primary Linux/Windows/macOS runners. Those jobs remain unexecuted until an
authorized remote push. No publication or global user installation occurred.

## Remaining boundaries

Phase 3 owns persistent workspaces, roots, bindings, and the Go domain validator.
No workspace directories are created by this phase. GitHub login and Git
execution remain phase 6; catalog transport remains phase 7; upgrades remain
phase 10. The UI opens and diagnoses the runtime; it is not a completed project
manager. No permanent deletion, merge/rebase, or forced Git operation exists.

Windows console/signal behavior, per-user temporary-file ACLs, executable shims,
and browser behavior must be confirmed by the configured native runners before
claiming distribution support. Cross-build success and Linux browser tests are
reported separately from that pending evidence.
