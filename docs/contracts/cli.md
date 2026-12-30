# CLI contract, API version 1

`wrgr` and `warigari` are equivalent. Implemented through phase 10: `version`,
`doctor`, `schema`, `ui`, `completion`, `workspace list/create/select/set-root`,
`plan list/show/apply/cancel`, `storage status/backups/restore`, `scan`, and
`scan register`, category/repository list/add/rename/move/edit/remove, `repo bind`,
`workspace remove`, `plan resolve`, `operation list/show/resume/cancel`, and
`trash list/restore`, `repo status/clone/fetch/pull/push`, `operation retry`,
`auth status/login/select`, `github list/branches/create`, `sync connect/create/status/upload/download`,
`workspace attach/reconcile`, `category place`, `repo place`, `orphan remove`, and
`request --file FILE|-`, `update-status`, and `upgrade`. The broader
surface below includes future specifications; use `implementedCommands` from
`version` or `schema` for capability detection. The machine-readable catalog is
[commands.json](../../contracts/commands.json). No command accepts arbitrary
shell text or raw Git execution arguments.

## Commands

| Command                                                         | Purpose                                                                  |
| --------------------------------------------------------------- | ------------------------------------------------------------------------ |
| `workspace list/create/select/set-root/remove/attach/reconcile` | Manage workspace metadata and device roots                               |
| `scan`                                                          | Discover existing categories/repositories without changing project files |
| `scan register`                                                 | Plan selected discoveries for catalog/local registration                 |
| `category list/add/rename/move/edit/remove/place`               | Manage folder-backed classifications                                     |
| `repo list/add/rename/move/edit/status/bind/remove/place`       | Inspect/register explicit repository identities                          |
| `repo clone/fetch/pull/push`                                    | Perform one or selected batch Git operations                             |
| `sync connect/create/status/upload/download`                    | Configure private catalog storage and transport                          |
| `plan list/show/resolve/apply/cancel`                           | Review and execute guarded local plans                                   |
| `storage status/backups/restore`                                | Inspect and explicitly recover private metadata                          |
| `operation list/show/resume/cancel/retry`                       | Inspect durable execution and per-item results                           |
| `trash list/restore`                                            | Inspect and plan restoration of quarantined paths                        |
| `auth status/login/select`                                      | Diagnose or delegate GitHub authentication                               |
| `doctor`                                                        | Explain environment, paths, authentication, and installation problems    |
| `request --file PATH`                                           | Submit one strict application request; use `-` for stdin                 |
| `schema`                                                        | Return the command catalog and referenced output schemas                 |
| `ui`                                                            | Start the authenticated local UI; support `--no-open`                    |
| `upgrade`                                                       | Explicit package-manager upgrade; `--check` only inspects availability   |
| `version`, `completion`                                         | Version/contract versions and shell completion                           |

Global options: `--workspace <id>`, `--json`, `--non-interactive`, `--yes`, and
`--request-id req_<uuid>`.

Use `wrgr job submit PLAN_ID --yes --json` after reviewing a plan.
`--wait` executes the accepted job and returns its final status and exit code.
Without `--wait`, use `wrgr job run JOB_ID --json` to start and wait for it.
`wrgr job show JOB_ID --json` reads the journal and saved outcome.
`wrgr request --file FILE --yes --json` also accepts the typed
[version 2 job request](../../contracts/schemas/job-request.schema.json)
for approved restore groups and reviewed first publication.
Phase 2 read-only commands accept no positional arguments except the shell for
`completion`. `--version` is an alias for the version query. `ui` chooses a
loopback port on first launch and reuses it for the same local data profile.
With `ui --port 0`, it chooses a temporary port for that run. `--host` is
deliberately not supported.
`ui --non-interactive` requires `--no-open`.
`ui --no-auto-sync` pauses automatic catalog downloads and uploads for that process.
`ui --no-auto-update` disables automatic executable updates for that process.

The foreground UI writes exactly one `status: accepted` JSON readiness envelope
under `--json`, with a redacted `url`, a private `launchFile` path, and the build
version. The file holds the intentional one-time browser launch link and is
removed on normal shutdown. Open it manually for `--no-open`. Signals after
readiness end the process with 130 without appending another JSON envelope.
Unexpected later server failures go to stderr and use a nonzero exit code.

Workspace/classification mutations, restoration, and selected scan registration support `--plan` (persist a plan without applying) and
`--dry-run` (return a preview without storing it). Read-only commands reject
irrelevant mutation flags. `--plan` and `--dry-run` are mutually exclusive.

In a terminal with terminal input and output, workspace-scoped commands accept
an ID or an unambiguous name via `--workspace` (`-w`). Without the flag, selection
uses `WARIGARI_WORKSPACE`, the nearest workspace root containing the current
directory, the active workspace, then the only workspace if one exists. A
configured workspace name or ID that cannot be resolved is an error.
In this mode, workspace root flags also accept relative paths.

With `--json` (`-j`), `--non-interactive`, or redirected input or output,
workspace-scoped commands require an explicit workspace ID. An explicit plan ID
already binds its workspace and device. `plan apply` rejects a conflicting
workspace ID when supplied.

Selected status and listing commands show concise summaries or tables in a
terminal. Redirected output retains the existing JSON data output.
`--json` always emits the structured result envelope. `--yes` has the shorthand
`-y`.

Batch commands take repeated `--repo <id>` or explicit `--all` within the
selected workspace; never silently select every repository. Category selection
can expand into an explicit reviewed ID set. Default concurrency is 4, range
1–16. Selection is captured and included in results; retrying never expands it
to newly discovered repositories.

Removal requires `--keep-files` or `--quarantine` in non-interactive mode.
Interactive default is keep-files. Quarantine with risky/unknown Git state needs
`--acknowledge-risk`. `--yes` confirms an already explicit choice; it cannot
select a removal policy, bypass stale preconditions, or force a push.

## Implemented workspace and recovery flow

```sh
wrgr workspace list --json
wrgr workspace create --name Default --root /absolute/existing/projects --plan --json
wrgr plan show plan_<uuid> --json
wrgr plan apply plan_<uuid> --json --non-interactive
wrgr workspace select --workspace ws_<uuid> --yes --json
wrgr workspace set-root --workspace ws_<uuid> --root /absolute/existing/other --dry-run --json
wrgr storage status --json
wrgr storage backups --json
wrgr storage restore --backup snapshot-<sha256hex>.json --dry-run --json
wrgr storage restore --backup snapshot-<sha256hex>.json --expect-digest sha256:<hex> --yes --json
```

Use the actual IDs and digest returned by prior commands. Recovery preview exposes
`currentDigest`; repeat it using `--expect-digest`. If null, use `--expect-missing`
instead. A changed digest yields `PLAN_STALE`. Recovery uses `--dry-run`, not a
saved ordinary plan, because corrupted state cannot provide domain revisions.

