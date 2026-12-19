<script lang="ts">
  import { command, readArchiveUpdate, type ArchiveUpdateActivity } from './api';
  import { i18n } from './i18n';
  import Pagination from './Pagination.svelte';

  const labels = {
    ready: 'ui:workspaceUpdate.ready', updated: 'ui:workspaceUpdate.updated',
    failed: 'ui:batch.failed', dirty: 'ui:handoff.dirty', diverged: 'ui:locations.diverged',
    ahead: 'ui:handoff.outgoing', held: 'ui:workspaceUpdate.held',
    behind: 'ui:handoff.incoming', current: 'ui:workspaceUpdate.current'
  } as const;
  const reasons: Record<string, 'ui:projects.detached' | 'ui:git.noUpstream' | 'ui:locations.local' | 'ui:locations.mismatch'> = {
    GIT_DETACHED_HEAD: 'ui:projects.detached', GIT_UPSTREAM_MISSING: 'ui:git.noUpstream',
    LOCAL_ONLY: 'ui:locations.local', BINDING_AMBIGUOUS: 'ui:locations.mismatch'
  };
  type State = keyof typeof labels;
  type Report = {
    planId?: string; retryOf?: string; concurrency?: number; state: string; catalog: string; appState: string;
    runningVersion: string; latestVersion?: string;
    projects: {repositoryId: string; path: string; state: State; branch?: string;
      upstream?: string; incoming?: number; outgoing?: number; reason?: string; head?: string; target?: string}[];
  };
  let { workspaceId }: { workspaceId: string } = $props();
  let concurrency = $state<number | undefined>(4);
  const validLimit = $derived(concurrency !== undefined && Number.isInteger(concurrency) && concurrency >= 1 && concurrency <= 16);
  let result = $state.raw<Report>();
  let archive = $state.raw<ArchiveUpdateActivity>();
  let busy = $state(false);
  let error = $state('');
  let filter = $state<State>();
  let page = $state(1);
  const groups = $derived((Object.keys(labels) as State[]).map(state => ({
    state, rows: result?.projects.filter(row => row.state === state) ?? []
  })).filter(group => group.rows.length));
  const rows = $derived(groups.flatMap(group => !filter || group.state === filter ? group.rows : []));
  const count = $derived(groups.find(group => group.state === 'ready')?.rows.length ?? 0);
  const failed = $derived(groups.find(group => group.state === 'failed')?.rows.length ?? 0);
  const restart = $derived(archive?.state === 'restart-required');

  async function run(action: 'check' | 'plan' | 'apply' | 'report' | 'latest' | 'retry-failed') {
    const planning = action === 'plan' || action === 'check';
    if (busy || (planning && !validLimit)) return;
    busy = true;
    error = '';
    try {
      archive = await readArchiveUpdate(AbortSignal.timeout(5000)).catch(() => undefined);
      if (restart && action !== 'report' && action !== 'latest') return;
      const planId = action === 'apply' || action === 'retry-failed' ? result?.planId
        : action === 'report' ? result?.retryOf : undefined;
      const data = await command<Report>('workspace.update', {action, planId, concurrency: planning ? concurrency : undefined}, workspaceId);
      result = data.appState === 'unchecked' && result?.planId === data.planId && result
        ? {...data, appState: result.appState, latestVersion: result.latestVersion} : data;
      filter = undefined;
      page = 1;
    } catch (e) {
      error = e instanceof Error ? e.message : $i18n.t('ui:health.failed');
    } finally {
      busy = false;
    }
  }
</script>

