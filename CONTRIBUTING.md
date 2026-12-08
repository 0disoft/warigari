# Contributing

Warigari is being developed under the MIT license. Contributions are accepted
under that same license. Do not add secrets, tokens, private project catalogs,
or machine-specific paths to examples.

Read the [requirements](docs/requirements.md), [architecture](docs/architecture.md),
and [development plan](docs/development-plan.md) first. Keep changes scoped to an
identified phase and update its evidence when the exit criteria actually pass.
Documentation and public interfaces use English.

## Development checks

```sh
bun install --frozen-lockfile
bun run check
```

The JSON schemas are the structural source of truth. Semantic rules and their
shared fixtures complete the contract where JSON Schema cannot express graph,
path-collision, or reference constraints. Update schemas, documentation, and
tests together. An incompatible public contract change requires a version
decision; never discard an unknown field during a write.

The runtime uses Go 1.27, Cobra, Svelte 5, TypeScript, and Vite. Do not
add a parallel Node.js domain implementation. The phase-1 JavaScript checker is
a contract oracle for examples only; the native Go validator runs the same corpus.

Tests that create repositories or move folders must use temporary directories.
Live GitHub operations are opt-in and require an explicitly selected disposable
test repository. Publishing remains separate from local checks.

Run `bun run build` before `bun run test:e2e`. The browser suite builds a
`warigari_e2e`-tagged Go fixture with current embedded assets and exercises two
independent devices through the real HTTP/application core. Only external GitHub
responses/transport are replaced with disposable local remotes. Production has
no fixture override; package builds target only `cmd/warigari`. Do not replace
core responses with browser mocks to establish the restoration exit scenario.

`bun run test:automation` runs the phase-9 external-process audit; it is included
in `bun run test`. Build current native assets first. It validates advertised
schemas and exit codes, uses only explicit temporary roots/local bare remotes,
and builds the test-only transport fixture for CLI-only catalog scenarios.
Output evidence is `dist/automation-smoke.json`. Keep the checked-in example
client tested and free of duplicated domain policy or automatic mutation retries.

For the ZIP upgrade acceptance test, keep the previous v1.2.1 archive and its
`SHA256SUMS` under `dist/release/1.2.1`. Build the new archives with
`bun run release:local`, then point `WARIGARI_RELEASE_FIXTURES` to the absolute
`dist/release` directory and run:

```sh
go test ./internal/application -run '^TestArchiveUpgradeWithReleaseZIPs$' -count=1 -v
```

The test selects the native ZIPs, verifies their manifests, serves release
metadata and the candidate archive on loopback, and exercises the installer
against a temporary installation. It checks a rejected digest before replacing
the executable and then verifies both an existing checkout and an empty root
through a reviewed restore profile. It requires no GitHub account or hosted CI.
