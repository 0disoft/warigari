# Using the local workbench

Run `wrgr ui` (or `warigari ui`). The foreground process serves the bundled UI on
loopback and opens a private one-time launch link. With `--no-open`, open the
private launch file printed in the terminal. Do not share that file. Closing a
tab does not stop the server; stop it in the terminal when finished.

An open tab reconnects to the same page when the server restarts on the same
port and its session is still valid. Use `wrgr ui --no-open` to restart without
opening another browser tab. If the server is back up and the tab shows a
connection error, select **Reconnect**. Using the app extends the local session.
After two hours without interaction or after logging out, use a fresh private
launch link to sign in again.

Use the language selector in the top bar to switch between **English** and
**한국어**. Warigari starts in Korean when the browser's preferred language is
Korean, and in English otherwise. The browser remembers an explicit selection
across local launches. Changing the language keeps open forms and previews.
Project names, file paths, Git references, and technical diagnostics retain their
original values.

Use **Appearance** in the top bar to choose **System**, **Light**, or **Dark**.
System follows your device's appearance and updates when it changes. Your
browser remembers the choice across local launches.

## Choose how to start

The sidebar opens a separate view for each menu item. In a narrow window, use
the menu beside the logo. Use the browser's Back and Forward buttons to revisit
views. Switching views keeps open forms and previews for the current session.

**Overview** shows the default workspace on this computer. **Open projects** opens
that workspace directly. **Items to review** appears when a workspace needs a
local root or files need placement review. Follow a row's link to the relevant
item in **Catalog sync**. These links open the review controls. The overview also
shows the connected catalog repository or a link to set one up.

On first use, choose **Set up a workspace** for a local folder or **Restore from
another computer** for an existing catalog. In **Workspaces**, select an
existing folder, preview the workspace, and apply its settings. The first saved
workspace becomes the default. Workspace roots must exist and cannot overlap.

The default workspace appears above the other workspaces. Select a configured
workspace's name to open its projects. Choose **Use as
default** on a configured workspace to review changing the default on this
computer. **Change root** opens an editor below the selected row and shows
both paths in the preview. Existing folders stay in place. Use **Add workspace**
to create an additional workspace.

On another computer, use **Restore from another computer** instead of creating
an unrelated workspace with the same name. Connect/download the shared catalog,
then use **Assign local root** to attach each downloaded workspace to an existing
folder in **Catalog sync**. Roots are local choices; another computer's absolute paths are never downloaded.

After connecting a root, choose **Project to restore** in the restore guide or
in **Catalog sync**. The project list shows verified connections, projects that
still need review, and the result of the selected project's review. Search by
path and select a repository. Projects that are already connected show their
actual folder. For an unconnected project, choose **Review this project**.
Warigari searches the selected workspace root using its discovery exclusions.
Matching unbound checkouts are listed with their paths, branch and local change
status when available. Review and connect one to keep working at its current
location. If you choose a new clone, review the destination, clone count and
required parent folders before applying. An incomplete scan is marked explicitly.
If a path is occupied, review the conflict in the same panel. You can check a
parent's binding or review another placement before cloning.

### Restore from a workspace file

In **Catalog sync** or the restore guide, open **Transfer a workspace file**.
Download a whole workspace or select a category subtree. An export contains
portable IDs, the paths implied by the category tree, and GitHub repository
identities. Ancestors are included so a subtree keeps its original paths.
Device roots, actual bindings, scan settings, repository notes, credentials,
and project files stay on the source device.

On the receiving device, preview the JSON file and inspect any ID, workspace
name, or relative path conflicts. A conflict prevents applying the import. A
successful import adds catalog metadata and preserves the receiving device's
existing roots and bindings. Open **Review imported projects** to attach a
local folder, verify an existing checkout, or preview an explicit clone.
You can import without a GitHub login or a network connection.

The CLI uses the same review and validation:

```sh
warigari workspace export --workspace WORKSPACE_ID --output development.json
warigari workspace import development.json --json
warigari workspace import development.json --expect-review REVIEW_DIGEST --yes
```

Use `--category CATEGORY_ID` to export a subtree. Export writes a new file.
If the reviewed file or the local metadata changes, preview the import again.

### Move a workspace with a restore bundle

In **Transfer a workspace file**, open **Export restore bundle**. Choose the
workspace or category, select the repositories whose commits to pin, and
explicitly select any GitLab mappings to include. Choose HTTPS or SSH when
capturing pinned commits. The bundle contains the
portable catalog and optional pins and mappings.

On the receiving device, preview and apply the bundle's workspace structure.
Review any included GitLab mappings and approve the ones to apply. **Review
imported projects** opens root assignment and the checkout review from the
same file. To resume on another session, open the same bundle again. Verified
checkouts and recorded clone outcomes are read from that device.

