# Phase 7: catalog synchronization and second-device restoration

Implemented on 2026-11-17. This phase adds manual portable-catalog transport and
per-device restoration to the phase-6 Git services. Metadata acceptance and
physical application are separate recorded outcomes. Nothing was published.

## Delivered behavior

The common Go core connects an existing private GitHub repository or explicitly
creates one, previews manual upload/download, performs stable-ID three-way merge,
records explicit conflict decisions, and pushes one catalog commit without force.
CLI and authenticated local HTTP use the same services. The bundled UI adds a
manual synchronization panel, connection/create previews, conflict choices,
local-root attachment, pending placement/clone previews, orphan choices, and
transfer history. Complete navigation and a browser-tested two-device product
journey remain phase 8; this phase does not claim that full UI exit criterion.

The synchronized content is only `catalog.json`: shared workspace/category/repo
IDs, names, parent relationships, GitHub identities, and scan policy. Roots,
bindings, credentials, Git caches, journals, quarantine, and uncommitted files
stay local. No automatic synchronization or transfer of arbitrary folder contents
is implemented. Project worktree contents arrive through separately selected Git
clone operations, using phase-6 guarded staging and partial-batch recovery.

## Connection and private transport

Explicitly select an authenticated account first. API operations use gh; Git
transport uses existing Git credentials or SSH agents. Before each transport,
Warigari verifies the selected/active account, canonical GitHub repository
identity, and private visibility. Upload additionally requires confirmed write
permission. Errors never imply that a repository is absent. Account selection
does not guarantee that an SSH agent or Git helper uses the same identity.

`sync connect` captures a repository, explicit branch (default `main`), and local
HTTPS/SSH preference. A missing selected branch in a nonempty repository is an
error; choose its actual branch. A completely empty repository can receive its
first catalog upload. `sync create --plan` previews private creation, rather than
saving an ordinary applicable plan. A separate confirmed execution uses the
phase-6 durable creation intent and then connects. Creation never automatically
uploads a catalog. Uncertain creation is not blindly repeated.

Reconnecting the same repository and branch preserves its accepted baseline,
including when changing account or transport. Explicitly switching repository
or branch starts a new baseline comparison. Connecting alone does not accept a
remote catalog or place folders.

The private transport cache is `sync-cache/objects.git`, a bare object database
outside project roots. Remote files are never checked out. Catalog reads use
Git tree/blob inspection; upload uses `read-tree`, `hash-object --no-filters`,
`update-index`, `write-tree`, and `commit-tree`. Command-local configuration
suppresses hooks, fsmonitor, signing, and external attributes for this cache;
initialization uses an empty template. No global Git configuration is edited.
Only the `catalog.json` tree entry changes; unrelated paths and modes remain in
the parent tree. An existing catalog must be a regular non-executable blob and
must pass strict validation. Symlink/tree/executable entries, unreadable data,
unknown versions/fields, and a disappeared previously accepted catalog block
writes rather than being replaced with defaults.

## Baselines, merge, and conflicts

Each transfer captures local catalog/settings revisions, the last accepted
remote catalog, the observed branch head, and the validated remote catalog.
Comparison uses stable IDs and portable fields, never line-oriented Git merge.
Unchanged fields follow the changed side; independent changes combine. Scan
policy and GitHub identity are each atomic fields. Concurrent field changes and
delete-versus-modify are explicit conflicts with `keep-local` or `use-remote`.
No decision is selected implicitly by `--yes`.

The merged graph must remain valid. Missing parents, ownership edges, category
cycles, and sibling collisions produce an explicit structural conflict choosing
the complete local or remote catalog; entities are not silently dropped to make
the graph pass. Structural decisions can follow field decisions in a new plan.
Conflict IDs are deterministic for their captured values; stale/unknown decisions
are rejected. Resolution creates a fresh plan, not an edit to a past receipt.

The local snapshot stores the **contents** of the baseline as optional
`syncBase`, in addition to the existing accepted hash and `git:` revision.
Accepted baseline content must match its hash; a missing baseline for an accepted
revision blocks writes. Catalog, local settings, baseline, and durable acceptance
receipt publish through the same metadata WAL transaction. Download stores the
observed remote as baseline, preserving unpublished local deltas. Upload stores
the merged pushed catalog as baseline. Downloading again therefore cannot
mistake a preserved local edit for an acknowledged remote change.

## Guarded upload, interruption, and cancellation

