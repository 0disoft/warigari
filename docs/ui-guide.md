# Using the local workbench

Run `wrgr ui` (or `warigari ui`). The foreground process serves the bundled UI on
loopback and opens a private one-time launch link. With `--no-open`, open the
private launch file printed in the terminal. Do not share that file. Closing a
tab does not stop the server; stop it in the terminal when finished.

## Choose how to start

On your first computer, choose an existing folder in **Workspaces**, preview the
workspace, and apply its settings. The first saved workspace becomes the default.
Workspace roots must exist and cannot overlap. Saving settings does not scan,
move, or clone anything.

On another computer, use **Restore from another computer** instead of creating
an unrelated workspace with the same name. Connect/download the shared catalog,
then assign its shared workspace IDs to existing folders on that computer. Roots
are local choices; another computer's absolute paths are never downloaded.

## Discover and organize

Choose **Workspace to manage**. Scan its folders, review exclusions/diagnostics,
select discoveries, and preview registration. The scanner stops at Git roots;
it never imports every source subfolder as a category. Registering selected
items preserves files in place and includes required parent categories.

The project tree shows the desired hierarchy and each actual local path. Search
by path, collapse categories, or filter to items needing placement/identity review.
Edit a directory name or parent, then preview and apply. Renaming/moving a bound
category moves its contents, including repositories and uncommitted local files.
Occupied destinations remain untouched; choose an allowed resolution or another
placement. A stale plan must be reviewed again.

Removal offers keeping local files or moving selected folders to recoverable
quarantine. Quarantining repository subtrees needs explicit acknowledgment of
unknown Git risk. The workspace root is always preserved. **Recovery & history**
shows actual completed steps, interrupted work, and explicit folder restoration.
Stopping an operation preserves completed work; it does not roll back moves.

## Connect and synchronize

In **GitHub account**, follow the terminal login instructions if needed, inspect
accounts, and explicitly select the intended login. GitHub CLI owns authentication;
Git uses your existing credential helper or SSH agent. Warigari stores no tokens.

In **Catalog sync**, connect an existing private GitHub repository or explicitly
preview/create a private one. Choose its actual branch; the default is `main`.
Creation connects but does not automatically upload. Upload/download are manual,
reviewed actions. Only the portable catalog is transferred, without roots,
credentials, caches, ordinary folder contents, or uncommitted changes.

Conflicting portable values require an explicit local/remote choice. Structural
conflicts can require choosing a complete local or remote catalog. Accepting a
catalog does not mean its physical layout has been applied.

On a receiving computer, assign local roots, place parent categories first, and
preview missing clones individually or select a batch in **Git work**. Existing
bound repositories use separately reviewed placement plans. Unselected missing
repositories remain uncloned. Local-only repositories need an explicitly verified
existing copy. Matching names or GitHub URLs never authorize adoption/overwrite.

Remote removals retain local folders as orphans. Decide on this computer whether
to retain the association, unlink while keeping files, or explicitly quarantine.
Use history to inspect uncertain transfers. Resume verifies a known catalog
commit rather than repeating push; stopping does not undo remote effects.

## Git work and fresh views

Select repository checkboxes and preview clone/fetch/pull/push. Fetch checks the
remote; refreshing status reads local tracking references. Incoming/outgoing
counts are labeled stale/fresh/unknown; unknown is never shown as zero. Pull
requires a clean worktree and only fast-forwards. Push is ordinary upstream push.

Independent batch items can succeed while others fail. Review each item and use
history to select only unsuccessful items for a fresh retry plan. Retry selections
belong to their individual operations; they never silently expand to all projects.

UI changes refresh related panels after completion. After a CLI change, choose
**Refresh workbench** to reread all local views. This does not fetch Git, upload,
or download. In-progress previews still undergo the core's revision checks before
execution. A browser reload preserves the selected navigation section, while
workspace management still requires an explicit selection.

## Diagnostics and updates

**Diagnostics & updates** shows local dependencies, resolved paths, and the
installed version. Package-installed sessions check once on entry. Select
**Check for updates** to refresh availability. If an update is available, stop
the UI in its terminal and run the upgrade from the installed launcher. Follow
the [installation guide](install.md) for direct executables.

If metadata cannot be read, use the workspace recovery panel to preview a selected
backup before restoring it. Metadata recovery does not undo physical folder moves.
Unsupported or unknown data is preserved and blocks writes. See the phase records
for tested guarantees and platform/integration checks still pending.