`workspace create` defaults `--name` to `Default` and requires `--root`.
`workspace select` and `set-root` require an explicit `--workspace`; they never
silently use the active workspace. Roots must already exist. Direct workspace
execution requires `--yes`; interactive prompting is not implemented. `plan
apply PLAN_ID` explicitly confirms a stored plan without requiring `--yes`.
Cancellation executes directly and is idempotent by plan ID. Read-only commands,
plan application/cancellation, and recovery reject unrelated mutation flags.
Root changes do not move project files, and existing bindings block implicit
retargeting. `set-root --reconcile-bindings` explicitly verifies that the same
native directories exist at the new root; it never copies or moves the old tree.
Legacy bindings without native identity require explicit re-registration/binding.

For an uncertain workspace execution or plan application, retry exactly the same
input with its original `--request-id`. A durable receipt prevents duplicate
execution; different input with that ID yields `REQUEST_ID_REUSED`. Preparing a
plan and applying it are separate requests and should have distinct IDs. After
explicit rollback, restored-away requests require new review and a new request
ID. Cancellation/recovery use plan identity or byte-digest confirmation rather
than a full operation/request replay API in this phase.

## Rehearse a migration

```sh
wrgr workspace rehearse --workspace WORKSPACE --root /path/to/projects --json
wrgr workspace rehearse bundle.json --root /path/to/projects --check-remotes --credential OPENAI_API_KEY --json
```

Omit `--root` to inspect the locally connected root. Repeat `--repository` to
limit a rehearsal to selected repository IDs and `--credential` to check exact
vault entry names. `--check-remotes` explicitly requests Git read checks for
up to 32 distinct remote and transport combinations per batch. Add
`--all-batches` to process every batch in one rehearsal, or repeat the same
command with `--remote-cursor TOKEN` from `remoteProgress.nextCursor`. After the
last batch, use `retryCursor` with the same flag to check only failed routes.
Counts cover the series. Project access results cover the current request.
After cancellation, restart at the last completed cursor. Changed catalog,
root identity, selection or routes require a fresh rehearsal. Bundle pins use their
recorded transport when `--transport` is omitted, with HTTPS as the fallback.
The read-only result includes the bundle's import preview when applicable.
Use `workspace bundle-import`, `workspace attach`, or the existing restore
review commands for subsequent changes. The rehearsal creates no plans.

## Browse and clone from GitLab.com

```sh
wrgr gitlab account --json
wrgr gitlab projects --account ACCOUNT --search TEXT --page 1 --json
wrgr gitlab branches GROUP/SUBGROUP/PROJECT --account ACCOUNT --page 1 --json
wrgr gitlab access GROUP/SUBGROUP/PROJECT --transport ssh --json
wrgr gitlab placements GROUP/SUBGROUP/PROJECT --workspace WORKSPACE --json
wrgr repo clone --gitlab GROUP/SUBGROUP/PROJECT --workspace WORKSPACE --branch BRANCH --plan --json
wrgr plan apply PLAN_ID --json
```

Project and branch discovery use the active GitLab.com account in `glab`. The
listing checks that account against `ACCOUNT` before and after each page. Read
`hasNext` to decide whether to request the next page. Git access checks and
clones use the selected HTTPS or SSH transport directly. If `glab` is missing,
enter the known project path and optionally a branch. Omit the branch to use
the repository's default. For an existing unlinked catalog placement, use
`--repo ID` instead of `--gitlab` to reuse it.

## Catalog version 2

Installation keeps existing catalogs readable in version 1 until migration is
approved. Catalog version 2 gives repository sources their own IDs and keeps
existing repository IDs as checkout placement IDs. Paths, bindings, and local
files keep their existing identities. Migration imports GitLab origins from the
legacy shared mapping document. New clones on version 2 record a shared origin.
Device-only mappings that were never explicitly shared keep their local scope.

```sh
wrgr catalog migrate --json
wrgr catalog migrate --expect-review REVIEW_DIGEST --yes --json
wrgr sync upload --migrate-catalog --plan --json
wrgr sync download --migrate-catalog --plan --json
```

Use the first pair only for a disconnected catalog. For a connected catalog,
first bring version 1 into sync and update the clients that write to the private
catalog. The upload preview requires the exact accepted version 1 branch head.
After the upgrade is published, each device reviews and applies its own download
preview using `wrgr job submit PLAN_ID --yes --wait --json` for each migration
plan. Automatic download leaves a version 1 device at its existing baseline
until that approval. The catalog repository and branch are kept, including
their use as the vault's scope.

```sh
wrgr catalog source REPO_ID --origin github:OWNER/FORK --upstream github:OWNER/UPSTREAM --json
wrgr catalog source REPO_ID --share-from OTHER_REPO_ID --json
```

Repeat the reviewed command with `--expect-review REVIEW_DIGEST --yes` to apply
it. Editing an existing shared definition creates a separate definition for the
selected placement. The metadata change checks the registered origin against
an existing binding and leaves the checkout's Git configuration alone.

On a migrated catalog, submit checkout placement changes, clone plans, and
catalog uploads with `wrgr job submit PLAN_ID --yes --wait --json`. For
`workspace restore-apply` and a reviewed `repo publish`, pass
`--job --yes --wait` along with their existing approval arguments. Omitting
`--wait` leaves the approved job queued. Use `wrgr job run JOB_ID` to start it,
or `wrgr job show JOB_ID --json` to read its state and outcome.

The migration keeps the prior snapshot available in `storage backups`.
Restoring it is a local metadata operation. For a connected rollback, coordinate
the catalog branch with the devices before reinstalling a version 1 executable.
A version 1 client cannot safely represent version 2 source sharing or upstream
roles. Preserve the version 2 branch history and subsequent local changes
before restoring a prior snapshot.

Version 2 workspace transfers carry source definitions. Version 2 restore
manifests record both `placementId` and `sourceId` alongside the path, origin,
and revision. Both IDs must match before a pinned checkout can be reused or
cloned. Existing version 1 restore manifests and `.repos` files can still be
reviewed by the new executable.

## Device setup

```sh
wrgr setup inspect --json
wrgr setup plan --workspace WS_ID --json
wrgr setup plan --workspace WS_ID --repo REPO_ID --credential API_KEY --json
wrgr setup plan --workspace WS_ID --profile PROFILE_ID --json
wrgr setup apply --review REVIEW --yes --json
wrgr setup plan --workspace WS_ID --bundle warigari-profiles.json --network-limit 2 --json
wrgr setup progress SETUP_ID --json
wrgr setup resume SETUP_ID --json
wrgr setup verify SETUP_ID --json
wrgr setup cancel SETUP_ID --yes --json
```

Inspect reports Git availability, authenticated GitHub access, an accepted
catalog baseline and local setup records. These checks do not fetch the remote
catalog or prove access to every repository. Complete sign-in, download and
root association using the existing reviewed workflows. Offline workspaces
can proceed without a GitHub login.

