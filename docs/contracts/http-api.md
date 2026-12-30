# Local HTTP contract, API version 1

The local UI is a transport adapter for the same services used by the CLI. This
is not a remotely hosted API or an unauthenticated localhost control port.
Phase 8 implements session/schema discovery, workspace setup, discovery and
registration, classification editing, guarded folder placement, quarantine and
restore, durable operation inspection/resume/cancel, and metadata recovery through
the shared Go dispatcher. Git operations and manual private catalog synchronization
are implemented; event streams remain unavailable.
Explicit file-operation execution can change project placements; preview does not.

## Catalog upload consent

The catalog activity includes an additive `upload` view with a connection
identifier and the worker state. To change the setting, send `connection`
and boolean `enabled` to `PUT /api/v1/auto-upload` with the local session and
CSRF token. Use the observed identifier from the activity to bind the consent
to the current catalog destination. A stale destination returns `PLAN_STALE`.
An upload already admitted to the transfer journal can finish after disabling
the option. The setting stays off until explicitly enabled on each device.

## Session and origin boundary

1. Bind to `127.0.0.1` and reuse the remembered port for this local data profile
   unless a port is specified. Validate the exact Host and print a redacted
   address plus foreground stop instructions.
2. Open a one-time bootstrap URL whose secret is in the fragment, not a logged
   query string. The UI consumes/removes it and exchanges it through the
   bootstrap endpoint for a local session.
3. Use a per-run bootstrap secret, HttpOnly SameSite=Strict session cookie, exact Origin
   checks, and a session-bound CSRF header for mutations. Loopback HTTP requires
   testing cookie behavior on all supported browsers; do not claim TLS/Secure
   semantics that are not actually used.
4. Reject cross-origin access, wildcard CORS, unexpected Host values, replayed
   bootstrap tokens, unauthenticated requests, and leaked session data in logs.
5. Authenticate event streams and close subscriptions when sessions end.

The unauthenticated bootstrap endpoint checks the bootstrap secret, Host, and
Origin and has a bounded attempt policy. Public static assets grant no API
access. Sessions are local and unrelated to GitHub's authentication token.

## Endpoints

| Method/path                                   | Purpose                                                     |
| --------------------------------------------- | ----------------------------------------------------------- |
| `POST /api/v1/session/bootstrap`              | Exchange the one-time local bootstrap secret                |
| `POST /api/v1/session/activity`               | Renew an unexpired session after foreground user input      |
| `GET /api/v1/session`                         | Recover session-bound CSRF information after a page reload  |
| `DELETE /api/v1/session`                      | End this browser session                                    |
| `GET /api/v1/version`                         | Authenticated app/contract versions                         |
| `GET /api/v1/schema`                          | Authenticated command and data schema discovery             |
| `GET /api/v1/auto-sync`                       | Read local catalog workers' activity and opt-in local change signals |
| `PUT /api/v1/auto-upload`                     | Save device-local upload consent for the observed connection |
| `GET /api/v1/archive-update`                  | Read the local application update worker's activity          |
| `GET /api/v1/login-startup`                    | Inspect the current user's matching Windows logon tasks      |
| `GET /api/v1/tool-preferences`                 | Read preferred terminal and editor presets and availability  |
| `PUT /api/v1/tool-preferences`                 | Save preferred terminal and editor presets for this profile  |
| `GET /api/v1/repository-archives?workspaceId=…`  | Look up archived GitHub repositories in one workspace        |
| `POST /api/v1/repository-folder`               | Open or copy the path of a verified repository folder |
| `POST /api/v1/workspace-folder`                | Choose, inspect, or create a workspace folder               |
| `POST /api/v1/commands`                       | Validated read, planning, or execution request              |
| `POST /api/v1/session/jobs`                   | Enable the scoped job cookie using the local session and CSRF token |
| `POST /api/v2/jobs`                           | Accept, start, or inspect a reviewed execution             |

