# Device migration and verification

## Choose a route

Use **Set up this computer** for the destination. Connect the catalog or
select **Offline Git package** for a local transfer. Use **Catalog sync**
to rehearse a migration before moving projects. A current catalog means the
portable metadata agrees. Check placements on this computer separately.

1. Review the destination root. Reconnect an existing checkout only after
   its identity and origin are verified. Leave occupied or ambiguous paths
   for manual review.
2. Choose projects or shared profiles. Check the approval summary before
   applying each step. Reopen the saved setup to re-evaluate missing work.
3. Run **Verify setup**. Compare checkout, revision, runtime, and credential
   results. **Save JSON** exports the current report including local paths,
   tool information and any requested credential names. Keep it private.
4. Review conflicting runtime versions under **Development environment**.
   Engine declarations may combine supported intervals with `||`. Invalid
   alternatives require manual review. Dev Container evidence may show
   `image`, `build`, or `dockerComposeFile` for strict JSON. Inspection
   never executes container configuration or exposes hook contents.

### Independent groups

```sh
wrgr setup plan --workspace WORKSPACE_ID --mode all --continue-independent --json
wrgr setup resume SETUP_ID --json
```

By default a failed clone group stops setup. For all or selected projects,
the optional switch continues to the next independently validated group after
finalized Git failures. Cancellation, a stale target, lost evidence or an
unrecognized error still stops execution. The command reports partial failure
even if subsequent groups succeed. The saved setup links failed batches to
their Git operation so you can review the recorded reason and select individual
retryable repositories. Resume to review remaining projects. A fresh
approval is required before retrying. Profile prefetch reduces concurrency
following unsuccessful seed preparation and gradually restores the selected
limit. The limit remains an upper bound.

### Offline packages

Create a package with [transfer export](contracts/cli.md#offline-transfer).
Select the file and, for an incremental transfer, the matching full base.
The local server streams a fresh copy into a private temporary directory for
each request. The combined HTTP request limit is 16 GiB, including multipart
overhead. Allow additional space for unpacked objects and verification. For
larger files use the CLI. A checksum verifies integrity, not authorship.
Only use packages from a trusted source.

Inspect first. Review the metadata import, approve it and connect a local
workspace folder. Review missing clones and confirm the listed destinations.
After a failure repeat the review to discover remaining work. Verify the
result to compare commits, runtimes and credential availability. Existing
files are preserved. Import and clone approvals are independent.

## Private HTTPS checkout

```sh
wrgr private-checkout https://git.example.org/team/app.git /projects/app --host git.example.org --json
wrgr private-checkout https://git.example.org/team/app.git /projects/app --host git.example.org --review DIGEST --yes --json
```

Use an existing absolute parent outside application storage and an unoccupied
folder. The preview reads the default HEAD on the named host. Confirmation
requires the same URL, parent identity, destination and commit. The result
uses a detached HEAD. Review and register the new checkout through discovery
if desired. Failed staging directories are preserved for inspection.

| Capability | GitHub.com | GitLab.com | Other Git HTTPS servers |
| --- | --- | --- | --- |
| Browse using a provider CLI | Yes | Yes | No |
| Reviewed default HEAD checkout with private-checkout | Yes | Yes | Yes |
| Shared origin in a v2 catalog | Yes | Yes | No |
| Private catalog transport | Yes | No | No |

The private command supports standard HTTPS hosts and group subpaths.
Use Git credentials configured on the device. Embedded credentials, URL
rewrites, redirects and custom ports are unsupported. This command does
not create a provider account or a shared source record.

## Selective recovery

The sync preview counts all changes and lists the first 100 changed entities
in stable ID order, with changed fields and names when available. Compare the
common baseline with local and remote values before resolving a conflict.
To recover a single repository's tags and description from a local snapshot,
use its original workspace and repository IDs.

```sh
wrgr storage backups --json
wrgr repo edit REPOSITORY_ID --workspace WORKSPACE_ID --metadata-backup BACKUP_ID --plan --json
```

Inspect the normal edit plan and apply it through the existing approval
flow. Folder placement, source, credentials and other projects are untouched.

## Editor workspaces and jobs

```sh
wrgr session review PROFILE_ID --json
wrgr session workspace PROFILE_ID /projects/work.code-workspace --json
```

The editor export requires verified local bindings at the pinned commits.
It writes only the folder list to a new file. The absolute paths are specific
to this device. Open the file in a compatible editor. This does not install
extensions, run tasks, change branches or transfer uncommitted edits.

Recent and favorite profile IDs use browser-local storage. Changing the local
UI origin or clearing storage can reset them. The current tab records accepted
job IDs and command names for status recovery. Refreshing checks outstanding
jobs without starting queued work. Review history if a status is unknown.