Application rechecks local revisions and the observed remote head/catalog before
acceptance. Upload constructs one commit with the captured remote parent and
records its SHA **before** ordinary explicit-branch push. A concurrent remote
update causes a stale-plan error or normal non-fast-forward rejection. Nothing
is forced; rejected upload leaves accepted metadata and baseline unchanged.
Even an unchanged catalog currently creates a same-tree catalog commit; no-op
commit suppression is not implemented.

A private cache OS lock serializes transport without holding the global metadata
writer lock during network I/O. Durable running/interrupted sync evidence blocks
new folder, settings, Git, and sync mutations. Operation inspection reads typed
journals; it does not automatically replay transport. The plan's `ready` state
describes its prepared draft, while operation history owns execution outcome.
Running evidence can survive process loss; explicitly inspect/reconcile or stop
it before another mutation.

An uncertain push retains its recorded commit. `operation resume` verifies that
this commit is reachable from the selected remote branch and completes only the
matching local acceptance; it never pushes again. A recorded commit absent from
the branch stays unresolved. An interrupted upload without a recorded commit
requires stopping and a fresh comparison. Metadata-WAL recovery can complete an
already accepted exact receipt without contacting or writing the remote again.
Repeated completed execution IDs return their recorded result; reusing an ID
with different content is rejected.

Cancellation signals an active owner and keeps its guard until the worker stops.
Local acceptance checks cancellation again under the metadata lock. A push may
already have happened; stopping does not roll it back. Uncertain work may remain
interrupted and require an explicit second stop after the worker exits. A stopped
transfer is never resumed; compare current local/remote state with a new request.
No distributed transaction or exactly-once network guarantee is claimed.

Private plans, operation journals, baselines, and staged blobs are retained for
inspection; no automatic pruning is implemented. Each subprocess has the
phase-6 two-minute deadline and 1 MiB stdout/stderr bound, so remote catalogs
larger than that bound are rejected. These are per-command bounds, not a total
transfer-time or Git-object-storage quota. Git credentials, helpers, and SSH
configuration remain the user's trusted local environment.

## Second-device roots, placement, and clones

On a new device, connect and download **before** creating an unrelated local
workspace if the goal is to restore A's IDs. Shared workspaces can exist without
a local root. `workspace attach` assigns an existing absolute directory to one
of those IDs, with normal non-overlap and application-data exclusions. It neither
creates a second shared workspace ID nor copies another device's root.

`sync status` lists rootless workspaces, pending placements, and retained local
orphans. It checks bound native directory identities without contacting GitHub.
`workspace reconcile` is a read-only desired/actual report. Physical restoration
is explicitly planned per entity:

- `category place` creates a missing category or moves its verified existing
  binding to the currently accepted desired path. Place parents first.
- `repo place` relocates an existing verified binding. A missing repository needs
  explicit clone selection or explicit binding of an existing copy.
- `repo clone --repo ID` supports repeated IDs or explicit `--all`, with the
  phase-6 maximum of 128, bounded scheduling, per-item outcomes, and selective
  retry. The sync UI previews missing clones individually; full batch UI remains
  in the Git panel. Unselected repositories stay uncloned.

Accepted category changes retain stable IDs. Existing bindings continue to show
actual paths until a move succeeds; moving a category checkpoints descendants.
Occupied destinations, changed identities, unsupported structures, and stale
plans block the selected step. A physical move failure never rewrites the accepted
catalog as though the move had succeeded. Standard explicit placement conflict
resolution and journal resume/cancel remain available. No bulk all-folder
relocation is hidden inside download or `workspace reconcile`.

Remote removal leaves actual bindings orphaned, including when the entire shared
workspace is removed. Roots and files remain. `orphan remove` requires a selected
entity and local keep-files/quarantine policy in non-interactive use. Unknown
repository risk needs acknowledgment before quarantine. Original workspace
metadata and binding identity come from owned sync-plan history, not guesses by
path or remote URL. Missing evidence blocks the action. Removing the last orphan
of an absent shared workspace can drop that local association, preserving the
root and files. No permanent deletion occurs.

Quarantine uses the existing no-clobber file journal. Explicit restoration can
restore the original workspace shell, catalog subtree, and native binding at its
verified root. This re-addition becomes a local catalog change for a future
manual upload. Occupied restoration destinations remain protected.

## CLI walkthrough

Replace every placeholder with an exact ID returned by the previous response.
Planning and applying use distinct request IDs. All commands also work as
`warigari`; checkout development uses `bun run cli` in place of `wrgr`.