Plan saves a device-local selection. Modes are all (default), selected
(repeat --repo), session (--profile, one workspace), reconnect (never clone)
and catalog (baseline only). Setup accepts up to 2,048 projects. Its internal review pages remain
bounded to 512. Ordinary saved restore selections still accept 512 projects.
For JSON requests larger than 64 KiB, the CLI request bridge and local
POST /api/v1/selection allow up to 128 KiB for setup.plan and
workspace.handoff-check only.
Use --credential for names only. Review items, tools, manual steps and approval
before submitting the exact review token. One approval runs one binding,
ordered series of clone batches, pinned profile or runtime installation using the approved job
service. Inspect the job result and resume for the next step. Do not retry a
failed job blindly. Check jobIds and planIds and resolve interrupted operations
in History first. Resume rechecks evidence and saves progress. Verify rechecks
without advancing the record. A completed catalog-only setup does not assert
development readiness. Cancel stops future setup steps and retains files.

Setup groups at most 128 projects at a time. Progress reads the local
checkpoint without repeating discovery. Inspect batches, jobIds and planIds.
A failure stops subsequent groups. Resume rechecks current bindings and
builds a new approval for the remaining work, excluding connected projects.
Retry only eligible projects after resolving any interrupted work.

Repeat --profile or use --bundle with a [profile bundle](../../contracts/examples/profile-bundle.json)
to reference up to 16 distinct shared profiles in one workspace. Only IDs are
portable. Import the underlying catalog first. The current revisions must
have disjoint placements. The next profile needing work is marked review.
Each profile keeps its own approval, job and progress record.

Setup plan, profile apply and session resume accept --network-limit 1..8
(default 2). Independent HTTPS sources may be prepared concurrently.
Placement and journal updates for profiles still run in order. The profile
progress and setup progress packBytes fields estimate retained Git pack
bytes, excluding loose objects, wire overhead and incomplete transfers.
Changing the network limit requires a new setup plan.

## Workspace update

```sh
wrgr workspace update -w WS_ID --check --json
wrgr workspace update -w WS_ID --plan --concurrency 4 --json
wrgr workspace update -w WS_ID --apply PLAN_ID --yes --json
wrgr workspace update -w WS_ID --report PLAN_ID --json
wrgr workspace update -w WS_ID --latest --json
wrgr workspace update -w WS_ID --retry-failed PLAN_ID --json
wrgr workspace update-flow -w WS_ID --report PLAN_ID --include-review --json
wrgr workspace update -w WS_ID --replan-remaining PLAN_ID --json
```

Overview and the CLI use `workspace.update` in execute mode with action
`check`, `plan`, `latest`, `apply`, `report`, `retry-failed` or `replan-remaining`. The last four
require `planId`.
Check and plan accept `--concurrency` (JSON `concurrency`), from 1 to 16
repositories at a time, default 4. The limit covers local Git inspection
and Git batch execution. Apply always uses the reviewed limit, including
the default of 4 for plans saved before v1.31. Apply and report reject
overrides. The release check runs alongside workspace inspection.

Check reads the app release source and connected catalog online. Git counts
use local tracking refs. An unavailable release source does not block Git.
Use `wrgr upgrade --check` for installation options and restart after upgrading.
Review a changed catalog with `wrgr sync download --plan` or Catalog Sync,
then plan again. Disconnected workspaces can proceed locally.

Plan explicitly fetches eligible repositories in groups of up to 128 and
records Git operation IDs. It leaves working files untouched. Only ready rows
can advance. Inspect each path, branch, upstream, HEAD and target before
approval. Apply rechecks the catalog, workspace, local Git state and upstream
commit. A stale plan requires a fresh review. No push, stash or rebase runs.
Report reads the saved local result. Check individual rows for held work,
failed operations and verified updates even when the run is complete.
Use **Last update report** or `--latest` to open the most recently written
local report for this workspace, including reports from other browsers and
the CLI. An explicit `--report` always addresses a particular plan ID.

For a completed run with failures, **Review failed projects** or
`--retry-failed` fetches only failed repositories using the original
concurrency. It checks catalog and placement state again. Uncommitted edits
and diverged branches stay in place. The new report links back through
`retryOf`. Review its targets and use its new plan ID with `--apply` and
`--yes`. A retry does not grant pull approval. The original report remains
available. Finish any pending approved groups before retrying failures.

If the application stopped after Git finished a group but before saving the
workspace report, report and apply can reconstruct the result from the matching
final Git record. Report is read-only. Applying the original ID checkpoints
that result and revalidates any remaining groups. Inspect unfinished Git
operations in History before continuing.

## Workspace health

`wrgr workspace health --workspace WS_ID --json` reads the catalog baseline,
bindings and recorded Git observations. An accepted baseline does not assert
that the remote is current. Without inspection, an unchecked project has no
verified readiness result. No checkout scan or network refresh runs by default.

Use `wrgr workspace health --workspace WS_ID --inspect --repo REPO_ID --credential NAME --json`
for local verification. Repeat --repo to select projects (default all, at most
512 per inspection). Repeat --credential for optional vault entry names, never
values. With no linked root the report recommends connecting a folder instead.
The read-only workspace.health command returns workspace-health.schema.json.
Each next action is advice only and grants no approval for follow-up operations.

### Compare repository locations

```sh
wrgr workspace health --workspace WS_ID --locations --json
wrgr workspace health --workspace WS_ID --locations --repo REPO_ID
```

Use a connected workspace root. Choose up to 512 projects per comparison
with repeatable `--repo`, or omit it for a workspace of up to 512 projects.
Use `--locations` separately from `--inspect` and `--credential`. The ordinary
health fields still summarize recorded data. The optional `locations` object
adds a local snapshot, with no fetch, remote writes or automatic binding.

- `projects` contains the desired path, recorded path if any, canonical remote
  when available, matching checkout paths and candidates for binding review.
  State is `verified`, `unbound`, `missing` or `mismatch`. A verified binding
  may still differ from the desired placement.
- `checkouts` is keyed by workspace-relative path. Compare HEAD, branch,
  upstream, local changes and incoming/outgoing counts against local tracking
  refs. Absent counts are unknown. Fetch separately for current remote data.
- `linked` lists discovered linked worktrees for reference. Main checkout,
  HEAD and branch are available when an inspected ordinary checkout lists
  that worktree. External Git metadata is not followed.
- Discovery honors the workspace scan rules and limits. If `complete` is false,
  additional copies may exist. The report cannot exclude copies outside
  the root, ignored directories or independent clones with unknown remotes.

In Overview, filter by issue, search paths or remotes, and choose **Review
this folder** on an eligible copy. Verify the source, target, HEAD and local
changes before choosing **Connect this folder**. This uses the existing
`repo.bind` plan with remote, directory and commit evidence. It never abandons
an existing folder, switches branches or moves files. Several projects may
intentionally share one remote. A match alone never authorizes a binding.
For larger workspaces, open Recommended next steps and page through the
projects to change the subset inspected by Compare locations.

## Device handoff and work sessions

```sh
wrgr workspace activity --workspace WS_ID --json
wrgr workspace handoff-check --workspace WS_ID --repo REPO_ID --json
wrgr session save --workspace WS_ID --name Laptop --repo REPO_ID --json
wrgr session save --workspace WS_ID --name Laptop --repo REPO_ID --expect-review REVIEW --yes --json
wrgr session list --json
wrgr session review PROFILE_ID --json
wrgr session resume PROFILE_ID --review REVIEW --yes --wait --json
```

