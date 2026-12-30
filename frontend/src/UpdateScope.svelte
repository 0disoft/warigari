<script lang="ts">
  import { onMount } from 'svelte';
  import { command } from './api';
  import { watchChanges } from './changes';
  import { i18n } from './i18n';
  import Pagination from './Pagination.svelte';

  type Reason = 'operation' | 'layout' | 'missing' | 'unverified';
  type Scope = {
    total: number; linked: number; unlinked: number; excluded: number; review: number;
    projects: { repositoryId: string; path: string; state: string; reason?: Reason }[];
  };
  let { workspaceId, compare }: { workspaceId: string; compare?: (id: string) => void } = $props();
  let data = $state.raw<Scope>();
  let pending = $state<AbortController>();
  let failed = $state(false);
  let page = $state(1);
  const holds = $derived(data?.projects.filter(row => row.state === 'review') ?? []);
  const size = 8;

  async function refresh() {
    pending?.abort();
    const controller = new AbortController();
    pending = controller;
    failed = false;
    try {
      const next = await command<Scope>('workspace.update-scope', {}, workspaceId, 'execute', controller.signal);
      if (controller.signal.aborted) return;
      data = next;
      page = Math.min(page, Math.max(1, Math.ceil(next.review / size)));
    } catch {
      if (!controller.signal.aborted) { failed = true; data = undefined; }
    } finally {
      if (pending === controller) pending = undefined;
    }
  }

  onMount(() => {
    void refresh();
    const stop = watchChanges(refresh, () => !!pending, undefined,
      ['catalog', 'placements', 'files', 'remotes', 'git', 'selection']);
    return () => { stop(); pending?.abort(); };
  });
</script>

<section class="update-scope" aria-label={$i18n.t('ui:scope.title')} aria-busy={!!pending}>
  <div class="summary">
    <h3>{$i18n.t('ui:scope.title')}{#if data} · <strong>{data.total}</strong>{/if}</h3>
    <button disabled={!!pending} onclick={refresh}>{$i18n.t('ui:scope.refresh')}</button>
  </div>
  {#if failed}<p role="alert">{$i18n.t('ui:health.failed')}</p>{/if}
  {#if data}
    <dl>
      {#each ['linked', 'unlinked', 'excluded', 'review'] as key}
        {@const state = key as 'linked' | 'unlinked' | 'excluded' | 'review'}
        <div data-scope={state} class:warning={state === 'review' && data.review > 0}>
          <dt>{$i18n.t(`ui:scope.${state}`)}</dt><dd>{data[state]}</dd>
        </div>
      {/each}
    </dl>
    <small>{$i18n.t('ui:scope.hint')}</small>
    {#each holds.slice((page - 1) * size, page * size) as row (row.repositoryId)}
      <div class="hold">
        <code>{row.path}</code>
        <span>{$i18n.t(`ui:scope.${row.reason ?? 'unverified'}`)}</span>
        {#if row.reason === 'missing' && compare}
          <button disabled={!!pending} onclick={() => compare?.(row.repositoryId)}>{$i18n.t('ui:locations.scan')}</button>
        {/if}
      </div>
    {/each}
    {#if holds.length > size}
      <Pagination {page} pageCount={Math.ceil(holds.length / size)} label={$i18n.t('ui:scope.review')} onpage={n => page = n} />
    {/if}
  {/if}
</section>

<style>
  .update-scope { min-width: 0; overflow-wrap: anywhere; }
  .summary, dl div, .hold { display: flex; flex-wrap: wrap; align-items: center; gap: .35rem .75rem; }
  .summary, dl div { justify-content: space-between; }
  dl { display: grid; grid-template-columns: repeat(2, minmax(0,1fr)); column-gap: 1.5rem; margin: .65rem 0; }
  dl div { padding-block: .35rem; border-bottom: 1px solid var(--line); }
  dt { flex: 1; font-size: var(--text-secondary); }
  dd { margin: 0; font-size: 1.05rem; font-weight: 660; font-variant-numeric: tabular-nums; }
  dl div:not(.warning):not(:first-child) { color: var(--text-muted); }
  small { display: block; color: var(--text-muted); }
  .warning { color: var(--warning); font-weight: 650; }
  .hold { padding-block: .6rem; border-top: 1px solid var(--line); margin-top: .6rem; }
  .hold code { flex: 1 1 12rem; min-width: 0; white-space: normal; }
  .hold span { flex: 2 1 18rem; color: var(--text-muted); }
  .update-scope button { background: transparent; border: 0; padding: .35rem .5rem; min-height: 2rem; color: var(--link); }
  @media(max-width: 26rem) { dl { column-gap: 1rem; } }
</style>
