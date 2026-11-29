# Phase 6: GitHub authentication and repository work

Implemented on 2026-11-17. This record supersedes earlier statements that Git
transport, upstream counts, and Git operation execution are unavailable. Catalog
synchronization remains phase 7; this phase does not upload or download catalogs.

## Delivered behavior

The shared Go core now exposes system Git status, clone, fetch, fast-forward-only
pull, ordinary upstream push, captured batch selections, bounded scheduling,
durable per-item outcomes, cancellation, and explicit selective retry. CLI and
bundled UI call these same services. No project dependencies or scripts are
installed automatically, and no commit, stash, reset, clean, rebase, force push,
branch switch, or conflict repair is offered.

GitHub setup provides Git/SSH/gh executable diagnostics, explicit authentication
inspection, delegated interactive terminal login, explicit account selection,
bounded private repository listing, and explicit private repository creation.
Existing Git credentials or SSH agents own Git transport; gh owns API credentials.
Warigari stores account selection and redacted evidence, never tokens.

## Status and freshness

`repo status` reports branch, configured upstream, HEAD, worktree dirtiness,
incoming/outgoing counts, observation time, last successful fetch time, and
freshness/error state. Counts compare HEAD with local upstream tracking refs.
Omit repository IDs or use `--all` to inspect the entire workspace. An explicit
list of repository IDs can contain up to 128 entries.
Reading status does not contact the remote. Counts without a recent Warigari
fetch are stale; a successful fetch establishes a five-minute freshness window.
That window is a local observation age, not proof the remote has not changed.

Detached HEAD, missing/unavailable upstream, unavailable HEAD (including an
unborn repository), invalid binding, and inspection errors are distinct outcomes.
Unavailable counts are null, never fabricated zeros. Cached mode does not run
Git; an absent cache stays unavailable and a returned cache is explicitly stale.
Old observations can remain stale with their error and fetch timestamp when
fresh inspection fails. Totals separate repository, known, and unknown counts;
known totals can include stale observations and are labeled accordingly.

Cache files live under private `git-status/`, include native directory identity,
and are not part of catalog/local-setting revisions. A replaced directory cannot
reuse another clone's cached status. Cache schema/version errors are preserved
and block cache publication. Status reads may update this private cache and may
reconcile existing metadata evidence; they do not fetch or change working files.
Quarantine remains conservative: it still requires unknown-risk acknowledgment
for repository subtrees rather than trusting a possibly stale status cache as
permission for removal.

## Git operations and guardrails

Every mutating repository request supports a saved plan or an unstored dry run.
Planning captures explicit repository IDs, workspace/device/revisions, root and
native binding identity, relevant Git evidence, HEAD/upstream, destination parent
identity, and public actions. Applying reconstructs the plan before execution.
Unknown/modified plans, changed settings, changed observations, and mismatched
workspace/device are rejected. A batch can contain a visibly blocked item while
independent items remain runnable; it never hides that item's failed result.

Existing work uses an explicitly verified ordinary repository binding. Linked
worktrees, submodule administration, external object stores, linked Git
administration, known Git locks, and in-progress operations are blocked.
Repositories without an ordinary configured named upstream remote return an
explicit error; Warigari never guesses or creates an upstream. Fetch in this
phase also requires that upstream, including an attached branch.

Pull rejects tracked or untracked working changes. It refreshes remote tracking
state, verifies the captured branch/HEAD/upstream again, rejects divergence, and
uses explicit fast-forward-only, no-rebase, no-autostash options. Command-local
configuration also disables pull/merge/rebase autostash even if user defaults
enable it. Push refreshes observations, rejects divergence, and explicitly pushes
the captured commit to the configured upstream branch without forcing or
following unrelated tags. It never sets an upstream implicitly. Git may reject a
race with another remote update; that rejection remains an item failure.

Git executes as bounded argument arrays without a shell. Raw Git/GitHub stdout,
stderr, remote URLs, and credential values are withheld from public errors.
Failure classification distinguishes authentication, network, dependency,
divergence, and generic Git errors where supported by evidence. Unknown failures
remain generic; Warigari does not pretend to recognize every server's wording.
Credential helpers, filters, hooks, SSH configuration, and Git's own behavior
remain owned by the user's trusted Git setup. Git environment overrides and
interactive credential prompting are disabled for automated work; SSH uses
batch mode. No global Git configuration is changed.

## Clone placement and interruption