The job endpoint uses the JSON [job request](../../contracts/schemas/job-request.schema.json)
and [job result](../../contracts/schemas/job-result.schema.json) contracts.
Requests require the exact Origin and session CSRF token. Session bootstrap
issues a cookie scoped to the v2 API.

Submit a reviewed intent with `action: submit`. The request ID becomes the job
ID and resubmitting the same intent returns that job. Use `action: run` with
the job ID to schedule execution in the local server. A 202 response confirms
intake or scheduling. Use `action: show` to inspect the job and its result even
after disconnecting. If the worker stops during execution, another run request
marks the job interrupted without replaying the underlying operation. Inspect
the original operation before approving further work.
| `GET /api/v1/operations/{operationId}/events` | Future authenticated SSE progress and outcomes; unavailable |

Use the [request schema](../../contracts/schemas/request.schema.json), explicit
workspace where required, closed command IDs from `commands.json`, and the
same [result envelope](../../contracts/schemas/result.schema.json) as CLI.
The session and automatic sync activity responses include a process-specific
`instanceId`, which lets the UI detect a restart. The activity endpoint reads
the worker's latest state and successful download count, whether a check is
running, the next scheduled check time and up to 12 recent check results for
the UI port. Each result includes start and finish times, a process instance
ID and the observed commit when available. The private UI cache retains the
history across restarts on the same port. Reading activity does not start a
check.

Activity includes the upload state and next attempt, when scheduled. A deferred
check is `waiting`, and an interrupted transfer that needs review is `blocked`.
When local evidence is available, the response identifies the operation and its
recovery phase. `wrgr sync automatic-status` reads a compact view of the same
state through `GET /api/v1/control/catalog-status` with the local control token.

With the `X-Warigari-Observe: 1` request header, the authenticated activity
response can also include a `revisions` object. Its `state`, `files`, `git`,
`sync`, `profile`, and `selection` values are opaque change signals scoped
to the local data directory. Compare values for equality and reread only
relevant views. An unavailable observation omits the object, and a later
successful observation lets the workbench refresh after a missed poll. The
endpoint does not return journal contents or require a separate polling loop.

Archive update activity reports the worker state, known completed and
scheduled check times, and the installed version when a restart is required.
The login startup inspection reads current-user Windows Task Scheduler
logon tasks that match this executable or its recognized windowless launcher.
It checks registration without starting a task. Other startup mechanisms and
platforms may report no match or an unavailable status.
On Windows, the same response may include a `timeline` with the last run time
of a single recognized task and the stages recorded for the latest launcher run.
The task time is reported separately from the launcher's own timestamps. When
the task's latest run is newer than the launcher evidence, the response leaves
the launcher stages unobserved. The local stage list may include process creation,
UI readiness, and the outcomes of the startup and first periodic catalog check.
The existing `ui.check-history` command and its saved format remain unchanged.

The repository folder endpoint accepts an optional fixed action. Omit it or
use `folder` to open the file manager, use `path` to return the verified local
path, and use `terminal` or `editor` to open a supported terminal or VS Code.
All actions resolve the registered workspace and repository binding before
reading or opening a local path.

The archive lookup returns `archivedIds` (repository IDs from the requested
workspace) and `partial` (whether a GitHub owner lookup failed or reached its
result limit). It uses the selected GitHub CLI account with a bounded lookup.

The folder endpoint accepts `workspaceId` and `repositoryId`. It rechecks the
recorded local binding and returns `opened: true` after handing off the folder to
the operating system.

The workspace folder endpoint accepts an `action` of `choose`, `inspect`, or
`create`. Choosing opens a native desktop dialog and returns its `path` (empty
when cancelled). Inspection takes an absolute `path` and optional
`workspaceId` and reports `hasContents` and `writeAccess`. Creation also
takes a single portable `name` and makes one new directory beneath the
specified parent. It rejects an occupied destination, application storage,
and overlapping workspace roots. A workspace is connected through its
separate reviewed root plan.

