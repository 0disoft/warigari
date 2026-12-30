<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { command, readArchiveUpdate, type ArchiveUpdateActivity } from './api';
  import { i18n } from './i18n';
  import Pagination from './Pagination.svelte';

  const labels = {
    ready: 'ui:workspaceUpdate.ready', updated: 'ui:workspaceUpdate.updated',
    failed: 'ui:batch.failed', dirty: 'ui:handoff.dirty', diverged: 'ui:locations.diverged',
    ahead: 'ui:handoff.outgoing', held: 'ui:workspaceUpdate.held',
    behind: 'ui:handoff.incoming', current: 'ui:workspaceUpdate.current'
  } as const;
  const reasons: Record<string, 'ui:projects.detached' | 'ui:git.noUpstream' | 'ui:locations.local' | 'ui:locations.mismatch' | 'ui:scope.hold'> = {
    GIT_DETACHED_HEAD: 'ui:projects.detached', GIT_UPSTREAM_MISSING: 'ui:git.noUpstream',
    GIT_IN_PROGRESS: 'ui:scope.hold', LOCAL_ONLY: 'ui:locations.local', BINDING_AMBIGUOUS: 'ui:locations.mismatch'
  };
  type State = keyof typeof labels;
  type Coverage = { total: number; verified: number; failed: number; unchecked: number; legacy: boolean; latestVerifiedAt?: string };
  type Report = {
    coverage?: Coverage;
    flow?: Flow;
    counts?: Partial<Record<State, number>>; revision?: string; page?: number; pageCount?: number;
    planId?: string; retryOf?: string; concurrency?: number; state: string; catalog: string; appState: string;
    runningVersion: string; latestVersion?: string;
    projects: {repositoryId: string; path: string; state: State; branch?: string;
      upstream?: string; incoming?: number; outgoing?: number; reason?: string; head?: string; target?: string}[];
  };
  type Observation = { repositoryId: string; beforeHead?: string; afterHead?: string; remote: string; remoteCheckedAt?: string; state: State };
  const reviewLabels = {
    restart: 'ui:replan.restart', catalog: 'ui:replan.catalog', checkout: 'ui:replan.checkout',
    upstream: 'ui:replan.upstream', unavailable: 'ui:replan.unavailable', fingerprint: 'ui:replan.fingerprint',
    retired: 'ui:replan.retired', policy: 'ui:flow.policy', connection: 'ui:flow.connection',
    added: 'ui:flow.added', removed: 'ui:flow.removed', excluded: 'ui:flow.excluded',
    placement: 'ui:flow.changed', dirty: labels.dirty, diverged: labels.diverged
  } as const;
  type Flow = {
    reviewDetails?: {checkedAt: string; remaining: string[]; reasons: {code: keyof typeof reviewLabels; repositoryIds: string[]}[]};
    coverage?: Coverage;
    names?: Record<string,string>; intentId?: string; planId?: string; state: string; review?: string; fetch: boolean; concurrency: number;
    runningVersion: string; installedVersion: string; startedVersion: string; restartRequired: boolean;
    checkedSHA?: string; acceptedSHA?: string; catalogCheckedAt?: string;
    requiresReview: boolean; policyChanged: boolean; connectionChanged: boolean;
    selected: string[]; changed: string[]; removed: string[]; excluded: string[]; added: string[];
    projects: Observation[]; counts: Partial<Record<State, number>>;
  };
  let { workspaceId, returning }: { workspaceId: string; returning: boolean } = $props();
  let flow = $state.raw<Flow>();
  let pending = $state.raw<Flow>();
  let panel: HTMLElement;
  const clock = $derived(new Intl.DateTimeFormat($i18n.locale, {dateStyle: 'short', timeStyle: 'medium'}));
  let generation = 0;
  const observations = $derived(new Map(flow?.projects.map(row => [row.repositoryId, row])));
  const catalogLink = $derived('#/catalog-sync?' + new URLSearchParams({ workspace: workspaceId, update: workspaceId }));

  async function inspect(data?: Report) {
    const request = ++generation;
    const planId = data?.planId;
    const repositoryIds = data?.projects.slice(0, 12).map(p => p.repositoryId);
    if (data?.revision && !data.flow) {
      // Reports created before verification evidence was recorded.
      flow = undefined;
      return;
    }
    const next = (data?.state === 'planned' ? undefined : data?.flow) ?? await command<Flow>('workspace.update-flow', {
      action: planId ? 'report' : 'inspect', planId, compact: true, includeCoverage: true, includeReview: !data || data.state === 'planned', repositoryIds
    }, workspaceId);
    if (request !== generation) return;
    flow = next;
    if (!planId) pending = next.requiresReview && next.state !== 'planned' ? next : undefined;
    if (next.state !== 'planned' && next.requiresReview && !next.review) {
      const latest = await command<Flow>('workspace.update-flow', {action: 'inspect', compact: true}, workspaceId);
      if (request === generation && latest.intentId === next.intentId) pending = latest;
    }
    if (!data && (pending || returning)) {
      concurrency = next.concurrency ?? 4;
      await tick();
      if (returning) panel.querySelector('h3')?.focus();
    }
  }

  onMount(() => {
    void inspect().catch(e => { error = e.message; });
    return () => { generation++; };
  });

  async function resume() {
    if (busy || !pending?.review) return;
    busy = true;
    error = '';
    generation++;
    try {
      const next = await command<Flow>('workspace.update-flow', { action: 'resume', intentId: pending.intentId, review: pending.review, compact: true }, workspaceId);
      flow = next;
      pending = next.requiresReview ? next : undefined;
      result = undefined;
      page = 1;
      filter = undefined;
      if (next.planId) {
        result = await command<Report>('workspace.update-page', {planId: next.planId, includeFlow: true, includeCoverage: true}, workspaceId);
        await inspect(result);
      }
    } catch (e) {
      error = e instanceof Error ? e.message : $i18n.t('ui:health.failed');
      await inspect().catch(() => {});
    } finally { busy = false; }
  }
  let concurrency = $state<number | undefined>(4);
  const validLimit = $derived(concurrency !== undefined && Number.isInteger(concurrency) && concurrency >= 1 && concurrency <= 16);
  let result = $state.raw<Report>();
  let archive = $state.raw<ArchiveUpdateActivity>();
  let busy = $state(false);
  let error = $state('');
  let filter = $state<State>();
  let page = $state(1);
  const counts = $derived.by(() => {
    if (result?.counts) return result.counts;
    const totals: Partial<Record<State, number>> = {};
    for (const row of result?.projects ?? []) totals[row.state] = (totals[row.state] ?? 0) + 1;
    return totals;
  });
  const coverage = $derived(result?.revision ? result.coverage :
    result?.planId && result.planId === flow?.planId ? flow.coverage : undefined);
  const groups = $derived((Object.keys(labels) as State[]).filter(state => counts[state]));
  const rows = $derived(!filter || result?.revision ? result?.projects ?? [] : result?.projects.filter(row => row.state === filter) ?? []);
  const count = $derived(counts.ready ?? 0);
  const failed = $derived(counts.failed ?? 0);

  function withAppStatus(data: Report): Report {
    if (data.appState !== 'unchecked' || !result?.planId || result.planId !== data.planId ||
        result.runningVersion !== data.runningVersion) return data;
    return { ...data, appState: result.appState, latestVersion: result.latestVersion };
  }

  async function selectPage(next: number, state?: State) {
    if (busy || !result) return;
    if (!result.revision) {
      page = next;
      filter = state;
      const visible = state ? result.projects.filter(row => row.state === state) : result.projects;
      await inspect({ ...result, projects: visible.slice((next-1)*12, next*12) }).catch(e => { error = e.message; });
      return;
    }
    busy = true;
    error = '';
    const current = result;
    try {
      const data = await command<Report>('workspace.update-page', {
        includeFlow: true, includeCoverage: true, planId: current.planId, page: next, state, revision: current.revision
      }, workspaceId);
      if (current !== result) return;
      filter = current.revision === data.revision ? state : undefined;
      page = data.page ?? 1;
      result = withAppStatus(data);
      await inspect(result);
    } catch (e) {
      error = e instanceof Error ? e.message : $i18n.t('ui:health.failed');
    } finally {
      busy = false;
    }
  }
  const restart = $derived(archive?.state === 'restart-required');

  async function run(action: 'check' | 'plan' | 'apply' | 'report' | 'latest' | 'retry-failed' | 'replan-remaining') {
    const planning = action === 'plan' || action === 'check';
    if (busy || (planning && !validLimit)) return;
    busy = true;
    generation++;
    error = '';
    try {
      const saved = action === 'report' || action === 'latest';
      const activity = readArchiveUpdate(AbortSignal.timeout(5000)).catch(() => undefined);
      if (!saved) {
        archive = await activity;
        if (restart) {
          if (planning) {
            pending = await command<Flow>('workspace.update-flow', {action: 'start', concurrency, fetch: action === 'plan'}, workspaceId);
            flow = pending;
            result = undefined;
          }
          return;
        }
      }
      const planId = action === 'replan-remaining' ? flow?.planId : action === 'apply' || action === 'retry-failed' ? result?.planId
        : action === 'report' ? result?.retryOf : undefined;
      const data = saved
        ? await command<Report>('workspace.update-page', { planId, includeFlow: true, includeCoverage: true }, workspaceId)
        : await command<Report>('workspace.update', {action, planId, concurrency: planning ? concurrency : undefined}, workspaceId);
      if (saved) archive = await activity;
      result = withAppStatus(data);
      filter = undefined;
      page = 1;
      if (!saved) pending = undefined;
      await inspect(data);
    } catch (e) {
      error = e instanceof Error ? e.message : $i18n.t('ui:health.failed');
      if (action === 'apply' && result?.planId) {
        // Earlier groups may already be final even when a later checkout changed.
        const planId = result.planId;
        flow = undefined;
        try {
          result = withAppStatus(await command<Report>('workspace.update-page', {planId, includeFlow: true, includeCoverage: true}, workspaceId));
          filter = undefined;
          page = 1;
          await inspect(result);
        } catch (refreshError) {
          if (refreshError instanceof Error && refreshError.message !== error) error += ' ' + refreshError.message;
        }
      } else if (action !== 'report' && action !== 'latest') await inspect().catch(() => {});
    } finally {
      busy = false;
    }
  }
