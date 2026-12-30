<script lang="ts">
  import { onMount } from 'svelte';
  import { command } from './api';
  import { watchChanges } from './changes';
  import { i18n } from './i18n';
  import Pagination from './Pagination.svelte';

  type Checkout = {
    directoryIdentity: string; head?: string; branch?: string; upstream?: string;
    dirty?: boolean; incoming?: number; outgoing?: number; problem?: string; blocked?: string; bound: boolean;
  };
  type Project = {
    repositoryId: string; path: string; actualPath?: string; remote?: string;
    state: 'missing' | 'verified' | 'unbound' | 'mismatch'; paths: string[]; reconnect: string[];
  };
  type Locations = {
    complete: boolean; projects: Project[]; checkouts: Record<string, Checkout>;
    linked: {path: string; main?: string; branch?: string; head?: string}[];
  };
  type Preview = {plan: {state: string; id: string; conflicts: {message: string}[]}};
  let { workspaceId, repositoryIds }: { workspaceId: string; repositoryIds?: string[] } = $props();
  let report = $state.raw<Locations>();
  let pending = $state<AbortController>();
  let plan = $state<{id: string; path: string; project: Project}>();
  let error = $state('');
  let stale = $state(false);
  let saved = $state(false);
  let applying = $state(false);
  let search = $state('');
  let page = $state(1);
  const size = 12;
  const filters = ['all','missing','mismatch','unbound','changed','copies','reconnect','incoming','outgoing','diverged','dirty'] as const;
  type Filter = typeof filters[number];
  let filter = $state<Filter>('all');
  const groups = $derived.by(() => {
    const data = report;
    return filters.map(key => ({ key, rows: data?.projects.filter(row => {
      switch (key) {
        case 'all': return true;
        case 'changed': return !!row.actualPath && row.actualPath !== row.path;
        case 'copies': return row.paths.length > 1;
        case 'reconnect': return row.reconnect.length > 0;
        case 'incoming': case 'outgoing': case 'dirty': return row.paths.some(path => data.checkouts[path][key]);
        case 'diverged': return row.paths.some(path => data.checkouts[path].incoming && data.checkouts[path].outgoing);
        default: return row.state === key;
      }
    }) ?? [] }));
  });
  const rows = $derived((groups.find(g => g.key === filter)?.rows ?? []).filter(row =>
    [row.path, row.actualPath, row.remote, ...row.paths].some(value => value?.toLowerCase().includes(search.trim().toLowerCase()))));
  const link = (row: Project) => '#/projects?' + new URLSearchParams({ workspace: workspaceId, repository: row.repositoryId });
  const describe = (cause: unknown) => cause instanceof Error ? cause.message : String(cause);

  let panel: HTMLDetailsElement;
  let inspected = $state<string[]>();

  export function inspectMissing(id: string) {
    panel.open = true;
    panel.scrollIntoView({ block: 'start' });
    panel.querySelector('summary')?.focus({ preventScroll: true });
    if (!pending && !applying && !plan) void compare([id]);
  }

  async function compare(ids = repositoryIds) {
    if (pending || applying) return;
    inspected = ids;
    saved = false;
    const request = new AbortController();
    pending = request;
    plan = undefined;
    report = undefined;
    error = '';
    stale = false;
    filter = 'all';
    page = 1;
    search = '';
    try {
      const data = await command<{locations: Locations}>('workspace.health', {locations: true, repositoryIds: ids}, workspaceId, 'execute', request.signal);
      if (!request.signal.aborted) report = data.locations;
    } catch (cause) {
      if (!request.signal.aborted) error = describe(cause);
    } finally { pending = undefined; }
  }

  async function review(project: Project, path: string, copy: Checkout) {
    if (pending || stale || applying || !project.reconnect.includes(path)) return;
    const request = new AbortController();
    pending = request;
    error = '';
    saved = false;
    plan = undefined;
    try {
      const next = await command<Preview>('repo.bind', {
        repositoryId: project.repositoryId, relativePath: path, expectedDirectoryIdentity: copy.directoryIdentity,
        expectedRemote: project.remote, expectedCommit: copy.head
      }, workspaceId, 'plan', request.signal);
      if (request.signal.aborted || stale) return;
      if (next.plan.state === 'ready') plan = {id: next.plan.id, path, project};
      else error = next.plan.conflicts.map(item => item.message).join(' ') || $i18n.t('ui:locations.mismatch');
    } catch (cause) {
      if (!request.signal.aborted) error = describe(cause);
    } finally { pending = undefined; }
  }

  async function connect() {
    if (!plan || pending || applying || stale) return;
    applying = true;
    try {
      await command('plan.apply', {planId: plan.id}, workspaceId);
      saved = true;
      report = undefined;
    } catch (cause) {
      error = describe(cause);
      stale = true;
    } finally { applying = false; plan = undefined; }
  }

  onMount(() => {
    const stop = watchChanges(() => {
      if (report || pending) { stale = true; plan = undefined; }
    }, () => applying, undefined, ['catalog','placements','remotes','files']);
    return () => { pending?.abort(); stop(); };
  });
</script>