`wrgr session review PROFILE_ID` and `profile.restore-overview` compare
a verified local checkout to its saved commit. Each row can include
`savedBranch`, `currentHead` and `comparison`. The relation is relative to
the device running the review. `ahead` means only this device has additional
commits, `behind` means only the saved history does, and `diverged` means
both do. `same` compares commits only. Inspect the checkout branch and dirty
flag separately. `localOnly` and `savedOnly` count commits unique to each
side. An `unknown` comparison omits both counts. A missing or unverified
checkout has no comparison. Optional session metadata errors appear in
`sessionProblem` and do not change the approval digest.

Activity reads recorded observations only. Handoff checks default to all
linked projects (up to 2,048) and process groups of 128. Session save still
requires at most 128 projects. Repeat `--repo` for a subset and use
`--transport ssh` to override HTTPS. A ready checkout is clean, has tracking
information, has no observed divergence and has a verified remote commit.
The unpublished label means outgoing work with unconfirmed publication.
Unknown includes missing upstream or unavailable remote evidence. Check
`verified` and `problem` separately from local changes.

Use a v2 catalog for sessions. Pass `--profile PROFILE_ID` on both save calls to
append a new revision replacing that profile's current selection. Session
review and resume use the profile overview and approved profile job. After
catalog sync, run a fresh review on the destination and pass its review digest
to resume. Inspect progress using `wrgr profile progress PROFILE_ID`.

Use `wrgr workspace handoff-check --workspace WS_ID --groups --json` to
request up to 16 groups in placement ID order. A v1 catalog returns
`migrationRequired` before checking remotes. Review `wrgr catalog migrate`
first. Skip groups with a saved profile ID and revision. For each remaining
group, repeat its repository IDs on both the preview and confirmation:

```sh
wrgr session save --workspace WS_ID --name NAME --batch BATCH_ID --repo REPO_ID --json
wrgr session save --workspace WS_ID --name NAME --batch BATCH_ID --repo REPO_ID --expect-review REVIEW --yes --json
wrgr session compare PROFILE_ID --revision REVISION --setup SETUP_ID --json
```

Both comparison flags are optional. A supplied setup must record that profile
and revision. Older records without a revision cannot attest the match.
Comparison cannot supply a resume digest. Use `session review` before resume.

## Shared restore profiles

Version 2 catalogs can share named profiles across workspaces. Each entry
pins a checkout placement, a repository source, a remote role (`origin` or
`upstream`), and a full commit hash. Device roots and restore progress are
stored locally. The shared repository stores the profiles in
`restore-profiles.json` beside `catalog.json`. A v1.0 client on a separate
device can still synchronize layout data and preserves that profile file
when publishing. Use v1.1 to review or restore profiles. A local snapshot
containing profiles requires v1.1 or newer.

```sh
wrgr profile save --name Development --file pins.json --json
wrgr profile save --name Development --file pins.json --expect-review REVIEW --yes --json
wrgr profile list --json
wrgr profile review PROFILE_ID --json
wrgr profile restore-overview PROFILE_ID --json
wrgr profile apply PROFILE_ID --review REVIEW --yes --wait --json
wrgr profile progress PROFILE_ID --json
```

`pins.json` can be an array of objects with `placementId`, `sourceId`, `role`,
and `commit`. To import an existing restore manifest, provide its file and
`--workspace WS_ID`. A workspace bundle with pinned checkouts already supplies
its workspace ID. Use `--saved-selection --workspace WS_ID` to capture the
verified commits of an existing device selection. Import requires those
placements to exist in the catalog. To add pins from another workspace,
include `--profile PROFILE_ID --append` in the reviewed save.

Assign each workspace's local root first. Review shows pinned checkouts that
can be reused, existing folders at the desired path that can be bound, missing
checkouts that can be cloned, and conflicts. A pinned upstream clone fetches
the selected commit from the registered upstream and retains the fork as
`origin`. The job records per-placement results and the underlying plan IDs.
`--wait` starts the job and returns the outcome. Without it, start the accepted
job with `wrgr job run JOB_ID`. Pass the profile ID to `profile progress` to see
its latest run on this device, or pass a job ID to inspect a specific run. Use a
fresh `profile restore-overview` before approving the remaining work. Its
`review` digest can be passed to `profile apply`. Existing verified checkouts
are reused. A placement with an unresolved earlier operation must be reviewed
in recovery before applying the rest of the profile.

Use `wrgr workspace project-tree --workspace ID --search TEXT --page 2 --json`
to read a page of up to 40 project and folder rows. It returns off-page ancestor
context and verifies the displayed placements. Use `--focus REPOSITORY_ID` to
locate a repository, `--attention` to check for unresolved placements, or
`--git-filter` to filter recorded Git observations. `category list` and
`repo list` continue to return the complete workspace. See the
[project tree schema](../../contracts/schemas/project-tree.schema.json).

`workspace restore-overview` accepts the same saved selection revision,
explicit repository IDs, or manifest as `workspace restore-next`. To review
the pins from a workspace bundle, use `workspace bundle-import FILE --phase checkout-overview`.
All three return the same [overview schema](../../contracts/schemas/restore-overview.schema.json).
Each row reports its current state (`connected`, `bind`, `clone`, or
`attention`), the evidence available for that placement, its next action,
and its last recorded attempt when available. A completed attempt describes
history. The current state is based on a fresh review of the checkout.

During a single approved run, missing placements with the same repository
source, HTTPS remotes, and Git authentication configuration can share one
remote transfer. Each checkout keeps its own objects and retains the catalog's
origin URL. Unsupported Git configuration, unavailable shared objects, and
failed local copies fall back to an ordinary clone. Set the environment
variable `WARIGARI_RESTORE_SHARE_OBJECTS=0` on the process running the job
to use ordinary clones throughout. The review and progress formats are
identical in both modes.

To restore an older profile revision, preview
`wrgr profile save --profile PROFILE_ID --rollback REVISION --json`, then add
`--expect-review REVIEW --yes` to save the reviewed change. This appends the
older settings as a new revision. Review the resulting restore plan separately
before applying filesystem changes.

## Implemented discovery flow

```sh
wrgr scan --workspace ws_<uuid> --json --non-interactive
wrgr scan --workspace ws_<uuid> --exclude 'temporary/**' --include-default vendor --json
wrgr scan register --workspace ws_<uuid> --scan scan_<uuid> \
  --candidate candidate_<sha256hex> --plan --json
wrgr plan apply plan_<uuid> --json
```

`scan` uses the workspace selection rules above and produces a saved private result. It
never changes discovered folders. `complete: false` indicates errors or resource
limits while retaining healthy candidates and diagnostics. Selection registration
requires `--scan` and repeated `--candidate` IDs, at most 128; it includes required
parents. Direct execution requires `--yes`, or review a stored plan first.