After editing command modes, scope, or argument schemas in `contracts/commands.json`,
run `node scripts/request-schema.mjs` to regenerate the published request schema.
Arguments are JSON objects, never shell strings. Each command's adapter must
validate its typed arguments before calling application services; command
payload validation is expanded with implementation in later phases.

Requests have `apiVersion`, `requestId`, `command`, `mode`, optional `workspaceId`, and
`arguments`. Read/plan requests complete with a result. Executions can respond
202 with an operation ID and pending data, then provide terminal results from
`operation show` or the event stream. A transport-accepted request does not
establish successful work. HTTP responses use `Cache-Control: no-store`.

Map invalid requests to 400, missing session/auth to 401, denied access/origin to
403, missing resource to 404, conflicts/stale plans to 409, unavailable local
dependencies to 503, unexpected failure to 500. A completed mixed batch can
return HTTP 200 with `ok: false`, `status: partially-succeeded`; clients inspect
the envelope. API-vs-local-auth failures must never expose GitHub secrets.

## Idempotency and future progress

File execution uses an operation ID in durable local state. Repeated application
of the same plan returns its known state/result, not another move or Git push.
Persist request-to-operation associations before execution. Reusing a request ID
with a different body returns `REQUEST_ID_REUSED`. After a lost response, query
the existing operation and reconcile evidence; do not blindly replay writes.

SSE events carry `apiVersion`, `operationId`, monotonic `sequence`, `kind`, and
redacted payload. Progress is advisory; durable operation results and actual
bindings are authoritative. A reconnect can request events after a sequence;
when retention is exhausted, signal that the client must reload the operation
snapshot. Do not describe an implemented SSE event schema until phase 2/8 adds
and tests it.

## Restrictions

No arbitrary filesystem read/write endpoint, unrestricted path argument, shell
execution, credential export, or LAN bind in the first release. Validate local
root changes in the core even when a native-looking folder field supplied them.
Keep asynchronous results scoped to the initiating workspace and request. A
workspace switch cannot apply a late result to a different workspace.

## Phase 2 bounds

The browser session expires after two hours of inactivity. Foreground user input
triggers an authenticated, CSRF-protected activity request. The browser combines
closely spaced events and sends at most one renewal per 15 seconds per tab. A
successful renewal updates both the saved deadline and the existing cookie.
Background polls and automatic catalog sync leave the deadline alone.

Within the idle window the session survives a restart at the same address and
with the same local data profile. An OS user cache stores the hashed cookie
reference, session-bound CSRF token, and expiration. Logging out revokes the
saved session. Opening a launch link with a valid session reuses it with its
current idle deadline.

The launch file is created in a private temporary directory, with mode 0600 on
POSIX, and contains a fragment-based one-time URL. CLI stdout contains
only its path, never the token. An already-open unauthenticated page also handles
the launch fragment without requiring a full reload. Normal foreground shutdown
removes the file; a forced kill can leave a stale private file whose process-bound
token no longer works. On Windows, temporary profile ACL behavior still needs
the native CI evidence; a POSIX mode is not a claim about Windows ACLs.

Requests are limited to 64 KiB and require JSON content type. Bootstrap rejects
replay and rate-limits invalid attempts to eight per minute. Cookies are
HttpOnly, SameSite=Strict, and scoped to `/api/v1`; they deliberately omit Secure
because this loopback service uses HTTP. CSP, no-store, no-referrer, and nosniff
headers accompany responses. Browser tests verify cookie/reload behavior.

## Phase 3 command execution

The HTTP adapter rejects duplicate members and unknown/invalid arguments before
calling the same Go schema/domain validation and transactional persistence as the
CLI. Workspace commands and metadata recovery complete synchronously with HTTP
200 and a result envelope; `mode: plan` returns `status: planned` and a saved plan.
`mode: dry-run` returns an unstored preview. Only implemented commands execute;
other catalog entries return explicit failures.