Clone accepts selected existing catalog IDs or an explicit canonical GitHub
`owner/repository` with optional directory/category and HTTPS/SSH transport. A
local-only catalog repository cannot be cloned. An occupied destination or an
existing binding is never adopted or replaced. Destination categories must be
registered, verified, and already at their intended placement.

Clone downloads into an exclusively created directory under `.warigari/clones`.
The directory name uses 32 hexadecimal characters derived from the operation
and repository IDs to keep Git for Windows staging paths short. Recovery also
recognizes the earlier nested staging layout. The directory's native identity
is saved before transport. After GitHub identity
verification, placement uses the phase-5 native no-replace rename, followed by
catalog/binding publication. An empty existing destination is still occupied.
Failed stages remain preserved for inspection; there is no automatic deletion,
clone overwrite, or partial-stage reuse. Ordinary worktree contents arrive only
through Git clone, not through catalog synchronization.

A process interruption after native placement but before metadata publication is
reconciled from the saved identity and actual destination. Operation inspection
can complete that binding without another download. An unresolved observed clone
placement blocks folder/settings mutations. Explicit clone retries preserve the
new repository's stable catalog ID and use a fresh owned staging operation.
Unplaced failed stages remain local evidence, excluded from discovery and future
catalog synchronization.

## Batches, concurrency, and recovery

A mutation selects repeated `--repo ID` or explicit `--all` (1–128 repositories).
Selection is captured before execution. Default concurrency is 4, configurable
from 1 to 16. An operation journal reserves each selected identity/path under the
metadata lock; another batch cannot mutate overlapping selections. A per-operation
OS lock distinguishes an executing process from interrupted durable evidence.
Independent Git batches can execute without holding the global metadata lock
through network work. Folder/settings mutations are blocked during active or
interrupted Git work, avoiding movement underneath a running process.

Each item records pending/running and its succeeded/failed/cancelled outcome,
with sanitized error and observed status. Completed work stays completed when
another item fails. Mixed results return `partially-succeeded` and exit code 6.
Cancellation preserves completed work and identifies items that did not run.
Each subprocess has a two-minute limit and a 1 MiB stdout/stderr bound. POSIX
cancellation terminates the process group; Windows requests process-tree
termination with the system taskkill executable. Native Windows behavior remains
pending CI; detached external helpers are not a universal termination guarantee.

`operation list/show` exposes file history and a separate `gitOperations` collection.
A Git operation's view is the typed Git batch, identifiable by its format. The
file-operation view remains compatible. Running evidence with no live operation
lock is shown as interrupted. Reads do not replay Git commands. `operation cancel`
requests cancellation of a live operation or explicitly stops abandoned evidence,
and reconciles any completed clone placement. `operation resume` continues only
file work; Git requires status inspection and an explicit fresh retry plan.

`operation retry ID --repo FAILED_ID` accepts only selected unsuccessful items,
never successful or newly discovered items. It creates a fresh plan rather than
silently rerunning the original batch. Unknown push/fetch outcomes must be
inspected first; Git/network work cannot provide exactly-once remote effects
across process loss. Repeating a completed execution request or plan returns its
recorded result. Different content with the same execution ID is rejected.
Unknown versions/fields or malformed journals block mutations instead of being
normalized away. There is no distributed rollback or automatic background retry.

## GitHub account and repository setup

`auth status` parses gh's authentication metadata into a whitelist of login,
active/authenticated state, and reported credential source (keyring, file,
environment, unknown). It does not read token values or infer secure storage when
gh does not report it. `auth login` delegates an interactive visible terminal
flow to `gh auth login --hostname github.com --web`; CLI JSON and non-interactive
calls return instructions with `AUTH_REQUIRED`; HTTP returns terminal instructions. The UI displays terminal login
instructions instead of capturing a device code in HTTP/JSON.

`auth select --account LOGIN --yes` explicitly switches gh's active github.com
account and records the local selection. Listing/creation verify that the active
account still matches; account drift returns `ACCOUNT_CHANGED`. This API account
selection does not claim to override which SSH identity or Git credential helper
Git uses. No authentication files or global Git settings are edited by Warigari.

`github list [--owner LOGIN]` returns up to 100 accessible private repositories,
permissions, and a possible-more indicator. Listing is bounded rather than an
exhaustive inventory; narrow by owner as needed. `github create --owner LOGIN
--name NAME --plan` previews the typed private creation request; a separate direct
`--yes` execution performs it. This preview is not a saved repository-work plan
and is not passed to `plan apply`. Creation always requests private visibility
and validates the returned identity/privacy. No repository content is pushed.