For a checkout with several GitHub remotes, choose the catalog repository
explicitly with `--remote candidate_<sha256hex>=origin` on `scan register`.
The scan lists the available remote names and GitHub identities. For Git plans
on such a checkout, its tracking remote determines where to fetch and pull.
Set Git's `branch.<name>.pushRemote` or `remote.pushDefault` when the push remote
differs. A push must resolve to the GitHub repository registered in the catalog.
Review the reported read and write destinations before applying.
Repeated `--exclude` patterns stay device-local. `--include-default` disables a
configurable default exclusion; `--exclude-default` restores it. Mandatory `.git`
and `.warigari` exclusions cannot be overridden. See [phase 4](../phase-4.md) for
root-file policy, portability, special Git structures, and revalidation.

## Automation examples

These implemented commands use the same core as structured requests:

```sh
wrgr repo status --workspace ws_<uuid> --json --non-interactive
wrgr category move cat_<uuid> --parent cat_<uuid> \
  --workspace ws_<uuid> --plan --json --non-interactive
```

`<uuid>` is a documentation placeholder, not a valid identifier. Applying a
reviewed explicit plan is authorization for its recorded choices, not for new
choices discovered during execution. New conflicts return structured failure
and require a new plan. `--json` alone does not authorize mutation or disable
authentication requirements.

## Output

Exactly one UTF-8 JSON envelope is written to stdout under `--json`, followed by
a newline, including on validation and execution failures. No colors, progress,
prompts, logs, credentials, or update banners appear there. Diagnostics use
stderr. Requests for help/version/schema remain valid without a GitHub account.
Non-interactive commands never start a browser login or wait for input.

```json
{
  "apiVersion": 1,
  "requestId": "req_00000000-0000-4000-8000-000000000001",
  "ok": false,
  "status": "failed",
  "data": {},
  "errors": [{ "code": "PLAN_STALE", "message": "Review a fresh plan." }]
}
```

`data` is command-specific. Use mode-appropriate `resultDataSchemas` or the
execution `resultDataSchema` when advertised. Git batch items live in `data.items`;
partial folder work exposes durable operation evidence. Legacy envelope-level
item examples remain schema-compatible. Capability/account/recovery metadata
without a payload schema remains an API-v1 object; it is not an arbitrary typed
journal. See [phase 9](../phase-9.md) for the audited output boundaries.

## Error/exit mapping

[errors.json](../../contracts/errors.json) is the authoritative closed catalog.
Result-schema enum coverage and catalog uniqueness are checked together.

| Exit | Meaning                                                                          |
| ---- | -------------------------------------------------------------------------------- |
| 0    | Success, or a successful query/preview that explicitly reports blocked work      |
| 1    | Unexpected internal failure                                                      |
| 2    | Invalid arguments, schema, or unsupported data version                           |
| 3    | Conflict, stale plan, unmet precondition, or required user selection             |
| 4    | Authentication or authorization failure                                          |
| 5    | Missing dependency, unsupported platform, I/O, network, or Git execution failure |
| 6    | Partially succeeded batch/operation                                              |
| 130  | Cancelled or interrupted operation                                               |

Creating or showing a blocked plan is a successful query; `data.plan.state`
is `blocked`. Attempting to apply it fails with `PLAN_BLOCKED`, exit 3. A schema
command describes supported contracts; it never executes project operations.

In a failure envelope, `status` determines batch/cancellation precedence. Other
failed results use the first top-level error's documented exit code; order is
stable. Individual batch errors retain their own codes but cannot mask exit 6.

## Compatibility

`apiVersion: 1` is independent from `schemaVersion: 1` and application SemVer.
Do not change existing field meaning or exit-code meaning in place. New commands
can arrive within API v1; incompatible envelope/command changes require a
version decision and documented migration. No MCP bridge is required for the
initial LLM integration; the CLI is the integration boundary.

## Implemented phase-5 local management

`category list` and `repo list` return the catalog view, including both collections,
`desiredPath`, `actualPath`, `identityVerified`, `unapplied`, and orphan bindings.
Use IDs from these responses; paths and display names are not entity IDs.

```sh
wrgr category add --workspace ws_<uuid> --name Personal --parent root --plan --json
wrgr category rename cat_<uuid> --workspace ws_<uuid> --name Learning --plan --json
wrgr category move cat_<uuid> --workspace ws_<uuid> --parent cat_<uuid> --plan --json
wrgr category edit cat_<uuid> --workspace ws_<uuid> --name Learning --parent root --plan --json
wrgr repo add --workspace ws_<uuid> --path existing/repository --category cat_<uuid> --plan --json
wrgr repo edit repo_<uuid> --workspace ws_<uuid> --name project --category root --plan --json
wrgr repo edit repo_<uuid> --workspace ws_<uuid> --tag cli --tag oss --description "Developer workspace tool" --plan --json
wrgr repo bind repo_<uuid> --workspace ws_<uuid> --path actual/repository --plan --json
wrgr repo remove repo_<uuid> --workspace ws_<uuid> --keep-files --plan --json
wrgr category remove cat_<uuid> --workspace ws_<uuid> --quarantine --acknowledge-risk --plan --json
wrgr workspace remove --workspace ws_<uuid> --keep-files --plan --json
wrgr plan resolve plan_<uuid> --conflict conflict_<uuid> --choice choose-placement --name Alternative --json
wrgr plan apply plan_<uuid> --json --non-interactive
wrgr operation list --json
wrgr operation show op_<uuid> --json
wrgr operation resume op_<uuid> --json
wrgr sync recovery op_<uuid> --json
wrgr operation cancel op_<uuid> --json
wrgr trash list --workspace ws_<uuid> --json
wrgr trash restore op_<uuid> cat_<uuid> --workspace ws_<uuid> --destination Personal/Recovered --plan --json
```

Replace every placeholder with an actual returned ID/path. `repo rename` takes
`--name`, `repo move` takes `--category`. To change placement with `edit`, pass
both the name and the placement flag (`--parent` for categories). `repo add`
registers an existing ordinary repository. `repo bind` explicitly verifies a matching
repository's current location and native identity; it refuses to abandon another
existing bound directory.

`repo add` and `repo edit` accept repeatable `--tag` and an optional
`--description`. To edit only these catalog fields, omit the placement flags.
Providing tags replaces the list. Omitted fields are preserved by `repo edit`.
Use `--unplaced-only` with a new name and category to change the desired
placement before cloning. A current local binding blocks that mode.
Clear tags with `--clear-tags` (`tags: []` in a JSON request) and clear the
description with an empty string.

The same preview flags apply throughout. Direct execution requires `--yes`, while
explicit `plan apply` and `operation resume/cancel` execute directly. Operation
inspection may reconcile an interrupted native rename and publish its observed
binding; it does not execute another pending rename. `plan cancel` cannot cancel
a plan with operation evidence; use `operation cancel` to stop recorded work.
Cancellation keeps completed changes, and resuming rechecks remaining work.

A blocked plan lists allowed choices. `plan resolve` stores a new plan without
moving files, or previews it with `--dry-run`. Use `--choice skip` to leave the
change unapplied, `choose-placement` with `--name`/`--parent` as applicable, or
`bind-existing` only when offered for a new category. An optional `--workspace`
must match the plan. A generic confirmation never chooses adoption or overwrite.