`workspace.create` takes `{name, root}`; `workspace.select` takes `{}` with an
explicit `workspaceId`; `workspace.set-root` takes `{root}` with that ID.
`plan.apply` takes `{planId}` and checks an optional supplied workspace against the
plan's own workspace. These HTTP execution requests are explicit confirmation;
the UI obtains a stored plan first and exposes a separate Apply plan action.
Revisions, root identity, drafts, and exact actions are revalidated under the lock.

Workspace execution and plan application preserve durable request receipts.
`storage.restore` instead requires `mode: dry-run` to inspect a selected `backupId`,
then `mode: execute` with the same `expectedCurrentDigest` (including explicit null
for absence). The recovery protocol is described in the [phase record](../phase-3.md).
Plan cancellation is idempotent by plan ID. Phase 5 adds durable file-operation status and explicit continuation; event
streams remain unavailable.

## Phase 4 discovery requests

`scan` uses `mode: execute`, explicit `workspaceId`, and optional `exclude`,
`includeDefaults`, and `excludeDefaults` arrays. The result data is the saved
scan snapshot, with `complete` and diagnostics independent of request success.
It inspects project directories but writes only private discovery evidence.
Disconnect/cancellation propagates to the bounded scan context.

`scan.register` takes `scanId` plus 1–128 unique `candidateIds` and an explicit
workspace. `mode: plan` saves a reviewable metadata plan; `dry-run` does not save
one. `plan.apply` checks that plan's workspace/device, source and policy evidence,
base revisions, and exact target metadata before publication. Direct `execute`
is explicit confirmation of the selected registration. No arbitrary raw catalog,
Git argument, or file-write endpoint was added. See [phase 4](../phase-4.md).

## Phase 5 local folder requests

Category/repository add/rename/move/edit/remove, `repo.bind`, `workspace.remove`,
and `trash.restore` use the same typed request schemas and preview/apply modes as
the CLI. `plan.resolve` creates a fresh plan from an allowed explicit conflict
choice. It cannot override workspace/device/revision or destination guards.
`workspace.set-root` optionally takes `reconcileBindings: true` to verify original
native directories at a root changed externally; it does not relocate the tree.

Execution is synchronous and returns its durable operation ID on success or
interruption. This phase does not return a fabricated asynchronous 202 or expose
SSE. Disconnect/cancellation stops at the next checked boundary; a pending native
rename must be reconciled from the journal. Clients inspect `operation.list/show`
and use explicit `operation.resume/cancel`; HTTP abort does not imply rollback.
Read-time reconciliation can checkpoint observed completed work without executing
another move. The UI reviews plans before a separate Apply action and surfaces
actual versus desired placements. All sessions, origin checks, CSRF checks, and
request limits continue to apply to these commands.

## Phase 6 Git and GitHub requests

Repository status/clone/fetch/pull/push, account status/select, private repository
list/create, and explicit retry run through the common dispatcher. Typed argument
schemas match CLI selection, placement, concurrency, account, and privacy rules.
`auth.login` returns terminal instructions; it never starts hidden HTTP login.

Git plan/apply is synchronous in this phase. A batch result can be non-success
with durable per-item outcomes in data; clients must retain that data, rather
than showing only the first error. `operation.list` returns a separate
`gitOperations` array, and Git show/cancel returns a `git-batch` view. Cancellation
of an execution request propagates to its subprocesses and preserves completed
work. Explicit operation cancellation also supports another authenticated client.
There is no automatic Git resume, asynchronous 202 execution, or SSE endpoint.

GitHub API operations require an explicit selected account and reject account
drift. Private creation saves a request intent before the API call and does not
replay an uncertain request. Creation preview is a typed review response, not a
saved repository-work plan. All Host/Origin/session/CSRF/request-size protections
continue to apply. See [phase 6](../phase-6.md) for limits and tested behavior.

## Phase 7 manual catalog requests

