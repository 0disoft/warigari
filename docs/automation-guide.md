# Automating Warigari from scripts and external LLMs

Use the installed `wrgr` or `warigari` executable. Both aliases call the same Go
core. Automation does not require a model API, built-in agent, MCP bridge, browser
session, Go compiler, or Node-based domain implementation. The npm launcher itself
still needs its documented Node.js runtime; direct native binaries do not.

## Discover before executing

```sh
warigari version --json --non-interactive
warigari schema --json --non-interactive
```

Check `implementedCommands`, not just the command catalog. Read `automation` for
the request/result schema URIs and byte limit. Command entries give argument
schemas, supported `requestModes`, `executionConfirmation`, `replayPolicy`, and
available `resultDataSchemas`. Resolve schema references from the returned local
registry; no external schema/network loader is needed.

Prefer a structured request when mapping every CLI flag is unnecessary:

```json
{
  "apiVersion": 1,
  "requestId": "req_00000000-0000-4000-8000-000000000001",
  "command": "workspace.list",
  "mode": "execute",
  "arguments": {}
}
```

```sh
warigari request --file request.json --json --non-interactive
```

Use a new valid prefixed UUIDv4 per new request. `--file -` reads one explicit
stdin document; the writer must finish/close it. There is no automatic prompt,
multi-request stream, shell interpolation, or generic raw Git command. Input is
strict JSON, at most 64 KiB. Duplicate keys, extra fields/documents, unsupported
versions, invalid scopes, and invalid choices fail without execution. Ordinary
request files are read, never modified. Put request ID and workspace ID inside
the document; wrapper flags for those fields are rejected.

## Plan, inspect, choose, apply

For first setup, request `workspace.create` in `plan` mode with explicit `name`
and existing absolute `root`. The response contains `data.plan.id` and the preview.
Inspect the actions/paths, then submit `plan.apply` with that exact ID and a new
request ID. Applying the saved plan is already explicit authorization of its
captured choices. Direct mutation execution instead requires `--yes`.

List workspaces to obtain actual IDs. A matching display name or GitHub URL is
not proof of identity. Workspace-scoped requests require `workspaceId`; global
requests omit it. A plan ID binds its own device and scope; an optional workspace
on plan show/apply/cancel/resolve must match. Never reuse another computer's plan.

Request `scan` for a selected workspace. Inspect `complete`, candidates, existing
IDs, and diagnostics. Select exact candidate IDs for a `scan.register` plan.
Parent categories are included by Go. `dry-run` returns an unstored preview;
`plan` persists reviewable intent. Neither means the files were changed.

A blocked plan is a successful query (`ok: true`, `status: planned`,
`data.plan.state: blocked`). Applying it fails with `PLAN_BLOCKED`, exit 3.
Choose only a listed conflict decision, then request `plan.resolve` with the
plan/conflict IDs. Each conflict ID appears once. Local/remote/skip/adopt choices
do not accept unrelated placement fields. `choose-placement` requires a name,
parent, or applicable path. Inspect and apply the newly returned plan. If revisions
or native identities changed, prepare a new review; `--yes` does not bypass it.

## Explicit selections and outcomes

Git mutation selects exact `repositoryIds` or explicit `all: true`, never an
implicit entire workspace. Do not combine them. A new clone can alternatively
supply a canonical `github` identity; name/category overrides apply to that source,
while existing catalog IDs own their placement. Mutation concurrency is 1–16,
default 4, with at most 128 selected repositories. Status is sequential local
inspection; fetch is a separately authorized remote observation.

Inspect `ok`, `status`, errors, and process exit before reading success data:

| Exit | Meaning                                                                    |
| ---- | -------------------------------------------------------------------------- |
| 0    | Successful query/preview/execution; inspect a preview's blocked state      |
| 1    | Unexpected internal failure                                                |
| 2    | Invalid arguments, schema/data version, request reuse, or invalid contract |
| 3    | Conflict, stale plan, selection, lock, or unmet precondition               |
| 4    | Authentication/authorization                                               |
| 5    | Dependency, platform, I/O, network, or Git execution failure               |
| 6    | Partial success; inspect durable item/action outcomes                      |
| 130  | Cancellation/interruption; inspect completed and uncertain work            |