Quarantine of any subtree containing a repository needs `--acknowledge-risk`:
Quarantine conservatively treats repository risk as unknown even when a status
cache exists. In non-interactive removal,
`--keep-files` or `--quarantine` is required even with `--yes` or a preview flag.
For an LLM, discover capabilities/schemas, list IDs, create/review a plan, resolve
explicit conflicts, apply with a new request ID, and inspect the returned durable
operation ID on interruption. Partial failure uses exit code 6; explicit
cancellation uses 130. Do not blindly create a new plan after a lost reply.

To remove a checkout from this device and keep the catalog entry, choose
**Delete local clone** in the project's menu, or prepare a plan with
`wrgr repo remove-checkout REPOSITORY_ID --workspace WORKSPACE_ID --acknowledge-risk --plan`.
Applying the plan moves the entire checkout to local quarantine, including Git
history and untracked files. The catalog entry can be cloned again. Use Recovery
or `trash restore` to bring back the previous checkout before cloning again.
Add `--permanent` to select permanent deletion of the entire checkout, including
uncommitted and unpushed work. This mode does not create a restore receipt. It
still requires `--acknowledge-risk` and an explicit apply or `--yes`. If deletion
is interrupted after staging, use `operation resume` to finish it.

## Implemented phase-6 Git and GitHub interface

