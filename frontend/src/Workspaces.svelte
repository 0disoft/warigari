<script lang="ts">
  import { watchChanges } from './changes';
  import { onMount } from 'svelte';
  import { command } from './api';
  import Discovery from './Discovery.svelte';
 import Manage from './Manage.svelte';
import Git from './Git.svelte';

  interface Workspace { id: string; name: string; root: string; categoryCount: number; repositoryCount: number; bindingCount: number; hasUnapplied: boolean }
  interface Listing { initialized: boolean; activeWorkspaceId: string | null; workspaces: Workspace[] }
  interface Preview { command: string; name: string; root: string; plan: { id: string; state: string; workspaceId: string } }
  interface Backup { id: string; workspaces: number; catalogRevision: string; savedAt: string }
  interface Recovery { backupId: string; currentDigest: string | null; workspaceCount: number }
  let listing = $state<Listing | null>(null);
  let busy = $state(false);
  let error = $state('');
  let message = $state('');
  let name = $state('Default');
  let root = $state('');
  let editing = $state<string | null>(null);
  let reconcileRoot = $state(false);
  let preview = $state<Preview | null>(null);
  let backups = $state<Backup[]>([]);
  let backupId = $state('');
  let recovery = $state<Recovery | null>(null);
  let discovering = $state<Workspace | null>(null);
  const describe = (cause: unknown) => cause instanceof Error ? cause.message : 'The metadata operation could not complete.';

  export async function refresh(resetPlans = true) {
    if (resetPlans) { busy = true; error = ''; } if (resetPlans) { preview = null; recovery = null; }
    try { listing = await command<Listing>('workspace.list'); if (discovering) discovering = listing.workspaces.find(workspace => workspace.id === discovering?.id) ?? null; backups = []; }
    catch (cause) {
      listing = null; error = describe(cause);
      try { backups = (await command<{ backups: Backup[] }>('storage.backups')).backups; }
      catch { backups = []; }
    } finally { if (resetPlans) busy = false; }
  }
  function edit(workspace: Workspace) { editing = workspace.id; reconcileRoot = false; name = workspace.name; root = workspace.root; preview = null; message = ''; }
  function create() { editing = null; name = 'Default'; root = ''; preview = null; message = ''; }
  async function prepare(action: string, args: Record<string, unknown>, id?: string) {
    busy = true; error = ''; message = ''; preview = null;
    try { preview = await command<Preview>(action, args, id, 'plan'); }
    catch (cause) { error = describe(cause); }
    finally { busy = false; }
  }
  async function apply() {
    if (!preview) return;
    const chosen = preview;
    busy = true; error = '';
    try {
      await command('plan.apply', { planId: chosen.plan.id }, chosen.plan.workspaceId);
      preview = null; editing = null; root = ''; name = 'Default';
      await refresh(); message = 'Workspace settings saved.';
    } catch (cause) { preview = null; error = describe(cause); busy = false; }
  }
  async function cancel() {
    if (!preview) return;
    busy = true;
    try { await command('plan.cancel', { planId: preview.plan.id }); preview = null; }
    catch (cause) { error = describe(cause); }
    finally { busy = false; }
  }
  async function previewRecovery() {
    busy = true; error = ''; recovery = null;
    try { recovery = await command<Recovery>('storage.restore', { backupId }, undefined, 'dry-run'); }
    catch (cause) { error = describe(cause); }
    finally { busy = false; }
  }
  async function restore() {
    if (!recovery) return;
    busy = true; error = '';
    try {
      await command('storage.restore', { backupId: recovery.backupId, expectedCurrentDigest: recovery.currentDigest });
      await refresh(); message = 'Metadata restored. Previous files and saved plans were preserved for inspection.';
    } catch (cause) { error = describe(cause); busy = false; recovery = null; }
  }
  onMount(() => { void refresh(); });
  onMount(() => watchChanges(() => refresh(false), () => busy));
</script>