```sh
# Device A: existing catalog, already scanned/organized
wrgr auth status --json
wrgr auth select --account developer --yes --json
wrgr sync connect --repository developer/warigari-catalog --branch main --plan --json
wrgr plan show plan_<uuid> --json
wrgr plan apply plan_<uuid> --json --non-interactive
wrgr sync upload --plan --json
wrgr plan apply plan_<uuid> --json --non-interactive

# Alternative: preview, then explicitly create and connect a private repository
wrgr sync create --owner developer --name warigari-catalog --plan --json
wrgr sync create --owner developer --name warigari-catalog --yes --json

# Device B: independent metadata profile, different existing local root
wrgr auth select --account developer --yes --json
wrgr sync connect --repository developer/warigari-catalog --plan --json
wrgr plan apply plan_<uuid> --json
wrgr sync download --plan --json
wrgr plan apply plan_<uuid> --json
wrgr sync status --json
wrgr workspace attach --workspace ws_<uuid> --root /absolute/existing/projects --plan --json
wrgr plan apply plan_<uuid> --json
wrgr workspace reconcile --workspace ws_<uuid> --json
wrgr category place cat_<uuid> --workspace ws_<uuid> --plan --json
wrgr plan apply plan_<uuid> --json
wrgr repo clone --workspace ws_<uuid> --repo repo_<uuid> --plan --json
wrgr plan apply plan_<uuid> --json

# A later accepted layout change, explicit conflict, or local orphan decision
wrgr repo place repo_<uuid> --workspace ws_<uuid> --plan --json
wrgr plan resolve plan_<uuid> --conflict conflict_<uuid> --choice use-remote --json
wrgr plan show plan_<new-uuid> --json
wrgr orphan remove repo_<uuid> --workspace ws_<uuid> --keep-files --plan --json --non-interactive
wrgr orphan remove repo_<uuid> --workspace ws_<uuid> --quarantine --acknowledge-risk --plan --json
wrgr operation list --json
wrgr operation show op_<uuid> --json
wrgr operation resume op_<uuid> --json
wrgr operation cancel op_<uuid> --json
```

`sync connect/upload/download` support saved `--plan`, unstored `--dry-run`, or
explicit direct `--yes`. Synchronization is global; omit `--workspace`. Root
attachment, placement, and orphan removal are workspace-scoped. Windows roots
use native absolute syntax such as `C:\Projects`. `schema` and version capability
metadata distinguish implemented commands from planned upgrade behavior.

## Verification

Locally verified on Linux amd64, with disposable workspaces and bare remotes:

| Check                   | Result                                                   |
| ----------------------- | -------------------------------------------------------- |
| `bun run check`         | Contract checker, Svelte/TypeScript, and Go vet passed   |
| `bun run test`          | 111 JavaScript tests and all Go packages passed          |
| Shared contract corpus  | 87 cases passed in Go and development checker            |
| `go test -race ./...`   | All packages passed with race detection                  |
| `bun run build:all`     | Six OS/CPU targets built                                 |
| `bun run test:e2e`      | Seven Chromium tests passed; desktop/mobile inspected    |
| `bun run pack:local`    | Seven local tarballs generated                           |
| `bun run test:packages` | Isolated npm, pnpm, Bun installs and both aliases passed |

Go integration tests cover two isolated devices with different roots, selected
and partially failed clones with selective retry, category relocation preserving
B's uncommitted content, occupied destinations, field/structural conflicts,
independent edits, delete-versus-modify, cycle rejection, orphan retention,
keep-files/quarantine/restoration including an absent workspace shell, unrelated
remote file preservation, rejected racing push, lost push reply, metadata-WAL
interruption, active cancellation, missing baseline/catalog, unknown journals,
and unsupported remote schema preservation. Authenticated HTTP tests use the
same core to preview/create/connect/upload and verify durable request replay.

Browser coverage uses the actual embedded UI for empty manual sync status,
connection form validation before account selection, safe failure without state
creation, and desktop/mobile layout. It does **not** exercise a real browser
A-to-B GitHub synchronization journey. Positive two-device transport/restoration
is verified by Go using local bare remotes and injected gh responses. Runtime
has no arbitrary-URL override; test injection is Go-only.

No real GitHub account switch/login, repository creation, remote setup, network
push, package publication, or project commit was performed. Native hosted
Windows/macOS/ARM tests and live GitHub integration remain pending. Six
cross-builds are not native verification. Local Node.js is 26.13.1; CI targets
Node.js 24. Metadata backup is not filesystem rollback, and external tools are
not universally isolated by Warigari's application locks.

## Next phase

Phase 8 completes the local web UI and adds the full browser-tested first-setup,
scan, upload, and second-device restoration journey. Phase 9 audits the complete
automation contract. Update notification and `wrgr upgrade` remain phase 10.