A private creation intent is persisted before the API call. A repeated completed
request returns its known result. An uncertain/pending creation request is not
replayed: inspect GitHub first before choosing a new request. No failure is
interpreted as proof a repository does not exist. Connecting this repository to
catalog synchronization remains phase 7.

## CLI and local UI

```sh
wrgr auth status --json
wrgr auth login
wrgr auth select --account developer --yes --json
wrgr github list --owner developer --json
wrgr github create --owner developer --name private-project --plan --json
wrgr github create --owner developer --name private-project --yes --json
wrgr repo status --workspace ws_<uuid> --json
wrgr repo status --workspace ws_<uuid> --cached --json
wrgr repo fetch --workspace ws_<uuid> --repo repo_<uuid> --concurrency 4 --plan --json
wrgr repo pull --workspace ws_<uuid> --repo repo_<uuid> --plan --json
wrgr repo push --workspace ws_<uuid> --repo repo_<uuid> --plan --json
wrgr repo clone --workspace ws_<uuid> --github owner/project --category root --plan --json
wrgr plan apply plan_<uuid> --json --non-interactive
wrgr operation show op_<uuid> --json
wrgr operation cancel op_<uuid> --json
wrgr operation retry op_<uuid> --repo repo_<uuid> --json
```

Use actual returned IDs and separate request IDs for planning and applying.
Direct Git mutation requires `--yes`; applying a stored plan is explicit
confirmation. Retry creates a plan; inspect and apply that new plan separately.
`schema` and `implementedCommands` advertise the new surface for LLMs/scripts.

The workspace UI shows branch/upstream, known/unknown counts, freshness/fetch
time, worktree state, selection/concurrency, Git preview/apply, clone placement,
and durable results. Global panels expose Git history, cancellation, explicit
selective retry, account diagnostics/selection, and private listing/creation.
Manual refresh reconciles changes from another client. No event stream or
automatic synchronization is implemented. Full UI navigation remains phase 8.

## Verification

Verified locally on Linux amd64 with disposable data roots and local bare remotes:

| Check                   | Result                                                        |
| ----------------------- | ------------------------------------------------------------- |
| `bun run check`         | Contracts, Svelte/TypeScript, and Go vet passed               |
| `bun run test`          | 108 JavaScript tests and all Go packages passed               |
| Shared contract corpus  | 85 cases passed in Go and the development checker             |
| `go test -race ./...`   | All packages passed with race detection                       |
| `bun run build:all`     | Six OS/CPU targets built                                      |
| `bun run test:e2e`      | Six Chromium tests passed; desktop/mobile evidence inspected  |
| `bun run pack:local`    | Seven local tarballs with licenses/notices generated          |
| `bun run test:packages` | npm, pnpm, Bun isolated installations and both aliases passed |

Tests exercise real local fetch/pull/push, incoming/outgoing changes, dirty and
untracked preservation, divergence, detached/missing upstream, disabled hostile
autostash/rebase defaults, plans/replays/staleness, native binding mismatch,
occupied clone destinations, interruption after clone rename, unknown journals,
partial batches, overlapping leases, bounded independent concurrency, cancellation,
selective retry, and schema-valid CLI/HTTP outcomes. Browser tests cover actual
preview/fetch/result/status and a rejected dirty pull without changing local files.
GitHub account/privacy/creation/replay/redaction tests use injected command fakes.
Clone transport tests map a canonical GitHub source to a disposable local remote;
there is no production arbitrary-URL override.

No real GitHub account switch/login, repository creation, network push, package
publication, or remote setup was performed for this phase. Live GitHub integration
needs a separately explicitly selected disposable repository. Hosted Windows/macOS
and ARM native verification remains pending; cross-builds do not establish native
support. Node.js 24 is configured in CI; local tests used Node.js 26.13.1.
Concurrent external filesystem/branch/config changes are not universally locked
by Warigari's application leases; native Git checks and conservative failures are
the final boundary, not a promise of isolation from uncooperative tools.

## References

- [Git pull options](https://git-scm.com/docs/git-pull)
- [GitHub CLI auth status](https://cli.github.com/manual/gh_auth_status)
- [GitHub CLI account switching](https://cli.github.com/manual/gh_auth_switch)
- [GitHub CLI repository listing](https://cli.github.com/manual/gh_repo_list)

## Next phase

Phase 7 connects or creates the private catalog repository, implements manual
upload/download with baseline-aware entity merge, and plans second-device folder
restoration and selective clone. Upgrades remain phase 10.