A Git execution puts its typed batch in `data`, with per-repository `data.items`.
Partial status takes precedence over individual error classes. A partial folder
operation instead supplies operation ID/unapplied/possible-file-change evidence;
it does not invent repository items. Inspect the recorded operation before
resuming or selecting unsuccessful Git IDs for `operation.retry`. Retry returns
a fresh reviewed plan and cannot silently include a successful/unselected item.
Unknown commit counts are null, not zero. Reading status does not fetch.

JSON stdout is one envelope plus a newline, with no prompts, colors, logs, or
update banners. Parsing/validation errors also use the envelope. A result-output
failure, killed process, or broken transport cannot guarantee a complete reply.
If the client received no complete outcome, inspect durable state before retrying.
UI startup is the documented exception: one readiness envelope is followed later
by the server process's shutdown exit. Shell-internal completion uses its raw
protocol; use `completion SHELL --json` to export a wrapped script.

## Manual synchronization and removal

Explicitly authenticate/select an account before private catalog connection.
Structured/JSON login returns terminal instructions, never an interactive login
flow. API account choice does not override which Git credential helper/SSH agent
owns transport.

Plan/apply `sync.connect`, then separately plan/apply upload or download. On a new
computer download before creating unrelated shared workspace IDs. Attach each
received workspace to its own existing local root; place parent categories, then
select missing clones. Metadata acceptance does not move/delete folders or clone
unselected repositories. Paths and bindings stay device-local.

Removal always carries an explicit `removalPolicy` (`keep-files` or `quarantine`)
in structured requests and non-interactive/JSON flags. Quarantining repository
subtrees additionally requires acknowledgment of unknown Git risk. A generic
confirmation cannot choose removal or authorize overwrite. Remote removal leaves
local orphan bindings until that computer explicitly chooses its policy.

## Replay and uncertain effects

Keep the original body and request ID when checking durable mutation results.
Changing input with a recorded execution ID is rejected. Prefer explicit operation
inspection after an unknown transport outcome, then follow that operation's
recorded recovery rules. Catalog push resume verifies the recorded commit rather
than pushing again. Do not blindly send a new ID to repeat an unknown write.

Request IDs are not a universal exactly-once service. Command `replayPolicy`
distinguishes durable execution, saved-identity operations, new observations,
confirmed idempotent account settings, and digest-guarded metadata recovery.
Changing a confirmation flag cannot expand captured targets. Cancelled work keeps
completed effects; neither cancellation nor metadata backup rolls files/remotes
back automatically.

## Checked-in Node client

[automation-client.mjs](../examples/automation-client.mjs) uses only Node built-ins:

```js
import { WarigariClient } from './examples/automation-client.mjs';

const client = new WarigariClient();
const { result, exitCode } = client.request('workspace.list');
if (!result.ok) {
  // Inspect the structured errors/outcome before choosing the next request.
  process.exitCode = exitCode;
} else {
  console.log(result.data.workspaces);
}
```

The client never confirms or retries automatically. Pass `confirm: true` only
for an already explicitly chosen direct mutation. Save the returned outcome and
request ID before choosing subsequent work. The client returns failed/partial
results as values, not hidden successes. The example is source for automation
authors, not a separately published SDK or model integration.

By default the example adds no process timeout beyond the core's bounds. Set
`timeoutMs` only with an unknown-outcome inspection strategy: terminating a client
may leave completed/uncertain effects. The response buffer is limited to 32 MiB.
For full output validation, compile the advertised schemas in your preferred
validator. Missing payload-schema metadata means a command-specific API-v1 object,
not permission to validate it as some other journal format.