<details class="locations" bind:this={panel}>
  <summary>{$i18n.t('ui:locations.title')}</summary>
  <p>{$i18n.t('ui:locations.hint')}</p>
  <div class="actions">
    <button disabled={!!pending || applying} onclick={() => void compare()}>{$i18n.t('ui:locations.scan')}</button>
    {#if inspected ?? repositoryIds}<small>{$i18n.t('ui:health.selection')} ({(inspected ?? repositoryIds)?.length})</small>{/if}
    {#if pending}
      <progress></progress>
      <button onclick={() => pending?.abort()}>{$i18n.t('ui:sync.stopCurrent')}</button>
    {/if}
  </div>
  {#if saved}<p role="status">{$i18n.t('ui:locations.saved')}</p>{/if}
  {#if error}<p role="alert" class="error">{error}</p>{/if}
  {#if stale}<p role="status">{$i18n.t('ui:locations.stale')}</p>{/if}
  {#if report}
    {@const data = report}
    {#if !data.complete}<p role="status">{$i18n.t('ui:locations.partial')}</p>{/if}
    <div class="actions">
      {#each groups as group}
        {@const key = group.key}
        <button disabled={!group.rows.length || !!pending || applying} aria-pressed={filter === key}
          onclick={() => { filter = key; page = 1; plan = undefined; }}>
          {key === 'dirty' ? $i18n.t('ui:rehearsal.dirty') : key === 'incoming' || key === 'outgoing' ?
            $i18n.t(`ui:projects.${key}`) : $i18n.t(`ui:locations.${key}`)} ({group.rows.length})
        </button>
      {/each}
      <input type="search" aria-label={$i18n.t('ui:projectTree.find')} placeholder={$i18n.t('ui:projectTree.find')}
        disabled={!!pending || applying} bind:value={search} oninput={() => { page = 1; plan = undefined; }} />
    </div>
    {#each rows.slice((page-1)*size, page*size) as row (row.repositoryId)}
      <article>
        <div class="actions">
          <a href={link(row)}>{row.path}</a>
          <strong>{$i18n.t(`ui:locations.${row.state}`)}</strong>
          <small>{row.remote ?? $i18n.t('ui:locations.local')}</small>
        </div>
        {#if row.actualPath}<small>{$i18n.t('ui:locations.registered')} · {row.actualPath}</small>{/if}
        {#each row.paths as path}
          {@const copy = data.checkouts[path]}
          <div class="copy">
            <div class="actions">
              <strong>{path}</strong>
              {#if copy.branch}<code>{copy.branch}</code>{/if}
              {#if copy.upstream}→ {copy.upstream}{/if}
              {#if copy.incoming !== undefined}{$i18n.t('ui:projects.incoming')} {copy.incoming}{/if}
              {#if copy.outgoing !== undefined}{$i18n.t('ui:projects.outgoing')} {copy.outgoing}{/if}
              {#if copy.incoming && copy.outgoing}<strong>{$i18n.t('ui:locations.diverged')}</strong>{/if}
              {#if copy.dirty}<strong>{$i18n.t('ui:rehearsal.dirty')}</strong>{/if}
            </div>
            <code>{copy.head ?? '—'}</code>
            {#if copy.problem || copy.blocked}<small>{copy.problem ?? ''} {copy.blocked ?? ''}</small>{/if}
            {#if plan?.project.repositoryId === row.repositoryId && plan.path === path}
              <section aria-label={$i18n.t('ui:locations.review')}>
                <strong>{row.actualPath ?? row.path} → {path}</strong>
                <p>{$i18n.t('ui:restore.bindHint')}</p>
                <div class="actions">
                  <button class="primary-button" disabled={applying || stale} onclick={connect}>{$i18n.t('ui:restore.bind')}</button>
                  <button disabled={applying} onclick={() => plan = undefined}>{$i18n.t('ui:projects.closePreview')}</button>
                </div>
              </section>
            {:else if row.reconnect.includes(path)}
              <button disabled={stale || !!pending || applying} onclick={() => review(row, path, copy)}>{$i18n.t('ui:restore.reviewBind')}</button>
            {/if}
          </div>
        {/each}
      </article>
    {:else}
      <p>{$i18n.t('ui:locations.empty')}</p>
    {/each}
    <Pagination {page} pageCount={Math.ceil(rows.length / size)} label={$i18n.t('ui:locations.title')}
      disabled={!!pending || applying} onpage={value => { page = value; plan = undefined; }} />
    {#if data.linked.length}
      <h4>{$i18n.t('ui:locations.linked')} ({data.linked.length})</h4>
      {#each data.linked as tree}
        <p>{tree.path} {#if tree.main}← {tree.main}{/if} <code>{tree.branch ?? ''} {tree.head ?? ''}</code></p>
      {/each}
    {/if}
  {/if}
</details>

<style>
  .locations { margin-block: .75rem; overflow-wrap: anywhere; }
  summary { cursor: pointer; font-weight: 600; }
  .actions { display: flex; flex-wrap: wrap; gap: .5rem .85rem; align-items: center; margin-block: .6rem; }
  button[aria-pressed=true] { outline: 2px solid currentColor; }
  article { padding-block: .6rem; border-top: 1px solid var(--line); }
  .copy { padding-inline-start: .85rem; border-inline-start: 3px solid var(--line); margin-block: .75rem; }
  .copy > code, small { display: block; margin-block: .4rem; }
  input { max-width: 100%; }
</style>