```sh
wrgr workspace bundle-export --workspace WORKSPACE_ID --repo REPO_ID --gitlab GITLAB_REPO_ID --output bundle.json --json
wrgr workspace bundle-import bundle.json --json
wrgr workspace bundle-import bundle.json --expect-review REVIEW_DIGEST --yes
wrgr workspace bundle-import bundle.json --phase mappings --json
wrgr workspace bundle-import bundle.json --phase mappings --approve GITLAB_REPO_ID --expect-review MAPPING_REVIEW --yes
wrgr workspace attach --workspace WORKSPACE_ID --root LOCAL_FOLDER --yes
wrgr workspace bundle-import bundle.json --phase checkouts --json
```

### Restore published commits

In **Project to restore**, select checkouts and open **Restore exact commits**.
Choose HTTPS or SSH and select **Verify selected commits**. The review reports
the outcome for each repository and downloads the verified commits. The file
references catalog repositories by ID, desired path, and canonical remote.
Fetch the registered remote first if local tracking refs are out of date.

Open the manifest on the destination and review each project. You can reuse an
exact checkout, connect a matching local folder, or approve a detached clone
that is verified before publication. A different checkout stays in place.
An alternate name creates a separate, unbound checkout next to the catalog
destination when its parent has already been placed. The original binding
continues to identify the original checkout. Select and configure a tracking
branch in Git before using push or pull from a detached checkout.

```text
wrgr workspace restore-capture --workspace WORKSPACE_ID --repo REPO_ID --transport ssh --output restore.json --json
wrgr workspace restore-next --manifest restore.json --workspace WORKSPACE_ID --json
wrgr repo clone --workspace WORKSPACE_ID --repo REPO_ID --revision COMMIT --expect-remote github.com/OWNER/REPO --plan --json
wrgr plan apply PLAN_ID --yes --json
```

`workspace restore-manifest` still requires every selected commit to verify and
uses HTTPS by default.

For a matching unbound checkout use `repo bind --path` with
`--expect-directory-identity` and `--expect-commit` before approving the plan.

### Restore several workspaces from a shared profile

In **Catalog sync**, open **Shared restore profiles**. Choose a profile or
create one from a placement JSON file, a pinned workspace bundle, a restore
manifest, or the current device's saved selection. Preview the change before
saving. Use **Append to existing placements** to add another workspace's pins
to a profile. Share the saved profile through the normal catalog upload flow.

Assign local workspace roots on the receiving device. **Review profile
restore** shows which folders can be reused, bound, or cloned at the requested
commit, and which need attention. Approve the reviewed placements to start an
execution. **Recorded restore progress** reopens the latest run for the selected profile. After an
interruption, review the profile again before approving the remaining work.

Earlier settings are available under **Previous revision**. Review and save
the rollback to create a new profile revision. Files are affected only by a
separate approved restore.

### Exchange a Git .repos file

The same restore panel can export selected published commits as a YAML `.repos`
file or review a Git `.repos` file from another tool. Select the destination
workspace first. The import preview matches existing catalog paths and canonical
remotes, keeps their IDs, and shows any conflicting paths. Confirm the import to
register missing categories and repository entries. Review and approve the
checkout plans separately.