All new commands use authenticated `POST /api/v1/commands`, the same strict
request/result envelope, origin/CSRF boundary, and shared dispatcher as CLI.
`sync.status` is local inspection. Global `sync.connect/create/upload/download`
reject `workspaceId`; connection arguments carry canonical `repository` identity,
optional `branch`, and `transport`. Creation uses `owner`/`name` with the same
optional connection parameters. Preview and confirmation semantics match CLI;
creation preview is not a stored applicable plan.

Sync plans use existing `plan.show/apply/cancel/resolve` routes. Explicit
resolution arrays contain conflict IDs and `keep-local` or `use-remote`. Apply
returns typed sync-operation evidence; non-success results retain operation data
for inspection. `operation.list` includes separate `syncOperations`, and
show/resume/cancel operate on exact IDs. Resume verifies known effects rather
than replaying push. Transfer calls currently wait for their core outcome; no
streaming progress or background autosync is implemented.

Workspace-scoped `workspace.attach`, `workspace.reconcile`, `category.place`,
`repo.place`, and `orphan.remove` expose the same root, identity, no-clobber, and
explicit local deletion rules. The Svelte panel displays target catalog details,
conflicts, reviewed placement/clone actions, roots, pending placements, orphan
choices, and durable transfer state. Accepting metadata is explicitly separated
from applying physical changes. See [phase 7](../phase-7.md) for positive
HTTP/core tests and the narrower browser coverage actually performed.

## Phase 8 browser transport behavior

No command schema or unauthenticated route was added. Svelte panel invalidation
rereads existing command views after executed mutations, including uncertain
response failures; explicit global refresh observes CLI changes. These reads
never imply Git fetch or catalog upload/download. Rootless workspaces remain
shared IDs until an explicit local attachment. Nested project display and filters
are presentation only; Go owns placement and identity decisions.

After authentication, origin/CSRF checks, bounded body parsing, and request
validation, `/api/v1/commands` clears the shell's 30-second write deadline so
legitimate Git work can return its durable outcome. Other routes retain ordinary
timeouts. Context cancellation and core subprocess bounds still apply. Commands
remain synchronous, with no streaming or automatic remote retry. Aborting a UI
request does not promise rollback; history owns its observed outcome. See
[phase 8](../phase-8.md) for tests and the fixture's external-adapter boundary.

## Phase 9 contract audit

The CLI's new request transport reuses this request schema/dispatcher; it is not
a new HTTP route or a recursively allowed command. Global requests now reject
irrelevant workspace IDs except existing plan-match semantics. Resolution arrays
require one decision per conflict ID and appropriate placement fields. New public
preview/receipt/status schemas and mode-specific metadata apply to both adapters.
Partial Git/file result schema coverage now matches durable runtime evidence.
Sessions, origin/CSRF checks, byte bounds, and cancellation remain unchanged.

`workspace.restore-review` uses the shared command endpoint and accepts either
`selectionRevision` or `repositoryIds`. The result is a read-only
`workspace-restore-review` projection. The existing `POST /api/v1/restore-review`
continues to accept the saved selection revision and returns the same fields.

`workspace.restore-apply` accepts a saved selection revision and a ready
`repo.bind` or `repo.clone` plan in the same workspace. Approval is recorded
before the normal plan executor starts and returns the existing mutation result.
`workspace.restore-next` accepts a saved selection revision, repository IDs,
or a `manifest`. A manifest request returns entries, the corresponding
next actions, and the observed catalog and local revisions.
It returns the review, a next action per repository, and clone groups that are
eligible for a new plan. An operation ID directs the caller to recorded work in
progress or recovery. The actions are guidance for preparing a regular plan,
which still uses its existing approval and revision checks.

`ui.check-history` (`wrgr ui check-history --json`) returns the last 12 saved checks
per kind for the local data profile, including earlier UI processes. Each record
has start and finish times, a process instance ID, and the observed result. Source
values distinguish startup, interval, and manually requested catalog checks.
Imported catalog records from older releases have an unknown source. This
command reads local evidence even while the UI is stopped.