See [phase 6](../phase-6.md#cli-and-local-ui) for executable command examples.
Repository mutations use repeated `--repo ID` or `--all`, a selected workspace,
`--concurrency 1..16` (default 4), and `--plan`/`--dry-run`/direct `--yes`.
Maximum selection is 128. Status defaults to all registered repositories in the
selected workspace, can filter with the same IDs, and supports `--cached`.
Status inspection uses bounded parallel work. The concurrency flag controls
mutation batches.

Clone alternatively accepts `--github owner/repository`, optional `--name`,
`--category ID|root`, and `--transport https|ssh`. The preview lists every selected
item, including preflight errors. Applying continues independent items and returns
a typed `git-batch` in data, retaining partial and cancelled outcomes. Command
`resultDataSchema` identifies the execution payload; preview data contains the
public plan, captured targets, arguments, and persistence/change indicators.

Git operation show/cancel returns a Git batch, while file show/cancel retains the
file-operation view. The operation-view schema covers both; operation list adds
`gitOperations` alongside file `operations`. Git resume requires explicit status
inspection and `operation retry OP_ID --repo FAILED_ID`; retry creates a fresh
plan and cannot select a successful/unrelated item. Stop an abandoned running
operation first. Reusing a completed request/plan returns its durable outcome.

`auth login` runs only in a visible interactive terminal; JSON/non-interactive
invocation returns `AUTH_REQUIRED` with the terminal login instruction.
`auth select --account LOGIN --yes` explicitly switches gh's account and records
it locally. Selecting the active account leaves the GitHub CLI account unchanged.
`github list [--owner LOGIN | --accessible]` is bounded to 100 private
repositories. `--accessible` includes repositories shared with the selected
account. `github branches --owner LOGIN --name NAME` lists up to 100 branches
in an accessible private repository.
`github create --owner LOGIN --name NAME --plan` previews an API creation request;
execute separately with `--yes` and a new request ID. This creation preview is
not a saved `plan apply` document. A pending creation request is never replayed
blindly after an uncertain remote outcome. HTTP login returns terminal instructions.
These commands do not connect the created repository to catalog synchronization.

To publish a project from a folder that has not been initialized with Git,
preview the files with `repo publish`. Pass the returned `data.review`,
the same destination, and one or more exact paths selected from `data.files`.
Provide a single-line GitHub description, an HTTP or HTTPS homepage URL, and
one or more lowercase GitHub topics at each step. Repeat `--topic` to add more.
To omit all three fields, pass `--skip-metadata` for both preview and execution.
Git ignore rules narrow the candidate paths before Warigari inspects them.
Warigari also excludes sensitive filenames and oversized or non-regular
files. File selection and content are checked again before the first commit.

```text
wrgr repo publish --workspace ws_<uuid> --path Ideas/new-project --name new-project --description "Developer workspace tool" --homepage https://example.org/project --topic cli --topic developer-tools --plan --json
wrgr repo publish --workspace ws_<uuid> --path Ideas/new-project --name new-project --description "Developer workspace tool" --homepage https://example.org/project --topic cli --topic developer-tools --review sha256:<review> --file README.md --yes --json
```

Use `--owner` to specify a GitHub user or organization. The selected GitHub
account is the default. The command initializes a local `main`, creates the
private repository, applies the reviewed GitHub metadata, pushes the first
commit, and registers the existing folder. Preview the same destination again
after partial completion to recover the saved metadata, review, and files. An uncertain GitHub creation remains blocked
until inspected, and its creation request is never replayed automatically.

## Implemented phase-7 synchronization interface

See [phase 7](../phase-7.md#cli-walkthrough) for an A/B walkthrough. Sync requests
are global and reject a workspace selection. `sync connect --repository
owner/name [--branch main --transport https|ssh]` accepts only canonical github.com
identity; `sync create --owner LOGIN --name NAME` always creates privately.
Both require explicit selected authentication. Connect/upload/download support
saved `--plan`, unstored `--dry-run`, and direct confirmed `--yes`. Creation's
preview is a typed creation request, not a stored applicable plan; its separate
`--yes` execution creates and connects but does not upload.

Sync previews contain `plan` (ID/state/conflicts/device and revisions), command,
configuration, target workspaces, `persisted`, `projectFilesChanged: false`, and
`physicalPlacementIsSeparate: true`. `plan resolve` accepts `keep-local` or
`use-remote` with one conflict ID, returning a fresh plan. Repeat against the
returned plan for further choices; HTTP can submit an explicit resolution array.
Structural invalidity requires an explicit complete-local/remote catalog choice.
`--yes` never supplies missing conflict decisions or bypasses stale evidence.

`sync status` reads local configuration, rootless workspaces, pending native
placements and orphan bindings. This command never fetches. `automaticSync`
indicates whether the serving process is running automatic downloads for the
connected catalog. A standalone CLI status command returns `false`.

`wrgr sync automatic-status --json` reads the current device profile's
automatic catalog worker over the authenticated local UI connection. It reports
download and upload states separately, including the latest check, scheduled
times, and any transfer evidence that requires recovery. `availability` is
`live` when the worker can report status, `offline` when no UI process is
listening, or `unsupported` when an older UI process is running. The latter two
return saved evidence and consent without reporting a live schedule. This
command neither starts the UI nor initiates a catalog transfer. See the
[status schema](../../contracts/schemas/sync-automatic-status.schema.json).

`sync placements --summary` returns catalog and placement counts from local metadata.
Use `--search`, `--for-workspace`, `--kind`, and `--page` to browse pending
placements. `--recorded` checks whether the folders on the returned page still match
the saved bindings. Each page contains at most 20 entries.

`workspace attach --workspace ID --root ABS` assigns an existing root to an
accepted rootless ID. `workspace reconcile --workspace ID` reports the existing
strict catalog view; it does not execute file changes. `category place ID`
creates/moves a category and `repo place ID` moves an existing bound repository,
using normal workspace-scoped plans. Missing repositories use selected
`repo clone --repo ID` or explicit `repo bind`. Clone previews list missing
category paths in `targets[].createParents`, from the nearest existing ancestor
toward the repository. Applying the plan creates and binds those folders along
with the selected clone. Existing parent folders require matching verified
bindings.
Use `category place ID --use-existing` to review binding an existing ordinary
directory at its desired path. The plan preserves directory contents. Multiple category IDs can
be passed to `category place` to prepare missing folders and their shared
ancestors in one plan. Relocations and adoption remain individual reviews.

`orphan remove ID --workspace ID --keep-files|--quarantine` is device-local,
requires an explicit non-interactive policy, and supports preview/direct
confirmation. Quarantine of repository-containing subtrees additionally requires
`--acknowledge-risk`. Unknown history/identity or occupied paths block the action.
Restoration uses the existing `trash restore` plan and can re-add the original
shared subtree, which is a local change for a future upload.

Transfer execution returns a typed `warigari.sync-operation` in the normal
result envelope. Inspect `status`, `ok`, errors, and `metadataAccepted`; accepted
metadata does not prove physical placement. `operation list` adds a separate
`syncOperations` array. `operation show` returns the typed transfer. Explicit
`sync recovery <operation-id>` reads local evidence without contacting the
remote or advancing the operation. It distinguishes an unconfirmed commit
intent, a previously verified remote commit, and published local acceptance.
`operation resume` reconciles a recorded commit/metadata receipt, never repeats
push. `operation cancel` stops future work and preserves existing remote effects.
A stopped transfer needs fresh comparison. Repeating an execution ID returns its
recorded outcome; different input with that ID is rejected. Plan `ready` describes
the prepared draft; operation evidence owns execution state.

## Phase 8 integration

The browser workbench uses the same commands and plan/revision checks. CLI
changes appear after **Refresh workbench**, without implicit Git fetch or catalog
transfer. Phase 8 added no automation commands. The phase 9 audit verified and
extended this shared interface.

## Phase 9 strict request bridge and policy

`request --file FILE|-` consumes one bounded strict `request` document and calls
the shared dispatcher. It supports `--json`, `--non-interactive`, and explicit
`--yes` for direct mutations; wrapper `--workspace`/`--request-id` are forbidden.
The document owns identity/scope. Transport commands cannot recursively be
application commands. `schema.automation`, each command's `requestModes`,
`executionConfirmation`, `replayPolicy`, and advertised mode-specific output
schemas describe the automation surface. See the [guide](../automation-guide.md).

JSON always enables non-interactive safety, even when its flag is omitted or
explicitly false. Removal needs a policy, and login needs a real terminal outside
JSON. Global commands reject workspace selection except established plan-match
checks. Status rejects concurrency; bound catalog clone rejects source-name/parent
overrides without `--github`. Duplicate conflict IDs and unused placement fields
on local/remote/skip/adopt decisions are rejected. `choose-placement` requires
an explicit placement field. A parsed valid flag ID or strictly parsed document
ID is retained in failures; ambiguous/unreadable input gets a new ID.

Cancelled/interrupted status exits 130; partial exits 6 regardless of individual
diagnostics. Output-write failure exits 5 even when stdout cannot hold a complete
envelope. Shell-internal completion is a raw protocol, rejected under JSON;
`completion SHELL --json` exports both aliases' scripts.

## Phase 10 updates

Runtime metadata reports phase 10. `upgrade --check` and `update-status` return
the typed update observation. The latter is also the `update.status` request
command. The global package launcher delegates `upgrade --yes` to the installed
package manager. Official ZIP builds with `archiveUpdates: true` can run
`upgrade --yes` to install a verified GitHub release for the next launch. Add
`--target VERSION` to require the exact version previously reviewed. Archive
upgrades install the candidate from that check. Automatic archive installation
is limited to the current major version. For a new major version, review it
with `upgrade --check`, then use `upgrade --target VERSION --yes`. This gate
applies to executables containing the new updater. Earlier executables still
follow their original archive update policy, and installing the new executable
does not migrate their catalog. Other direct executables return manual
replacement instructions.

On Windows, a pnpm upgrade launched by `cmd.exe` returns
`USER_SELECTION_REQUIRED` before changing the installation. Use the pnpm
PowerShell shim for the upgrade.

Execution is guarded by the installation/profile leases and current store
validation. A successful upgrade returns `state: "upgraded"`, the verified
installed version, and the prior version. Package upgrades include the manager.
Archive upgrades set `restartRequired: true`. The result includes a backup ID
when the upgrade saved a metadata snapshot. Invalid compatibility evidence, stale
targets, busy state, missing dependencies, and manager failures use the normal
error envelope and appropriate exit class. See the [install guide](../install.md).


### Reuse a checkout during restoration

Use `scan --workspace WORKSPACE_ID --for-repository REPO_ID --json` to search
the configured local root. Eligible unbound candidates for that repository
include a `checkout` object with nullable branch and dirty fields. Check
`complete` before interpreting an empty set of matches. Preview a binding with
`repo bind REPO_ID --workspace WORKSPACE_ID --path RELATIVE_PATH --expect-directory-identity DIGEST --plan --json`,
using the chosen candidate's `directoryIdentity`. Apply the reviewed plan to
connect the folder in place. A replaced directory requires a fresh scan.

## Development environment

```sh
wrgr environment inspect --workspace WS_ID --repo REPO_ID --json
wrgr environment plan --workspace WS_ID --repo REPO_ID --tool node@22.14.0 --json
wrgr environment apply --workspace WS_ID --repo REPO_ID --tool node@22.14.0 --review REVIEW --yes --json
wrgr environment verify --workspace WS_ID --profile PROFILE_ID --credential OPENAI_API_KEY --json
wrgr environment verify --workspace WS_ID --manifest restore.json --json
```

The four commands share the same selection. Repeat `--repo`, use the saved
restore selection by omitting it, or choose a single profile or manifest.
Profiles check the current revision within this workspace. Manifests require
full commit IDs. Repeat `--credential` with vault entry names only. Each name
applies to every selected checkout. No values are returned or installed.

Inspect, plan and verify are read-only. A successful command can report
projects requiring review. For an automated gate require `ok`, a nonempty
`data.checks` and `data.ready === data.checks.length`. Check `dirty` separately
if a clean tree is required. This checks local Git evidence, without network
access to remotes. Reports contain local paths and any requested entry names.

Review `data.actions`, the mise executable and destination before supplying
`data.review` to apply. Repeat the same arguments. Only pending exact versions
are installed. A changed plan needs new approval. For `PARTIAL_FAILURE` inspect
the returned actions and plan again. Verified private installations are reused.
Use the reported executable path directly. No shell configuration is changed.

## Project activation

```sh
wrgr environment show --workspace WS_ID --repo REPO_ID --json
wrgr environment shell --workspace WS_ID --repo REPO_ID
wrgr environment exec --workspace WS_ID --repo REPO_ID -- node --version
wrgr environment save --workspace WS_ID --repo REPO_ID --tool node@22.14.0 --credential OPENAI_API_KEY --yes
wrgr environment inventory --json
```

Show checks a single bound checkout and returns canLaunch, directory,
pathEntries and the environment report. Shell and exec are CLI-only wrappers
with raw standard streams. Pass an explicit program after the separator.
Exec preserves argument boundaries and the child exit code. The child
inherits the calling process environment with reviewed runtime directories
prepended to PATH. Existing environment variables remain visible. Warigari
does not unlock or inject vault values. Shell startup files can change PATH.

Save creates .warigari-environment.json in the verified checkout only if
absent. Review changes in Git before sharing. The version 1 file permits
exact node, python, bun and go releases and requiredCredentials names only.
Edit the file in the project for subsequent changes. See the
[example](../../contracts/examples/environment-spec.json). Setup checks the
file after checkout. A project pin must agree with its other declarations.
Compatible projects share an installation. Each action corresponds to the
group at the same index. A tool can have multiple groups. Explicit --tool
overrides for a selection must satisfy every affected group.

Inventory checks linked projects across workspaces and sums logical bytes
for unreferenced private releases. Matching ranges retain all candidates.
An incomplete inspection marks uncertain entries unknown. External consumers
and physical block sharing are outside this estimate. No files are deleted.

## Offline transfer

Use the local CLI for a removable drive. Only open packages from trusted
sources. A checksum detects damage, not authorship. These archives are not
encrypted. Selected HEAD histories include **all reachable committed files**,
possibly including previously committed secrets. Working changes, untracked
files, other refs, submodule repositories, external LFS payloads, installed
runtime binaries and vault contents are not copied. Review credential names,
project paths and profile names before sharing.

```sh
wrgr transfer export --workspace WORKSPACE_ID --repo REPO_ID --output dev.warigari --json
wrgr transfer export --workspace WORKSPACE_ID --repo REPO_ID --output dev.warigari --review EXPORT_DIGEST --yes --json
wrgr transfer inspect --file dev.warigari --json
wrgr transfer import --file dev.warigari --json
wrgr transfer import --file dev.warigari --review IMPORT_DIGEST --yes --json
wrgr workspace attach --workspace WORKSPACE_ID --root LOCAL_FOLDER --yes
wrgr transfer restore --file dev.warigari --json
wrgr transfer restore --file dev.warigari --review RESTORE_DIGEST --yes --json
wrgr transfer compare --file dev.warigari --mismatches --html differences.html --json
```

Repeat --repo for multiple projects. Use each preview's data.review with the
same inputs. estimatedObjectBytes counts local disk bytes for reachable Git
objects after exclusions. Pack compression, metadata and temporary space
vary. Use a new output filename each time. Leave scratch space for the ZIP,
bundles and temporary bare repositories. A failed output copy can leave a
partial file. Verify the copy on the receiving device before use.

For an incremental export, add --base dev.warigari to both export invocations
and choose a new output file. Keep this full base and pass it with --base to
every command reading the increment. No chained increments. Identical origin
and commit pairs share one object set. An available ancestor can supply a
prerequisite. Diverged histories may require a full object set.

The version 1 ZIP stores manifest.json, workspace.json, profiles.json,
environments.json, repositories/*.bundle and SHA256SUMS. Verification checks
the member list, checksums, workspace and pin identities, Git prerequisites,
HEAD and object integrity in scratch space before importing metadata. Current
profile selections are informational excerpts. Import merges the selected
placements and their ancestors using the existing workspace conflict review.
Attach a root only when needed. Existing version 1 catalogs require explicit
migration before importing a version 2 workspace.

Restore uses one approved job per missing checkout, detached at the reviewed
commit with the catalog origin. It never falls back to a network clone.
Existing checkouts stay untouched. Review unbound candidates and conflicts
manually. Inspect jobId via wrgr job show JOB_ID --json. After interruption,
resolve outstanding Git operations first, then use transfer resume with the
same file, preview again and approve the new review. Resume rechecks disk
state and skips verified placements. It does not continue a partial byte copy.

Compare reports source and target revisions, observed runtime versions,
credential availability by name, dirty targets and follow-up verification
commands. Unknown observations are not matches. --mismatches filters rows
without changing totals. Omit --html for JSON alone. Reports do not attest
to byte equality of uncommitted work.

### Local checkout coverage

`wrgr workspace update-scope -w WORKSPACE_ID --json` runs
`workspace.update-scope` in execute mode with empty arguments. Its
`update-scope` result partitions the registered repository total into
`linked`, `unlinked`, `excluded` and `review`. Review reasons are
`operation`, `layout`, `missing` (compare locations) and `unverified`.
The command does not contact remotes, grant approval, or change the target
list used by `workspace update`.

### Remote verification totals (v1.40)

Use `wrgr workspace update-page -w WORKSPACE_ID --include-coverage --include-flow --json`
or `wrgr workspace update-flow -w WORKSPACE_ID --report PLAN_ID --include-coverage --json`.
Both commands accept `includeCoverage: true` in the request arguments.
Omit it to retain the original response shape. When a report or intent exists,
`coverage` includes the original target count (`total`), `verified`, `failed`,
`unchecked`, `legacy`, and the optional UTC `latestVerifiedAt`. A failed
pull does not erase a successful remote check. The page's top-level
`total` still counts filtered rows. Pass `--report PLAN_ID --revision REVISION`
on subsequent pages and filters.

### Review changes and replan remaining work (v1.41)

On `workspace.update-flow`, request `includeReview: true` with `inspect`
or `report`. For a saved plan, `reviewDetails.checkedAt` records the local
inspection time. Each reason gives a stage, code and affected repository IDs.
The selection stage compares local metadata. A changed selection stops the
checkout inspection. Otherwise the checkout stage checks local tracking refs,
working trees and Git plan evidence. The journal stage identifies retired
approvals. This does not contact the upstream server. Apply still rechecks
catalog and Git evidence. Omit the flag for the original response shape.

On `workspace.update`, action `replan-remaining` takes the prior `planId`.
This retires the prior approval and prepares a fresh review for eligible,
unstarted projects only. The replacement carries the parent ID in `retryOf`
and inherits concurrency. Explicitly approve the replacement ID to pull.
Resuming an existing planned intent uses the same recovery path.
Only use `retry-failed` on completed reports. Inspect unfinished or
inconsistent Git outcomes in History before proceeding.

### Checkout evidence and session comparisons

Add `--include-checkout-heads` to `wrgr workspace restore-overview` to see
observed commits by relative path when multiple checkouts match. The same
flag applies to `workspace bundle-import FILE --phase checkout-overview`. Omit it for
the original response shape. The human-readable `wrgr session compare`
output includes the batch, five counts and each project's comparison state.
Use `wrgr session review` for an actionable restore review.