<section class="environment workspace-section" aria-labelledby="workspaces-title">
  <div class="section-heading"><div><p class="eyebrow">YOUR WORKSPACES</p><h2 id="workspaces-title">{listing ? (listing.initialized ? 'A root for each workspace' : 'Set up your first workspace') : 'Workspace settings'}</h2></div><button onclick={() => refresh()} disabled={busy}>Refresh workspaces</button></div>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if message}<p class="success-message" role="status">{message}</p>{/if}
  {#if listing}
    <p class="section-copy">Choose an existing folder on this computer. Your first workspace becomes the default. Refresh to see changes made from the CLI.</p>
    <div id="projects">{#if listing.workspaces.length}
      <label for="discovery-workspace">Workspace to manage</label><select id="discovery-workspace" onchange={(event) => { discovering = listing?.workspaces.find(workspace => workspace.id === event.currentTarget.value) ?? null; }} disabled={busy}><option value="">Choose a workspace</option>{#each listing.workspaces as workspace}<option value={workspace.id}>{workspace.name}</option>{/each}</select>
      {#if discovering?.root}{#key discovering.id}<div id="discovery"><Discovery workspaceId={discovering.id} workspaceName={discovering.name} onregistered={refresh} /></div><div><Manage workspaceId={discovering.id} onchanged={refresh} /></div><div id="git-work"><Git workspace={discovering} /></div>{/key}{:else}<p class="section-copy">Choose a workspace to see its project tree, discovery, and Git work.{#if discovering} This workspace needs a local root. <a href="#catalog-sync">Assign its root in Catalog sync</a>.{/if}</p>{/if}
      <ul class="workspace-list">{#each listing.workspaces as workspace (workspace.id)}
        <li><div><strong>{workspace.name}</strong>{#if listing.activeWorkspaceId === workspace.id}<span class="workspace-badge">Default</span>{/if}<p class="root-path">{workspace.root || 'No root assigned on this computer'}</p><small>{workspace.categoryCount} categories · {workspace.repositoryCount} repositories · {workspace.bindingCount} bound folders{workspace.hasUnapplied ? ' · Structure changes pending' : ''}</small></div><div class="workspace-actions">{#if listing.activeWorkspaceId !== workspace.id}<button onclick={() => prepare('workspace.select', {}, workspace.id)} disabled={busy}>Use workspace</button>{/if}{#if workspace.root}<button onclick={() => edit(workspace)} disabled={busy}>Change root</button>{:else}<a class="button-link" href="#catalog-sync">Assign local root</a>{/if}</div></li>
      {/each}</ul>
      <button class="text-button" onclick={create} disabled={busy}>Add another workspace</button>
    {:else}<p class="section-copy">Create a local workspace below, or <a href="#catalog-sync">download an existing layout</a> to preserve its shared identities.</p>{/if}</div>
    <form class="workspace-form" onsubmit={(event) => { event.preventDefault(); void prepare(editing ? 'workspace.set-root' : 'workspace.create', editing ? { root, reconcileBindings: reconcileRoot } : { name, root }, editing ?? undefined); }}>
      <h3>{editing ? 'Change workspace root' : 'Create a workspace'}</h3>
      {#if !editing}<label for="workspace-name">Workspace name</label><input id="workspace-name" bind:value={name} oninput={() => preview = null} required maxlength="160" disabled={busy} />{/if}
      <label for="workspace-root">Workspace root</label><input id="workspace-root" bind:value={root} oninput={() => preview = null} placeholder="Existing absolute folder path" required disabled={busy} autocomplete="off" spellcheck="false" />
      {#if editing}<label class="risk-option"><input type="checkbox" bind:checked={reconcileRoot} onchange={() => preview = null} disabled={busy} />Verify and retain existing bindings at this root. They must identify the same directories; no files are moved.</label>{/if}
      <p class="directory-note">Changing a root updates its local setting. Existing files stay in their current folders.</p>
      <button type="submit" disabled={busy}>Preview workspace</button>
    </form>
    {#if preview}
      <div class="plan-preview" role="status"><h3>Review workspace change</h3><p><strong>{preview.name}</strong> · {preview.command}</p><p class="root-path">{preview.root}</p><p>Save these workspace settings on this computer.</p><small class="root-path">Plan {preview.plan.id}</small><div class="workspace-actions"><button class="primary-button" onclick={apply} disabled={busy}>Apply plan</button><button onclick={cancel} disabled={busy}>Cancel plan</button></div></div>
    {/if}
  {:else if busy}
    <p role="status">Reading workspace settings…</p>
  {:else}
    <p class="section-copy">Workspace settings could not be read. Resolve the issue or select a valid metadata backup. Existing data is preserved.</p>
    {#if backups.length}
      <label for="recovery-backup">Metadata backup</label><select id="recovery-backup" bind:value={backupId} onchange={() => recovery = null} disabled={busy}><option value="">Choose a snapshot</option>{#each backups as backup}<option value={backup.id}>{backup.savedAt} · {backup.workspaces} workspaces · {backup.id}</option>{/each}</select>
      <button onclick={previewRecovery} disabled={busy || !backupId}>Preview recovery</button>
      {#if recovery}<div class="plan-preview"><h3>Confirm metadata recovery</h3><p>Restore {recovery.workspaceCount} workspaces from this snapshot. Current metadata and plans will be preserved. Project folders stay in place.</p><p class="root-path">{recovery.backupId}</p><button class="primary-button" onclick={restore} disabled={busy}>Restore metadata</button></div>{/if}
    {/if}
  {/if}
</section>