`workspace.restore-progress` reads the current selection by default or an
explicit prior revision. Its groups resolve operation IDs and item outcomes
from existing journals and receipts. Reading progress never starts transport
or reapplies an approved plan.

`workspace.remote-access` explicitly checks up to 32 supplied repository IDs
using HTTPS by default or a requested SSH transport. It observes each canonical
remote with the existing Git credentials and returns per-project status and
observation time. It creates no checkout and returns no refs or subprocess
output. `workspace.readiness` stays offline with its existing result shape.

`workspace.rehearse` inspects a catalog workspace at its linked root or the
supplied existing absolute `root`. The bundle equivalent is
`POST /api/v1/workspace-bundle?phase=rehearse` with the bundle JSON as the
request body. It accepts optional `root`, `transport`, and `checkRemotes` query
parameters and repeated `repositoryId` and `credentialName` values. Both
return the workspace-rehearsal schema. Remote checks are opt-in. The bundle
route uses the existing session, Origin, CSRF, and document-size checks.
The result does not authorize an import, root change, or Git mutation.

`workspace.gitlab-export` emits a version 1 GitLab transfer document for
explicitly selected repository IDs. `workspace.gitlab-import` previews the
document string in plan mode. Execution requires the exact previous review
digest and explicit approved IDs. The preview distinguishes missing entries,
GitHub identities, mismatching checkouts, and changes to local mappings.
Each approved sidecar is written atomically and partial writes report the IDs
already applied. The workspace transfer and shared catalog formats stay at v1.


For project-tree requests with large selections, the workbench may send the
same `workspace.project-tree` execute envelope to `POST /api/v1/project-tree`.
This read-only route accepts up to 2 MiB and uses the same session, Origin,
CSRF, and typed command validation as `/api/v1/commands`.

### Restore evidence in v1.42

The workbench requests `includePlacements: true` with `setup.plan`,
`setup.resume` and `setup.verify`. The optional `placements` array follows
the order of setup items and uses the placement definition in the
[restore overview schema](../../contracts/schemas/restore-overview.schema.json).
Session batches also include the exact `profileRevision` with this option.
Omit it for the original setup response. History and progress retain the
original batch fields.
Review decisions and execution still use the original setup review token.

For multiple matching checkouts, pass `includeCheckoutHeads: true` to
`workspace.restore-overview` to request `checkoutHeads` on each placement,
keyed by relative path. The bundle endpoint accepts the same opt-in as
`?phase=checkout-overview&includeCheckoutHeads=true`. Only observed commit IDs appear. A missing entry
does not imply a match to the requested revision. The single current commit,
when available, is in `currentHead`. Treat `previous` as historical evidence.
Only the current `next` action describes how to proceed.

### Handoff comparison

Use `workspace.handoff-check` with `includeGroups: true` to receive
`migrationRequired` or groups of verified pins. An empty set omits `groups`.
Pass the group's `batchId` and `repositoryIds` to both phases of `session.save`.
A changed commit or branch requires a new check.

`profile.restore-overview` with `compare: true` accepts `profileId`, optional
`profileRevision`, `setupId` and a portable `snapshot` from an earlier
`handoff.snapshot`. The result contains no approval digest. Each placement has
one `handoffState` counted in `handoff.counts`. A revision mismatch returns
`PLAN_STALE`. POST larger snapshot requests to `/api/v1/handoff-comparison`
with the same authenticated command envelope and CSRF header (2 MiB maximum).
This endpoint accepts only comparisons with snapshots.

### Workspace update evidence

Use `workspace.update-scope` for local classification. It neither fetches
nor changes approval targets. On `workspace.update-page` and
`workspace.update-flow`, `includeCoverage: true` requests counts for the
original selection across pages. Missing evidence stays unchecked.
For a local review use `includeReview: true` with the flow's inspect or
report action. Send `workspace.update` with `action: "replan-remaining"` and
the original `planId` to replace its approval. The result references the
original plan via `retryOf` and needs explicit approval before Pull.
