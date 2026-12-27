<script lang="ts">
  import DeviceExclusions from './DeviceExclusions.svelte';
  import ArrowLeftRight from '@lucide/svelte/icons/arrow-left-right';
  import ArrowRight from '@lucide/svelte/icons/arrow-right';
  import Folder from '@lucide/svelte/icons/folder';
  import type { AutoSyncActivity, SyncStatus, WorkspaceListing } from './api';
  import { i18n } from './i18n';

  let { updateWorkspace, visible, listing, syncStatus, autoSync = null }: {
    updateWorkspace: string | null;
    visible: boolean;
    listing: WorkspaceListing | null;
    syncStatus: SyncStatus | null;
    autoSync?: AutoSyncActivity | null;
  } = $props();

  const workspaces = $derived(listing?.workspaces ?? []);
  const defaultWorkspace = $derived(workspaces.find(item => item.id === listing?.activeWorkspaceId && item.root));
  const workspace = $derived(workspaces.find(w => w.id === updateWorkspace && w.root) ?? defaultWorkspace ?? workspaces.find(item => item.root));
  const otherConfigured = $derived(workspaces.filter(item => item.root && item.id !== workspace?.id));
  const unassigned = $derived(workspaces.filter(item => !item.root));
  const autoSyncProblem = $derived(autoSync?.state === 'conflict' || autoSync?.state === 'failed' ? autoSync.state : null);
  const catalog = $derived(syncStatus?.connected ? syncStatus.configuration?.repository : null);
  const placements = $derived.by(() => {
    const counts = new Map(syncStatus?.workspaces.map(item => [item.id, item.pending]));
    return workspaces.flatMap(item => {
      const count = counts.get(item.id);
      return item.root && count ? [{ ...item, count }] : [];
    });
  });

  function syncLink(workspaceId: string, task: 'root' | 'placement') {
    return `#/catalog-sync?${new URLSearchParams({ workspace: workspaceId, task })}`;
  }
</script>

