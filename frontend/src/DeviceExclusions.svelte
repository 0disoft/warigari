<script lang="ts">
  import Pagination from './Pagination.svelte';
  import { command } from './api';
  import { latestRead, watchChanges } from './changes';
  import { i18n } from './i18n';

  type Project = { workspaceId: string; repositoryId: string; workspaceName: string; path: string };
  type Policy = { revision: string; projects: Project[] };
  let { active = true, workspace = '', disabled = false, changed = () => {} }: {
    active?: boolean;
    workspace?: string;
    disabled?: boolean;
    changed?: () => void;
  } = $props();

  let policy = $state<Policy>();
  let busy = $state(false);
  let error = $state('');
  const projects = $derived(policy?.projects.filter(item => !workspace || item.workspaceId === workspace) ?? []);
  let requestedPage = $state(1);
  const size = 8;
  const pageCount = $derived(Math.max(1, Math.ceil(projects.length / size)));
  const page = $derived(Math.min(requestedPage, pageCount));
  const reader = latestRead(() => command<Policy>('workspace.exclusions'), publish);

  function publish(next: Policy) {
    const previous = policy?.revision;
    policy = next;
    error = '';
    if (previous !== undefined && previous !== next.revision) changed();
  }
  async function refresh() {
    try { await reader.refresh(); }
    catch { policy = undefined; error = $i18n.t('ui:devicePolicy.error'); }
  }
  $effect(() => {
    if (!active) return;
    void refresh();
    const stop = watchChanges(refresh, () => busy, reader.invalidate, ['state', 'placements']);
    return () => { stop(); reader.invalidate(); };
  });

  export async function change(workspaceId: string, repositoryId: string, excluded: boolean) {
    if (busy || disabled) return;
    busy = true;
    error = '';
    reader.invalidate();
    try {
      if (!policy) await refresh();
      if (!policy) return;
      publish(await command<Policy>('workspace.exclude', { repositoryId, excluded, expectedRevision: policy.revision }, workspaceId));
    } catch (cause) {
      await refresh();
      error = cause instanceof Error ? cause.message : $i18n.t('ui:devicePolicy.error');
    } finally { busy = false; }
  }
</script>

{#if error}<p role="alert" class="error">{error}</p>{/if}
{#if projects.length}
  <div class="device-exclusions">
    <h3>{$i18n.t('ui:devicePolicy.count', { count: projects.length })}</h3>
    <p>{$i18n.t('ui:devicePolicy.hint')}</p>
    {#each projects.slice((page - 1) * size, page * size) as item (item.workspaceId + item.repositoryId)}
      <div class="device-row">
        <span><strong>{item.path}</strong> · {item.workspaceName}</span>
        <button disabled={disabled || busy} onclick={() => change(item.workspaceId, item.repositoryId, false)}>
          {$i18n.t('ui:devicePolicy.include')}
        </button>
      </div>
    {/each}
    <Pagination {page} {pageCount} label={$i18n.t('ui:devicePolicy.count', { count: projects.length })}
      disabled={disabled || busy} onpage={value => requestedPage = value} />
  </div>
{/if}

<style>
  .device-exclusions { padding-block: 1rem; }
  .device-row { display: flex; align-items: center; flex-wrap: wrap; gap: .5rem 1rem; padding-block: .625rem; border-block-end: 1px solid var(--line); }
  .device-row span { flex: 1 1 12rem; min-width: 0; overflow-wrap: anywhere; }
  p { margin-block: .375rem .625rem; font-size: var(--text-secondary); }
</style>
