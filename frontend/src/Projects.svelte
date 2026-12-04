<script lang="ts">
  import { i18n } from './i18n';
  import type { WorkspaceListing } from './api';
  import Manage from './Manage.svelte';
  import PublishProject from './PublishProject.svelte';

  let { active, listing, requestedWorkspaceId, requestedRepository, onchanged }: {
    active: boolean;
    listing: WorkspaceListing | null;
    requestedWorkspaceId: string | null;
    requestedRepository: string | null;
    onchanged: () => Promise<void>;
  } = $props();

  let visited = $state(false);
  $effect(() => { if (active) visited = true; });

  let selectedId = $state<string | null>(null);
  $effect(() => {
    if (requestedWorkspaceId) selectedId = requestedWorkspaceId;
  });
  const workspace = $derived(
    listing?.workspaces.find(item => item.id === selectedId) ??
    listing?.workspaces.find(item => item.id === listing.activeWorkspaceId) ??
    listing?.workspaces[0]
  );
</script>

{#snippet workspacePicker(disabled: boolean)}
  {#if listing && workspace}
    <div class="project-workspace">
      <label for="discovery-workspace">{$i18n.t('ui:workspaces.workspaceToManage')}</label>
      <select id="discovery-workspace" value={workspace.id} {disabled} onchange={event => selectedId = event.currentTarget.value}>
        {#each listing.workspaces as item (item.id)}
          <option value={item.id}>{item.name}</option>
        {/each}
      </select>
      {#if workspace.root}<span class="workspace-root">{workspace.root}</span>{/if}
    </div>
  {/if}
{/snippet}

{#if visited}
<section class="workspace-section" aria-label={$i18n.t('ui:app.projects')}>
  {#if !listing}
    <p class="section-copy"><a href="#/workspaces">{$i18n.t('ui:overview.manageWorkspaces')}</a></p>
  {:else if !workspace}
    <p class="section-copy">{$i18n.t('ui:overview.noWorkspaces')}</p>
    <a class="button-link primary-button" href="#/workspaces">{$i18n.t('ui:overview.setupWorkspace')}</a>
  {:else if workspace.root}
    {#key workspace.id}
      <PublishProject {workspace} />
      <Manage {workspace} requestedRepository={workspace.id === requestedWorkspaceId ? requestedRepository : null} {workspacePicker} {onchanged} />
    {/key}
  {:else}
    {@render workspacePicker(false)}
    <p class="section-copy">{$i18n.t('ui:workspaces.needsRoot')} <a href={`#/catalog-sync?workspace=${encodeURIComponent(workspace.id)}&task=root`}>{$i18n.t('ui:workspaces.assignRoot')}</a>.</p>
  {/if}
</section>
{/if}

<style>
  .project-workspace {
    min-width: 0;
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.625rem 1rem;
  }
  .project-workspace label { font-weight: 650; }
  .project-workspace select#discovery-workspace { width: 13.25rem; min-width: min(12rem, 100%); max-width: 100%; }
  .workspace-root { color: var(--text-muted); overflow-wrap: anywhere; }
  @media (max-width: 37.5rem) {
    .workspace-root { flex-basis: 100%; }
    .project-workspace select#discovery-workspace { width: min(13rem, 100%); }
  }
</style>