GitHub.com and GitLab.com are supported using HTTPS or Git SSH URLs. Exact
commits, named branches and tags, and omitted versions (default branch) can
be imported. When a branch and tag share a name, disambiguate by specifying
`refs/heads/NAME` or `refs/tags/NAME`. An existing checkout is never switched.
Use an exact commit to confirm it matches a versioned entry or review a separate
checkout. Each `.repos` selection can contain up to 128 repositories and the
input YAML is limited to 48 KiB. See the [vcs2l format documentation](https://github.com/ros-infrastructure/vcs2l#exporting-and-importing-sets-of-repositories).

```text
wrgr workspace repos-export --workspace WORKSPACE_ID --repo REPO_ID --output projects.repos --json
wrgr workspace repos-import projects.repos --workspace WORKSPACE_ID --manifest-output restore.json --json
wrgr workspace repos-import projects.repos --workspace WORKSPACE_ID --expect-review REVIEW --yes --json
wrgr workspace restore-pinned restore.json --workspace WORKSPACE_ID --json
```

### Keep a restore selection on this device

The browser's single-project and saved-selection previews use the same local
read command. Pass the revision from `wrgr workspace restore-selection` to
review a saved selection, or repeat `--repository` to review explicit IDs.

```text
wrgr workspace restore-review --workspace WORKSPACE_ID --selection-revision REVISION --json
wrgr workspace restore-review --workspace WORKSPACE_ID --repository REPOSITORY_ID --json
wrgr workspace restore-next --workspace WORKSPACE_ID --selection-revision REVISION --json
```

The saved restore screen uses `workspace restore-overview`. It shares the
placement states and previous-attempt summary with exact-commit manifests and
shared profiles. Use **Show remaining placements only** to hide currently
verified checkouts. Review
an existing checkout to keep its branch and local changes, or preview a new
clone if the destination is free. The saved review links to Recovery & history
when a prior restore needs attention. If the workspace changes after review,
review the project again before approving its bind or clone plan.

When you approve a saved-selection clone or checkout connection, the workbench
records its plan under **Restore progress**. Reopen the restore view after a
restart to see completed groups and those that need review. **Review remaining
projects** opens a fresh preview from the saved selection or a shared profile.
For interrupted work, follow the operation
link to inspect or stop the old operation before approving a retry.

```text
wrgr workspace restore-apply PLAN_ID --workspace WORKSPACE_ID --selection-revision REVISION --yes --json
wrgr workspace restore-progress --workspace WORKSPACE_ID --json
```

Use `wrgr workspace restore-outcome --workspace WORKSPACE_ID --json` to verify the latest
clone in that workspace, or add `--plan PLAN_ID` for a specific attempt. The report shows both
the recorded operation result and whether each checkout is still connected at the planned path.

Use **Check expected folders** to inspect catalog paths and saved previous paths before
searching the whole workspace. The CLI offers the same scope with
`wrgr workspace restore-next --workspace WORKSPACE_ID --repository REPOSITORY_ID --preferred-only --json`.
Run the full review to find checkouts in other folders and to get clone recommendations.

The report includes matching checkout evidence and eligible clone groups. It
creates no saved plan and changes no files. To restore, choose a checkout or
clone group and preview the corresponding bind or clone plan before applying it.

In the project restore list, select the projects you want to revisit and choose
**Save projects on this device**. The workbench loads those repository IDs
the next time you open the restore list. **Show selected projects only** narrows
the list. A moved project shows its earlier path. A missing item stays selected
until you remove it, and an occupied path or unverified binding remains visible
for review. Each project still uses the normal checkout, placement, or clone
preview before anything is changed on disk.

Choose **Review saved projects** to inspect the whole saved selection. One
local scan finds matching checkouts. Review a specific folder before connecting
it, even when only one matches. When a scan is incomplete, the review shows
observed matches and leaves unconfirmed projects out of the new clone groups.
A clone group uses the standard clone preview and requires separate approval.
Only projects in the approved group are cloned, including their needed parent
folders. Review the saved projects again after applying a group or connecting a
folder to see the updated state.

Selections are local to a workspace on this device and are excluded from both
GitHub sync and offline workspace exports. In the CLI, read the current revision
before replacing the selection:

```sh
warigari workspace restore-selection --workspace WORKSPACE_ID --json
warigari workspace restore-selection --workspace WORKSPACE_ID --expect-revision=REVISION --repository REPO_ID --yes
```

Repeat `--repository` to save the complete set. Use `--expect-revision=` when
the reported revision is empty, or `--clear` to remove the current selection.

## Publish a project folder

In **Projects**, select the workspace and open **Publish a project folder** below the repository list.
Choose an existing folder inside that workspace or enter its relative path.
Use a folder that has not been initialized with Git. Enter the GitHub
repository name and optionally an owner. By default, the selected GitHub
account is the owner. Set your Git author name and email before publishing.

Review the private destination and select the files for the first commit.
Warigari omits ignored files, common generated directories, linked files, and
common local credential filenames from the review. **Publish privately and
register** initializes Git, creates and pushes the first commit on `main`, and
registers the folder at its current path. Existing source files stay in place.
If a later step fails, review the same folder and destination to continue.
If GitHub creation has an uncertain outcome, inspect the remote before trying
another creation. Use **Catalog sync** separately to share the registration
with other devices.

## Discover and organize

**Projects** opens the active workspace by default. Use the workspace selector
to switch roots. The table keeps categories and repositories in one hierarchy
and shows each repository's branch, incoming and outgoing counts, and status.
Choose a folder name or its arrow to hide or show its contents. Use **Collapse
all folders** or **Expand all folders** to change the whole tree. Folding a folder
clears the selection of repositories it hides. Search and filters reveal matching
items inside folded folders, and clearing the filters restores the browsing view.
Search by name, path, or tag, or use **Needs review only** to find placements or
bindings to check. The selection checkbox only selects visible repositories.
Changing the search or filter clears the selection and its Git preview.
Use **All Git statuses** to show only repositories with incoming commits,
outgoing commits, or uncommitted changes. The commit filters use the known counts
for the current branch and its configured upstream. The uncommitted changes
filter includes staged, unstaged, and untracked changes. The project list loads
before Git inspection and displays up to 40 rows per page. Warigari checks
linked repositories on the current page and selected repositories. Filters use
observations already available, including cached observations marked stale.
Use **Refresh Git status** to inspect local changes and tracking references
for the entire workspace before filtering across all pages.

Select **Hide archived repositories** to hide projects whose GitHub repositories
are confirmed archived. The filter uses the selected GitHub account. Local-only
projects and repositories whose status could not be checked stay visible.
**Refresh project paths** also rechecks archive status while the filter is on.

Use **Open folder** on a repository row to open its verified local directory
in your system file manager. On narrow screens, look for the open-folder icon.

Choose **Edit** on a repository to set optional comma-separated tags and a
one-line description. Both appear under the project name and in catalog transfer
previews. The tag filter lists up to 12 tags shared across repositories and
shows how many repositories use each. Type part of a tag in the search box to
find it even if only one repository uses it. Select a tag to filter by its exact
value. The matching projects' parent folders stay visible. Upload or download
the catalog to share project details between devices.

Use **Scan folders** to open the exclusion form, then choose **Start scan**.
The scanner stops at Git roots. Review the diagnostics and select discoveries
before previewing registration. Registering selected items preserves files in
place and includes required parent categories.

For a fork with both `origin` and `upstream`, choose the GitHub repository to
record in the catalog beneath the matching scan result. Then select the checkout
and preview registration. The Git action preview shows the effective read and
push destinations. Git's tracking branch controls reads. If the branch tracks
the original, set its Git push remote to your fork to push there from Warigari.

A checkout with one recognized GitLab.com project shows its project path and
registers it as a device-local mapping. When GitHub and GitLab.com remotes or
distinct supported projects share a checkout, select the named remote before
previewing. In the CLI, pass `--remote CANDIDATE_ID=REMOTE_NAME` to `scan register`
for a multi-remote checkout. Workspace bundles can carry the reviewed GitLab
mapping to another device. For GitLab forks and mixed GitHub/GitLab checkouts,
fetch and pull use the named tracking remote. A push must target the registered
project, and the preview lists the read remote, push remote, and destination branch.
Warigari rechecks the effective URLs and branch before applying the plan.

Choose **Add category** to create a folder or use **Change to prepare** to
register an existing repository or remove the workspace from the catalog.
Choose **Edit** on a row to see its catalog and actual paths and prepare an
edit, binding verification, or removal. Renaming or moving a bound category
moves its contents, including repositories and uncommitted local files. Preview
before applying. An occupied destination must be resolved explicitly, and a stale
plan must be reviewed again.

Removal offers keeping local files or moving selected folders to recoverable
quarantine. Quarantining repository subtrees needs explicit acknowledgment of
unknown Git risk. The workspace root is always preserved. In **Recovery & history**,
**Needs attention** shows interrupted work, recoverable folders, and Git work
that may need a retry. Review a restore or retry beside the affected item before
applying it. **Finished operations** shows completed work and stopped folder
operations, newest first, with up to 20 entries per page. Use **Previous** and
**Next** beside the heading to browse older entries. Stopping an operation
preserves completed moves.

Select **Check stored copy** before deciding whether to delete a quarantined
folder. A missing copy and a copy whose identity cannot be verified are
different outcomes. Neither permits deletion. For a recoverable copy, read
the warning, acknowledge the risk, select **Review deletion**, and check
the original path and operation ID. **Permanently delete copy** destroys
that copy, including unpushed work. A replacement at the original path
and the OS trash remain untouched. After an interruption, inspect the
existing operation before attempting to resume it.

## Connect and synchronize

Automatic check times refer to the current process and catalog connection.
A retry can run before the next regular check. The expanded history may
contain older sessions and checks whose trigger is unknown. App release
checks have a separate history.

**GitHub account** checks GitHub CLI accounts when you open the page. If you need
to sign in, run the displayed command in a terminal, then choose **Inspect GitHub
accounts**. Choose **Use this account** on the intended row. This also changes the
active GitHub CLI account. Git uses your existing credential helper or SSH agent.

The private repository controls are on the same page. Leave the owner blank to
list repositories for the selected account. To create a private repository, enter
its owner and name, preview the request, and confirm it. Review a new preview if
you switch accounts.

Open **Catalog sync** to review transfers in **GitHub catalog repository** and device
changes in **Local folder placement**. The connection form is visible on first
use. Use **Change connection** to edit a connected repository.
When connected, compare the repository, branch and accepted commit above
the automatic checks. The upload and download previews are directly
available below those checks. Compare the local and remote values before
choosing how to resolve a conflict. Approve only after reviewing the result.

Connect an existing private GitHub repository or preview the creation of a
new one. Choose the repository's branch. The default is `main`. Start an upload
or download from its own row and review the preview there before applying.
The repository summary shows the last commit accepted by this computer.
The portable catalog excludes local roots, credentials, caches, folder
contents, and uncommitted changes.

On each computer that has connected the same private repository and branch,
Warigari checks for updates at startup and every five minutes while the local
UI process runs. It accepts conflict-free catalog changes and refreshes the
project list. Use **Download preview** to review a reported conflict. Start
the UI with `wrgr ui --no-auto-sync` for a manual-only session.

The catalog and diagnostics views distinguish the latest attempt from the latest
successful download or unchanged result for this running instance and connection.
Changing the repository, branch, account, or transport changes that scope.
A timed retry is shown separately from the regular deadline. Older interval
records cannot reliably distinguish retries and are marked as unknown.
The saved history lists up to twelve observations per kind. App release checks
have their own schedule and are never counted as catalog checks.

A catalog preview belongs to its current selection and workbench revisions.
After navigation or a conflicting change from another tab, open a fresh preview
before approving. Closing a preview restores keyboard focus when possible.

Conflicting portable values require an explicit local/remote choice. Structural
conflicts can require choosing a complete local or remote catalog. Accepting a
catalog does not mean its physical layout has been applied.

On a receiving computer, assign local roots and preview missing clones
individually or select a batch in **Projects**. The preview lists the missing
parent folders for each selected repository. Applying it creates and binds
those folders as their repositories are placed. A folder already present
without a matching verified binding needs explicit review.

In **Local folder placement**, search by a repository name or path and use
**All work types** to narrow the pending list before opening a preview. Browse
matching tasks 20 at a time with **Previous** and **Next**. Use separate placement
plans for moving existing bindings or creating folders by themselves. Local-only
repositories need an explicitly verified existing copy.

Remote removals retain local folders as orphans. Decide on this computer whether
to retain the association, unlink while keeping files, or explicitly quarantine.
Use **Transfer history** to inspect the accepted commit or verify a recorded
transfer. Stopping a transfer preserves work that has already completed.

Notifications in the lower-right corner show progress and outcomes for catalog
transfers, local placement, Git work, folder scanning, project registration,
and folder restoration. Automatic sync shows a notification when it applies
catalog changes. Successful notifications close after six seconds. Dismiss
other results after reviewing them.

Enable **Automatically upload catalog changes** in **Catalog sync** to send
local catalog changes from this device. Upload or download once to establish a
baseline. After the last detected edit, Warigari waits one minute. A new edit
restarts the wait. If a conflict is detected, open **Preview upload** to review it.
The option is stored for the current private catalog connection, and the
transfer history labels completed uploads as automatic.

## Set up this computer

Use the navigation entry on a new or existing computer. Follow the GitHub
account and catalog links for sign-in and download. Choose a workspace and
connect its local folder. Select all projects, individual projects, a saved
session, existing folders only or catalog only. Optionally specify vault
entry names. Review setup creates a local checkpoint.

Read the paths, actions and tool versions before confirming a step. For
ambiguous checkouts, use the project and placement views to resolve the
choice. Return to Saved setups and resume after each manual change or a
restart. Verify setup checks current evidence. Stopping a setup keeps all
existing and already restored projects.

## Workspace health

On Overview, the primary linked workspace shows recorded status first. Compare
the accepted catalog with the last automatic check and note the observation
time next to each recorded Git branch. Filter by a count or review Recommended
next steps. Inspect a project or the workspace for a fresh checkout and runtime
check. For more than 512 projects, inspect one page at a time. Enter optional
vault entry names separated by commas or spaces to check availability.
Ready applies only to the checks requested and can include a dirty checkout.
Select Recorded data only to return from an inspection to all saved projects.
Review the suggested action separately before making changes.

### Update workspace

The update controls are visible on Overview for linked workspaces.
Choose **Check without fetching** to compare local tracking information.
**Fetch and review** contacts the remotes. Check the verification time on
each row. A matching tracking branch may be stale if no fetch succeeded.
Review ready branches before approving the fast-forward. **Last update
report** shows counts for the full run, even when a filter is active.
Reports from older versions may lack verification details.

If catalog review is required, review the download and use **Return to
workspace update**. After a restart, open Overview for the same workspace.
Compare changed paths, removals and device exclusions before confirming
the remaining original targets. Newly added projects require a separate
update. The previous approval does not carry over to a new plan.

For a pending project, **Exclude on this device** keeps it out of default
placement, restore and update selections. Review removal of a linked
checkout separately first. **Return to pending** makes an excluded project
eligible again without cloning it. Other devices retain their own choices.

## Git work and fresh views

Select repository checkboxes in the project table, choose a Git operation, and
use **Preview selected Git work** before applying. Use **Clone from GitHub** for a
new repository and select its destination category. Review an item's upstream
and last inspection or fetch time in its **Edit** panel. Fetch checks the remote.
**Refresh Git status** reads local tracking references. A dash indicates an
unknown commit count.

Use **Clone from GitLab** to browse projects and branches with the active
GitLab.com account in `glab`. You can also enter a namespace/project path or
GitLab.com URL and optionally a branch. Use **Check Git transport access** to
check the selected HTTPS or SSH credentials separately. When the catalog
already contains the same project, reuse its unlinked placement, link an
existing folder, or explicitly choose a separate clone. Review the destination
and branch before applying. If the shared source conflicts with a device
mapping, review the mapping in the repository's edit panel before you restore.

Independent batch items can succeed while others fail. Review each item and use
history to select only unsuccessful items for a fresh retry plan. Retry selections
belong to their individual operations; they never silently expand to all projects.

UI changes refresh related panels after completion. After a CLI change, choose
**Refresh workbench** to reread all local views. This does not fetch Git, upload,
or download. In-progress previews still undergo the core's revision checks before
execution. A browser reload preserves the selected navigation section, while
workspace management still requires an explicit selection.

## Diagnostics and updates

**Diagnostics & updates** shows local tools and the configuration, data, and
cache paths directly on the page. On narrow windows, the paths appear below
the tool list. The installed version and available updates appear below both
sections. Package-installed sessions check once on entry. Select
**Check for updates** to refresh availability. Package installs use the installed
launcher to apply a reviewed update after the UI stops. Official ZIP builds
check and install updates in the background. The next launch uses the updated
executable. See the [installation guide](install.md) for both workflows.

If metadata cannot be read, use the workspace recovery panel to preview a selected
backup before restoring it. Metadata recovery does not undo physical folder moves.
Unsupported or unknown data is preserved and blocks writes. See the phase records
for tested guarantees and platform/integration checks still pending.

### Hand off work to another device

1. In **Overview**, expand **Git activity and device handoff** under a linked
   workspace. Counts use recorded local Git observations. The 15-minute age
   filter uses inspection time. Incoming and outgoing counts use the local
   tracking ref, which may predate the inspection. Open a project link for
   its Fetch, Pull and Push controls.
2. Select up to 2,048 linked projects and choose **Refresh Git status** for
   a local check. **Select visible** replaces the selection with the filtered
   list. Choose HTTPS or SSH and **Check handoff** to verify remote publication.
3. Resolve local edits, divergent histories and missing upstream or access
   problems, or select a smaller set and check again. With a v2 catalog,
   enter a unique session name and review the branches and exact commits.
   Only verified, ready projects enter the numbered batches of up to 128.
   Use **Preview session** and **Save session** for each batch. Saving repeats
   verification and records the approved pins. If a save fails, choose
   **Check handoff** within that batch. A completed batch shows its existing
   profile ID and revision. Environment checks still accept up to 512 projects.
4. Sync the catalog on both devices. On the destination, assign the local
   workspace root and open **Catalog sync → Shared restore profiles → Work sessions**.
   Select a session and inspect the proposed checkout actions and any local
   edits before approval. A checkout at another commit needs manual review.
5. Compare **Saved** and **This device**. **Show differences only** includes
   local edits, changed branches, unverified history and remaining placements.
   Filters only affect the display. The restore button still targets the
   reviewed profile. The counts compare local Git objects with the saved
   commit, even when the remote has since moved. A shallow checkout or a
   missing saved commit can prevent comparison. Review never fetches, moves
   HEAD or switches branches.

Only committed, verified revisions travel through the profile. Branch names
identify the source work. A new checkout uses the pinned commit and may have
a detached HEAD. Existing branches and uncommitted files stay on their device.

### Rehearse a migration

Open **Migration rehearsal** in **Catalog sync**. Choose a workspace already in
the catalog or select a workspace bundle. Enter an existing target folder to
inspect, or use the workspace's connected root. Optional vault entry names
check availability on this device.

The report identifies matching checkouts, repositories that need a clone, and
placements that need review. Existing checkouts can show uncommitted changes
and static tool requirements. A required commit in a bundle is checked
against the available checkout. **Check Git read access** uses local Git
credentials and checks up to 32 distinct remote and transport combinations per
batch. Continue one batch at a time or check all remaining routes. Stopping
retains the last completed batch on this screen. Retry failed routes separately
when all batches finish.
Rows without an observation show an unverified result. Git read access does
not establish that every required commit is available remotely.

Use **Continue to bundle import review** to open the same file in the existing
import approval panel. For a catalog workspace, continue to the existing
checkout review or open Workspaces to connect the selected root. At the linked
root, filter results and select projects for a fresh review. Filtering keeps
off-screen selections. **Select ready projects** resets the selection across
all rows. Review checks the selected IDs again before offering bind or clone
previews. The device's saved selection is independent of this temporary list.

### Check saved project readiness

In Catalog Sync, open **Workspace readiness** below the saved restore selection.
The local report checks the root, checkout identity, tools, and explicitly named
vault entries. To inspect it from a terminal, use
`wrgr workspace readiness --workspace WORKSPACE_ID --json`. Repeat
`--repository` to check an explicit selection and `--credential` to specify
entry names. The report contains no credential values.

Enable **Check project tool requirements** or pass `--project-tools` after
restoring projects. For verified checkouts, Warigari lists recognizable versions
from `.tool-versions`, `mise.toml`, `package.json`, and `go.mod`. Package JSON
reports engines and the pinned package manager. A Go module reports its
minimum Go version and any suggested toolchain. It also flags
`.devcontainer.json` and `.devcontainer/devcontainer.json` if present. A PATH
match confirms only the command name, including possible version-manager shims.
Review actual versions and any flagged declarations or container settings before
using them. This report does not evaluate templates, start containers, install
dependencies, or run project commands.

Enable **Compare installed tool versions** or pass `--project-tool-versions`
to compare supported requirements with local executables. Checks report a
match, mismatch, missing executable, or manual review. Basic numeric npm
ranges are supported. Range unions and unfamiliar syntax require manual
review. Dynamic declarations, version-manager
shims and unrecognized launchers require manual review. Warigari queries
recognized local executables from outside the checkout and does not run
project scripts or install tools.

Use the next step beside each result to connect a root, open tool diagnostics,
or review matching checkouts and new clone options.

To test Git read access, choose HTTPS or SSH and click **Check remote read
access** beside the project. Git checks the remote HEAD using this device's
existing Git credentials or SSH agent, and the result includes its check time.
A missing remote, authentication failure, connection problem, and inconclusive
result are shown separately. An access check does not create a checkout.

```text
wrgr workspace remote-access --workspace WORKSPACE_ID --repository REPOSITORY_ID --transport https --json
```

### Restore a GitLab.com checkout

For an existing local-only catalog project, open **GitLab.com remote on this
device** in Projects or the selected project in Catalog Sync. Enter its
namespace/project path, including any subgroups, and save it. To register a
project first, add its existing working folder in Projects.

To move mappings to another device, first bring over the matching catalog
workspace. In **Transfer a workspace file**, open **Transfer GitLab mappings**.
Select repositories and download the mapping file. On the receiving device,
preview it and select the individual additions or replacements to apply.
The file contains stable repository IDs and GitLab.com project paths.
Each file contains up to 48 mappings. Filesystem roots and credentials stay local.

```text
wrgr workspace gitlab-export --workspace WORKSPACE_ID --repository REPO_ID --output mappings.json --json
wrgr workspace gitlab-import mappings.json --workspace WORKSPACE_ID --json
wrgr workspace gitlab-import mappings.json --workspace WORKSPACE_ID --expect-review REVIEW --repository REPO_ID --yes --json
```

To share mappings through a connected private catalog, open the upload preview,
select repositories under **Share selected GitLab mappings**, and preview again
before applying. The selected mappings and `catalog.json` go into the same
commit. Ordinary uploads preserve the existing mappings, including entries
shared by another device. The file contains repository IDs and GitLab project
paths.

On the receiving device, download the catalog. Under **Transfer a workspace
file**, choose the workspace, then open **Import GitLab mappings from the
private catalog**. Review the existing mappings and approve the entries to
apply. An unrelated checkout at the intended path blocks the mapping.
Catalog download alone leaves the local GitLab mappings untouched.

```sh
wrgr sync upload --gitlab-repository REPO_ID --plan --json
wrgr plan apply PLAN_ID --yes --json
wrgr workspace gitlab-import --catalog --workspace WORKSPACE_ID --json
wrgr workspace gitlab-import --catalog --workspace WORKSPACE_ID --expect-review REVIEW --repository REPO_ID --yes --json
```

Review the project to find a matching local checkout or preview a clone to its
catalog path. Confirm the existing folder or the clone plan to apply it.
Warigari uses Git credentials for HTTPS or an existing SSH agent for SSH.
GitLab.com mappings stay in the device's private store. Catalog sync and the
vault continue to use the configured GitHub repository.

```text
wrgr repo gitlab REPOSITORY_ID --workspace WORKSPACE_ID --json
wrgr repo set-gitlab REPOSITORY_ID --workspace WORKSPACE_ID --project group/subgroup/project --expect-project= --yes
wrgr repo bind REPOSITORY_ID --workspace WORKSPACE_ID --path relative/checkout --plan
wrgr repo clone --workspace WORKSPACE_ID --repo REPOSITORY_ID --plan
```

The empty expected value is for a previously unmapped entry. Use the read
command to get the current value when changing or clearing an existing mapping.

## Verify a development environment

In Overview select linked projects under Git activity. In Catalog sync use
the saved restore selection or open recorded profile progress to check the
current pins for each workspace. Expand **Development environment** and
choose **Verify environment**. Expand a project to compare HEAD and its pin,
review local changes and inspect the declarations behind each requirement.
A dirty checkout can be ready. Verification leaves those changes in place.
Use **Save JSON** for a local report. Review paths and vault entry names
before sharing it.

Warigari reads version files such as `.nvmrc`, `.node-version`,
`.python-version`, `.java-version`, `rust-toolchain.toml` and supported
`requires-python` comparisons in `pyproject.toml`. JavaScript lockfiles
identify package managers. Different projects can use separate versions. Conflicts inside one project
require a declaration change. Unsupported declarations require manual review.

For compatible Node.js, Python, Go and Bun requirements, install mise on
PATH and choose **Preview installation**. For ranges supply a compatible
exact version such as `node@22.14.0`. Separate choices with spaces or commas.
Review the versions and destination, then approve to install. Warigari
checks the private executables separately from the tools visible on PATH.
It does not run project setup scripts or inject vault values. If a Dev
Container definition is present, open the checkout in the configured editor,
review the configuration and reopen in a container from the editor.

## Launch a prepared project

Open **Projects**, choose **More actions** for a linked project and select
**Preview project environment**. Inspect the executable versions and PATH
entries before choosing the terminal or editor. Resolve missing tools or vault
entries and verify again. A desktop launcher may forward the request to an
existing process. Check versions in the resulting window. Use the CLI exec
command when the process must inherit the prepared PATH directly.

Use **Create .warigari-environment.json** to record exact versions and required
vault names in a new project file. This creates a local Git change. Review
and commit it separately to share with other checkouts. Use **Inspect managed
runtimes** to estimate sizes across linked projects without deleting files.

## Large restores

Use **Set up this computer** for selections up to 2,048 projects. Review
all listed clone destinations before applying. The saved setup records
completed, failed and waiting counts per group. Resume after resolving a
failure to review only outstanding changes. Existing directories are preserved.

In session mode, select a session and choose **Compare handoff**. Compare
each saved commit with HEAD on this device. A match requires a linked checkout
with the expected directory identity and origin. Branch names and local edits
are shown separately. A match does not imply a clean working tree. Review a
different commit before proceeding, link missing projects, and check device
exclusions or remote conflicts. **Review profile restore** starts a separate
review for a local profile. No checkout is changed by comparison.

For an offline comparison, download the comparison file on the source computer
and keep it private. It contains project identifiers, remote names, branches
and commits. Import the exported workspace on the destination, then choose
**Open comparison file** in session mode. This does not install a profile,
transfer Git objects or authorize restoration. A stale local profile requires
a fresh comparison. Use catalog sync to obtain the shared profile for restore.

To share several saved sessions, select them together and choose **Save
profile bundle**. Transfer the JSON file separately and use setup plan with
--bundle on a device with the same catalog. Each referenced profile retains
its own approval and 128-project limit.

Choose Economy (1), Standard (2), Fast (4) or Custom (1–8) for concurrent
downloads. The limit is a ceiling. Shared origins, authentication scope
and dependent placements can reduce parallelism. The byte estimate covers
Git packs on disk, so it can differ from actual network traffic.

## Moving Git objects offline

Use the [offline transfer CLI](contracts/cli.md#offline-transfer) for .warigari files. The workspace JSON importer accepts metadata bundles only. After restoring, open Projects to review retained checkouts and environment requirements.

### Local checkout coverage

In **Overview**, the four counts cover every repository in the selected catalog
workspace, including exclusions. The health filters below may cover a smaller
selection. Linked means the recorded directory identity and checkout metadata
match. It does not assert a clean branch or a current upstream. Fetch and review
before pulling. A saved update report describes an earlier observation.

- **Not linked** means there is no local binding. Choose the repository in setup.
- **Excluded on this device** keeps the catalog entry for other devices.
- **Needs review** includes missing or changed folders and Git holds. Finish
  active Git work before rechecking. Inspect special layouts manually. Do not
  remove lock files or Git administration to clear a warning.
- For a missing linked folder with a known remote, compare locations for that
  repository. Review the matching copy and its commit before approving a new
  binding. The comparison itself does not change files or start a clone.

### Reading a saved update

In Overview, open **Last update report**. Remote verification totals apply
to the original selection on every page, including when filtering by result.
The time is the last successful remote check in the report, not a new fetch.
A missing or ambiguous observation counts as unchecked. An older report
without evidence and an empty selection each have their own message.
Only a completed, entirely verified selection matching its tracking branches
can show **No repositories to pull**.

### When a plan changes

Open **Last update report** to see when Warigari inspected the plan and
which projects changed. **Review remaining projects** retires the previous
approval and fetches only eligible projects that have not started. Check
the new branches and target commits before approving Pull. Added projects
need a separate update. Local edits and diverged branches require manual
attention. If an operation has no reliable final result, check **History**
and the checkout before starting another update. For a completed report
with failures, use **Review failed projects**.

### Comparing project restore choices

Open **Project to restore** in Catalog sync. Save the projects for this
device, then check expected folders or review the full workspace. If
several local folders match, compare their paths, branches, commits and
local changes before choosing a folder. **Choose a local checkout** makes
the review buttons available. Connecting a folder still takes a separate
approval. A previous attempt and its History link remain visible when
available. An unavailable Git status is not proof that the checkout is clean.

Saved projects, exact commits, shared profiles and device setup use the
same restore guidance. Check the requested and actual paths and the
saved and local commits. Missing evidence, occupied destinations and
interrupted operations can require manual review. Switching workspaces
or changing the selection invalidates an earlier approval preview.