</script>

<section class="workspace-update" class:expanded={!!(result || pending || flow?.requiresReview || error)} bind:this={panel} aria-labelledby="update-title">
  <div class="update-heading">
  <h3 id="update-title" tabindex="-1">{$i18n.t('ui:workspaceUpdate.title')}</h3>
    {#if !pending}
      <label>{$i18n.t('ui:git.parallel')}
        <input type="number" min="1" max="16" required bind:value={concurrency} disabled={busy} />
      </label>
    {/if}
  </div>
  <p>{$i18n.t('ui:workspaceUpdate.hint')}</p>
  {#if pending}
    <div class="resume-update" aria-live="polite">
      <strong>{$i18n.t('ui:flow.resume')} · {pending.selected.length}</strong>
      <p>{$i18n.t('ui:git.parallel')} {pending.concurrency} · Warigari {pending.startedVersion} → {pending.runningVersion}</p>
      {#if pending.policyChanged}<p>{$i18n.t('ui:flow.policy')}</p>{/if}
      {#if pending.connectionChanged}<p>{$i18n.t('ui:flow.connection')}</p>{/if}
      {#each ['added', 'removed', 'excluded', 'changed'] as kind}
        {@const ids = pending[kind as 'added'|'removed'|'excluded'|'changed']}
        {#if ids.length}
          <p>{$i18n.t(`ui:flow.${kind as 'added'|'removed'|'excluded'|'changed'}`)} ({ids.length}) · {#each ids as id}<span title={id}>{pending.names?.[id] ?? id} </span>{/each}</p>
        {/if}
      {/each}
      <div class="actions">
        {#if pending.state === 'blocked'}<a class="button-link" href={catalogLink}>{$i18n.t('ui:workspaceUpdate.catalog')}</a>{/if}
        <button disabled={busy || !pending.selected.length || restart || pending.restartRequired} onclick={resume}>
          {$i18n.t(pending.fetch ? 'ui:flow.fetch' : 'ui:workspaceUpdate.check')}
        </button>
        <button disabled={busy} onclick={() => { pending = undefined; flow = undefined; result = undefined; }}>{$i18n.t('ui:flow.new')}</button>
      </div>
    </div>
  {/if}
  {#if !pending}
  <div class="actions">
    <button class="primary-button" disabled={busy || !validLimit} onclick={() => run('plan')}>{$i18n.t('ui:workspaceUpdate.plan')}</button>
    <button disabled={busy || !validLimit} onclick={() => run('check')}>{$i18n.t('ui:workspaceUpdate.check')}</button>
    <button disabled={busy} onclick={() => run('latest')}>{$i18n.t('ui:workspaceUpdate.report')}</button>
  </div>
  {/if}
  {#if flow?.state === 'planned' && flow.reviewDetails && flow.requiresReview && (!result || result.planId === flow.planId)}
    <div class="resume-update" aria-live="polite">
      <strong>{$i18n.t('ui:replan.checked')} · <time datetime={flow.reviewDetails.checkedAt}>{clock.format(new Date(flow.reviewDetails.checkedAt))}</time></strong>
      {#each flow.reviewDetails.reasons as reason}
        <p>{$i18n.t(reviewLabels[reason.code])} ({reason.repositoryIds.length})
          {#each reason.repositoryIds as id}<span title={id}>{flow.names?.[id] ?? id} </span>{/each}
        </p>
      {/each}
      {#if flow.reviewDetails.remaining.length && !flow.restartRequired && !restart}
        <p>{$i18n.t('ui:replan.hint')}</p>
        <button disabled={busy} onclick={() => run('replan-remaining')}>{$i18n.t('ui:replan.remaining')} ({flow.reviewDetails.remaining.length})</button>
      {/if}
    </div>
  {/if}
  {#if flow?.intentId && (pending || result || flow.state === 'checked')}
    <div class="update-evidence">
      <small>{flow.intentId}</small>
      <p>Warigari {flow.startedVersion} → {flow.runningVersion} · {$i18n.t('ui:flow.installed')} {flow.installedVersion}</p>
      {#if flow.restartRequired}<a href="#/environment">{$i18n.t('ui:runtime.restartRequired')}</a>{/if}
      {#if flow.checkedSHA || flow.acceptedSHA}
        <p>{$i18n.t('ui:flow.checked')} <code>{flow.checkedSHA || '—'}</code> · {#if flow.catalogCheckedAt}<time datetime={flow.catalogCheckedAt}>{clock.format(new Date(flow.catalogCheckedAt))}</time>{:else}—{/if}</p>
        <p>{$i18n.t('ui:flow.accepted')} <code>{flow.acceptedSHA || '—'}</code></p>
      {/if}
      {#if !result && flow.state === 'checked'}
        <p>{$i18n.t('ui:git.trackingHint')}</p>
        {#each Object.keys(flow.counts) as key}<span>{$i18n.t(labels[key as State])} {flow.counts[key as State]} </span>{/each}
      {/if}
    </div>
  {/if}
  {#if busy}<p role="status">{$i18n.t('ui:discovery.working')}</p>{/if}
  {#if error}<p role="alert">{error}</p>{/if}
  {#if restart}<p role="alert"><a href="#/environment">{$i18n.t('ui:runtime.restartRequired')} {archive?.installedVersion}</a></p>{/if}
  {#if result}
    <p>
      <a href="#/environment">Warigari {result.runningVersion}
        {#if result.latestVersion} → {result.latestVersion}{/if}
        {#if result.appState === 'unavailable'} · {$i18n.t('ui:updates.error')}{/if}
      </a> ·
      <a href={catalogLink}>{result.catalog === 'review' ? $i18n.t('ui:workspaceUpdate.catalog') :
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
    {#if coverage}
      <p class="coverage">
        {#if coverage.legacy}
          {$i18n.t('ui:flow.legacy')}
        {:else if coverage.total === 0}
          {$i18n.t('ui:flow.noTargets')}
        {:else}
          {$i18n.t('ui:flow.verified')} {coverage.verified}/{coverage.total} ·
          {$i18n.t('ui:flow.remoteFailed')} {coverage.failed} ·
          {$i18n.t('ui:flow.unchecked')} {coverage.unchecked}
          {#if coverage.latestVerifiedAt}
            · {$i18n.t('ui:flow.lastVerified')} <time datetime={coverage.latestVerifiedAt}>{clock.format(new Date(coverage.latestVerifiedAt))}</time>
          {/if}
        {/if}
      </p>
    {/if}
    {#if result.state === 'complete' && groups.length === 1 && coverage && !coverage.legacy && coverage.total > 0 && counts.current === coverage.total && coverage.verified === coverage.total}
      <p role="status">{$i18n.t('ui:workspaceUpdate.empty')}</p>
    {/if}
    <div class="actions">
      {#each groups as state}
        <button disabled={busy} aria-pressed={filter === state} onclick={() => selectPage(1, filter === state ? undefined : state)}>
          {$i18n.t(labels[state])} ({counts[state]})
        </button>
      {/each}
    </div>
    {#each (result.revision ? rows : rows.slice((page-1)*12, page*12)) as row (row.repositoryId)}
      {@const observation = observations.get(row.repositoryId)}
      <article data-state={row.state}>
        <small class="verification">{observation?.remote === 'verified' && observation.remoteCheckedAt && Number.isFinite(Date.parse(observation.remoteCheckedAt)) ? $i18n.t('ui:flow.verified') : observation?.remote === 'failed' ? $i18n.t('ui:batch.failed') : $i18n.t('ui:flow.unchecked')} {#if observation?.remoteCheckedAt && Number.isFinite(Date.parse(observation.remoteCheckedAt))}<time datetime={observation.remoteCheckedAt}>{clock.format(new Date(observation.remoteCheckedAt))}</time>{/if}</small>
        {#if observation?.afterHead}<code title={observation.beforeHead}>{observation.beforeHead?.slice(0,10)} → {observation.afterHead.slice(0,10)}</code>{/if}
        <a href={'#/projects?' + new URLSearchParams({workspace: workspaceId, repository: row.repositoryId})}>{row.path}</a>
        <span class="report-state">{$i18n.t(labels[row.state])} {row.reason && reasons[row.reason] ? $i18n.t(reasons[row.reason]) : row.reason ?? ''}</span>
        {#if row.branch}<code class="branch">{row.branch} → {row.upstream ?? '?'} · ↓{row.incoming ?? '?'} ↑{row.outgoing ?? '?'}</code>{/if}
        {#if row.target && row.state === 'ready'}<code title={row.target}>{row.head?.slice(0,10)} → {row.target.slice(0,10)}</code>{:else if row.head && !observation?.afterHead}<code title={row.head}>{row.head.slice(0,10)}</code>{/if}
      </article>
    {/each}
    <Pagination {page} disabled={busy} pageCount={result.pageCount ?? Math.ceil(rows.length/12)} label={$i18n.t('ui:workspaceUpdate.title')} onpage={value => selectPage(value, filter)} />
    {#if result.state === 'planned' && count && !restart && !error && !pending && !flow?.requiresReview && (!flow || (flow.planId === result.planId && flow.state === 'planned'))}
      <button class="primary-button" disabled={busy} onclick={() => run('apply')}>{$i18n.t('ui:git.pull')} ({count})</button>
    {/if}
  {/if}
</section>

<style>
  .resume-update, .update-evidence { border-top: 1px solid var(--line); padding-block: .65rem; }
  .update-evidence p, .resume-update p { margin-block: .35rem; }
  .workspace-update { overflow-wrap: anywhere; min-width: 0; }
  .update-heading { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: .65rem; }
  .update-heading label { color: var(--text-muted); font-size: var(--text-small); }
  input { inline-size: 5rem; margin-inline-start: .35rem; }

  .actions, article { display: flex; flex-wrap: wrap; align-items: center; gap: .6rem; padding-block: .45rem; }
  article { border-top: 1px solid color-mix(in srgb, currentColor 15%, transparent); }
  article a { margin-inline-end: auto; }
  button[aria-pressed=true] { outline: 2px solid currentColor; }
</style>