{#snippet activity(id: string)}
  {#await import('./GitActivity.svelte') then { default: GitActivity }}
    {#key id}<GitActivity workspaceId={id} />{/key}
  {:catch}
    <p role="alert">{$i18n.t('ui:git.statusError')}</p>
  {/await}
{/snippet}

{#snippet workspaceName(name: string)}
  <div class="workspace-name">
    <Folder size={20} strokeWidth={1.7} aria-hidden="true" />
    <strong>{name}</strong>
  </div>
{/snippet}

<div class="overview">
  {#if listing && !workspaces.length}
    <section aria-labelledby="overview-title">
      <h2 id="overview-title">{$i18n.t('ui:overview.noWorkspaces')}</h2>
      <div class="overview-actions start-actions">
        <a class="button-link primary-button" href="#/workspaces">
          {$i18n.t('ui:overview.setupWorkspace')}
          <ArrowRight size={17} strokeWidth={1.8} aria-hidden="true" />
        </a>
        <a class="button-link" href="#/catalog-sync?restore">{$i18n.t('ui:workspaces.restoreLayout')}</a>
      </div>
    </section>
  {:else}
    {#if unassigned.length || placements.length || autoSyncProblem}
      <section class="overview-attention" aria-labelledby="overview-attention-title">
        <h2 id="overview-attention-title">{$i18n.t('ui:overview.attention')}</h2>
        <ul>
          {#if autoSyncProblem}
            <li class="overview-row attention-row">
              <div class="workspace-name">
                <ArrowLeftRight size={20} strokeWidth={1.7} aria-hidden="true" />
                <strong>{$i18n.t('ui:app.catalogSync')}</strong>
              </div>
              <p class="unassigned">{$i18n.t(autoSyncProblem === 'conflict' ? 'ui:overview.autoSyncConflict' : 'ui:overview.autoSyncFailed')}</p>
              <a class="button-link" href="#/catalog-sync">{$i18n.t('ui:overview.reviewSync')}</a>
            </li>
          {/if}
          {#each unassigned as item (item.id)}
            <li class="overview-row attention-row">
              {@render workspaceName(item.name)}
              <p class="unassigned">{$i18n.t('ui:workspaces.rootUnassigned')}</p>
              <a class="button-link" href={syncLink(item.id, 'root')}>{$i18n.t('ui:workspaces.assign')}</a>
            </li>
          {/each}
          {#each placements as item (item.id)}
            <li class="overview-row attention-row">
              {@render workspaceName(item.name)}
              <p>{$i18n.t('ui:overview.pendingPlacement', { count: item.count })}</p>
              <a class="button-link" href={syncLink(item.id, 'placement')}>{$i18n.t('ui:overview.reviewPlacement')}</a>
            </li>
          {/each}
        </ul>
      </section>
    {/if}
    <DeviceExclusions active={visible} />
    {#if workspace}
      <section aria-labelledby="overview-title">
        <h2 id="overview-title">{$i18n.t(defaultWorkspace?.id === workspace.id ? 'ui:workspaces.defaultHeading' : 'ui:workspaces.heading')}</h2>
        <div class="overview-row default-row">
          {@render workspaceName(workspace.name)}
          <p class="workspace-path">{workspace.root}</p>
          <p>{$i18n.t('ui:overview.workspaceCounts', { categories: workspace.categoryCount, repositories: workspace.repositoryCount })}</p>
          <div class="overview-actions">
            <a class="button-link primary-button" href={`#/projects?workspace=${encodeURIComponent(workspace.id)}`}>
              {$i18n.t('ui:overview.openProjects')}
              <ArrowRight size={18} strokeWidth={1.8} aria-hidden="true" />
            </a>
            <a class="button-link" href="#/workspaces">{$i18n.t('ui:overview.manageWorkspaces')}</a>
          </div>
        </div>
        {#if visible}
          {#await import('./WorkspaceHealth.svelte') then { default: WorkspaceHealth }}
            {#key workspace.id}<WorkspaceHealth returning={workspace.id === updateWorkspace} workspaceId={workspace.id} {autoSync} />{/key}
          {:catch}
            <p role="alert">{$i18n.t('ui:health.failed')}</p>
          {/await}
        {/if}
        {@render activity(workspace.id)}
      </section>
    {:else if !listing}
      <section aria-labelledby="overview-title">
        <h2 id="overview-title">{$i18n.t('ui:workspaces.heading')}</h2>
        <div class="overview-actions start-actions">
          <a class="button-link" href="#/workspaces">{$i18n.t('ui:overview.manageWorkspaces')}</a>
        </div>
      </section>
    {/if}

    {#if otherConfigured.length}
      <section class="overview-attention" aria-labelledby="overview-others-title">
        <h2 id="overview-others-title">{$i18n.t('ui:workspaces.otherHeading')}</h2>
        <ul>
          {#each otherConfigured as item (item.id)}
            <li class="overview-row default-row">
              {@render workspaceName(item.name)}
              <p class="workspace-path">{item.root}</p>
              <p>{$i18n.t('ui:overview.workspaceCounts', { categories: item.categoryCount, repositories: item.repositoryCount })}</p>
              <div class="overview-actions">
                <a class="button-link" href={`#/projects?workspace=${encodeURIComponent(item.id)}`}>
                  {$i18n.t('ui:overview.openProjects')}
                </a>
              </div>
              {@render activity(item.id)}
            </li>
          {/each}
        </ul>
      </section>
    {/if}

    {#if listing}
      <div class="catalog-summary">
        <a class="catalog-link" href="#/catalog-sync">
          <ArrowLeftRight size={18} strokeWidth={1.7} aria-hidden="true" />
          {$i18n.t(syncStatus && !catalog ? 'ui:overview.connectCatalog' : 'ui:app.catalogSync')}
        </a>
        {#if catalog}<span>{catalog.owner}/{catalog.name}</span>{/if}
      </div>
    {/if}
  {/if}
</div>

<style>
  .overview { font-size: 1rem; padding-block-start: 0.5rem; margin-block-end: 1.25rem; }
  .overview h2 { font-size: 1.5rem; margin-block-end: 1rem; }
  .overview-row {
    display: grid;
    min-width: 0;
    align-items: center;
    gap: 0.625rem 1rem;
    padding: 0.875rem 0 0.875rem 0.75rem;
    border-block-start: 1px solid var(--line);
  }
  .default-row {
    grid-template-columns: minmax(0, 17fr) minmax(0, 27fr) minmax(0, 23fr) auto;
    border-block-end: 1px solid var(--line);
  }
  .overview-row p { color: var(--text-muted); margin: 0; }
  .workspace-path, .workspace-name strong { overflow-wrap: anywhere; }
  .workspace-name { display: flex; align-items: center; gap: 1rem; }
  .workspace-name strong { font-size: 1.125rem; }
  .workspace-name :global(svg), .catalog-link :global(svg) { flex: none; }
  .overview-actions { display: flex; gap: 0.625rem 0.75rem; flex-wrap: wrap; justify-content: flex-end; }
  .start-actions { justify-content: flex-start; }
  .overview .button-link { min-height: 2.75rem; font-size: 1rem; }
  section + .overview-attention { margin-block-start: 3.125rem; }
  .overview-attention ul { padding: 0; margin: 0; list-style: none; border-block-end: 1px solid var(--line); }
  .attention-row { grid-template-columns: minmax(0, 13rem) minmax(0, 1fr) auto; }
  .attention-row .unassigned { color: var(--warning); font-weight: 650; }
  .attention-row a { justify-self: end; }
  .catalog-summary { margin-block-start: 1.5rem; display: flex; flex-wrap: wrap; align-items: center; gap: 0.375rem 0.875rem; }
  .catalog-summary span { color: var(--text-muted); overflow-wrap: anywhere; }
  .catalog-link { display: inline-flex; align-items: center; gap: 0.625rem; }

  @media (max-width: 72rem) {
    .default-row { grid-template-columns: minmax(0, 1fr) minmax(0, 1.25fr) auto; }
    .default-row > p:last-of-type { grid-column: 2; grid-row: 2; }
    .default-row .overview-actions { grid-column: 3; grid-row: 1 / 3; }
    .default-row .overview-actions { max-width: 19.5rem; }
  }
  @media (max-width: 42rem) {
    .overview { padding-block-start: 0; }
    .overview-row { padding-inline-start: 0; }
    .default-row { grid-template-columns: minmax(0, 1fr); }
    .default-row > p:last-of-type, .default-row .overview-actions { grid-column: auto; grid-row: auto; }
    .default-row .overview-actions { justify-content: flex-start; max-width: none; }
    section + .overview-attention { margin-block-start: 1.875rem; }
    .attention-row { grid-template-columns: minmax(0, 1fr) auto; }
    .attention-row a { grid-column: 2; grid-row: 1 / 3; }
    .attention-row p { grid-column: 1; }
    .catalog-link { margin-block-start: 1.5rem; }
  }
</style>