<details class="workspace-update">
  <summary>{$i18n.t('ui:workspaceUpdate.title')}</summary>
  <p>{$i18n.t('ui:workspaceUpdate.hint')}</p>
  <div class="actions">
    <label>{$i18n.t('ui:git.parallel')}
      <input type="number" min="1" max="16" required bind:value={concurrency} disabled={busy} />
    </label>
    <button disabled={busy || !validLimit} onclick={() => run('plan')}>{$i18n.t('ui:workspaceUpdate.plan')}</button>
    <button disabled={busy || !validLimit} onclick={() => run('check')}>{$i18n.t('ui:workspaceUpdate.check')}</button>
    <button disabled={busy} onclick={() => run('latest')}>{$i18n.t('ui:workspaceUpdate.report')}</button>
  </div>
  {#if busy}<p role="status">{$i18n.t('ui:discovery.working')}</p>{/if}
  {#if error}<p role="alert">{error}</p>{/if}
  {#if restart}<p role="alert"><a href="#/environment">{$i18n.t('ui:runtime.restartRequired')} {archive?.installedVersion}</a></p>{/if}
  {#if result}
    <p>
      <a href="#/environment">Warigari {result.runningVersion}
        {#if result.latestVersion} → {result.latestVersion}{/if}
        {#if result.appState === 'unavailable'} · {$i18n.t('ui:updates.error')}{/if}
      </a> ·
      <a href="#/catalog-sync">{result.catalog === 'review' ? $i18n.t('ui:workspaceUpdate.catalog') :
        result.catalog === 'disconnected' ? $i18n.t('ui:health.disconnected') : $i18n.t('ui:health.accepted')}</a>
    </p>
    {#if result.retryOf}
      <button disabled={busy} onclick={() => run('report')}>{$i18n.t('ui:workspaceUpdate.original')} · {result.retryOf}</button>
    {/if}
    {#if result.planId}
      <code>{result.planId}</code>
      <small> · {$i18n.t('ui:git.parallel')} {result.concurrency ?? 4}</small>
    {/if}
    {#if result.state === 'complete' && failed && !restart}
      <p>{$i18n.t('ui:workspaceUpdate.retryHint')}</p>
      <button disabled={busy} onclick={() => run('retry-failed')}>{$i18n.t('ui:workspaceUpdate.retry')} ({failed})</button>
    {/if}
    {#if result.state === 'checked'}<p>{$i18n.t('ui:git.trackingHint')}</p>{/if}
    {#if result.state === 'complete' && !groups.some(g => g.state === 'updated' || g.state === 'failed')}
      <p role="status">{$i18n.t('ui:workspaceUpdate.empty')}</p>
    {/if}
    <div class="actions">
      {#each groups as group}
        <button aria-pressed={filter === group.state} onclick={() => {
          filter = filter === group.state ? undefined : group.state; page = 1;
        }}>{$i18n.t(labels[group.state])} ({group.rows.length})</button>
      {/each}
    </div>
    {#each rows.slice((page-1)*12, page*12) as row (row.repositoryId)}
      <article>
        <a href={'#/projects?' + new URLSearchParams({workspace: workspaceId, repository: row.repositoryId})}>{row.path}</a>
        <span>{$i18n.t(labels[row.state])} {row.reason && reasons[row.reason] ? $i18n.t(reasons[row.reason]) : row.reason ?? ''}</span>
        {#if row.branch}<code>{row.branch} → {row.upstream ?? '?'} · ↓{row.incoming ?? '?'} ↑{row.outgoing ?? '?'}</code>{/if}
        {#if row.target && row.state === 'ready'}<code title={row.target}>{row.head?.slice(0,10)} → {row.target.slice(0,10)}</code>{:else if row.head}<code title={row.head}>{row.head.slice(0,10)}</code>{/if}
      </article>
    {/each}
    <Pagination {page} pageCount={Math.ceil(rows.length/12)} label={$i18n.t('ui:workspaceUpdate.title')} onpage={value => page = value} />
    {#if result.state === 'planned' && count && !restart && !error}
      <button disabled={busy} onclick={() => run('apply')}>{$i18n.t('ui:git.pull')} ({count})</button>
    {/if}
  {/if}
</details>

<style>
  details { margin-block: .8rem; overflow-wrap: anywhere; }
  input { inline-size: 5rem; margin-inline-start: .35rem; }
  summary { cursor: pointer; font-weight: 600; }
  .actions, article { display: flex; flex-wrap: wrap; align-items: center; gap: .6rem; padding-block: .45rem; }
  article { border-top: 1px solid color-mix(in srgb, currentColor 15%, transparent); }
  article a { margin-inline-end: auto; }
  button[aria-pressed=true] { outline: 2px solid currentColor; }
</style>
