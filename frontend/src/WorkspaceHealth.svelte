<script lang="ts">
  import UpdateScope from './UpdateScope.svelte';
  import WorkspaceUpdate from './WorkspaceUpdate.svelte';
  import WorkspaceLocations from './WorkspaceLocations.svelte';
  import { onMount } from 'svelte';
  import { command, type AutoSyncActivity } from './api';
  import { watchChanges } from './changes';
  import { i18n } from './i18n';
  import { catalogCheckLabels } from './ui-text';

  const states = ["ready","restore","environment","review","unchecked"] as const;
  type State = typeof states[number];
  type Action = 'connect-folder' | 'review-existing-checkout' | 'clone' | 'resolve-conflict' | 'publish-local-work' | 'install-runtime' | 'unlock-vault' | 'open-project' | 'review-recovery' | 'review-restore' | 'review-placement' | 'review-git' | 'review-local-work' | 'verify' | 'review-runtime' | 'review-vault';
  type Row = {
    repositoryId: string; path: string; state: State; next: Action;
    recordedGit?: { observedAt?: string; branch?: string; dirty: boolean; incoming: number | null; outgoing: number | null };
    check?: { dirty?: boolean };
    restore?: { kind: string };
  };
  type Report = {
    rootLinked: boolean;
    catalog: 'disconnected' | 'no-baseline' | 'local-changes' | 'accepted';
    acceptedCommit?: string; checkedAt?: string; total: number;
    counts: Record<State, number>; projects: Row[];
  };
  let { workspaceId, autoSync, returning }: { returning: boolean; workspaceId: string; autoSync: AutoSyncActivity | null } = $props();
  let locations = $state<ReturnType<typeof WorkspaceLocations>>();
  let report = $state.raw<Report>();
  let busy = $state(false);
  let failed = $state(false);
  let filter = $state<State>();
  let offset = $state(0);
  let names = $state('');
  let subset = $state(false);
  const size = 12;
  const rows = $derived(report?.projects.filter(row => !filter || row.state === filter) ?? []);
  const page = $derived(rows.slice(offset, offset + size));
  const locationIds = $derived(subset || (report?.total ?? 0) > 512 ? page.map(p => p.repositoryId) : undefined);
  const latest = $derived(autoSync?.lastAttempt);
  const format = $derived(new Intl.DateTimeFormat($i18n.locale, { dateStyle: 'short', timeStyle: 'medium' }));
  const controller = new AbortController();

  async function read(inspect = false, repositoryIds?: string[]) {
    if (busy) return;
    busy = true;
    failed = false;
    try {
      const credentials = names.trim().split(/[\s,]+/).filter(Boolean);
      report = await command<Report>('workspace.health', inspect ? {
        inspect, repositoryIds, credentialNames: credentials.length ? credentials : undefined
      } : {}, workspaceId, 'execute', controller.signal);
      subset = !!repositoryIds;
      filter = undefined;
      offset = 0;
    } catch {
      failed = true;
    } finally {
      busy = false;
    }
  }

  onMount(() => {
    void read();
    const stop = watchChanges(() => read(), () => busy, undefined,
      ['catalog', 'placements', 'gitStatus', 'files', 'sync', 'profile']);
    return () => { stop(); controller.abort(); };
  });

  function link(row: Row) {
    switch (row.next) {
      case 'review-recovery': return '#/history';
      case 'unlock-vault': case 'review-vault': return '#/vault';
      case 'connect-folder': return '#/catalog-sync?' + new URLSearchParams({ workspace: workspaceId, task: 'root' });
      case 'review-placement': case 'resolve-conflict':
        if (row.next === 'review-placement' || row.restore) {
          return '#/catalog-sync?' + new URLSearchParams({ workspace: workspaceId, task: 'placement' });
        }
    }
    return '#/projects?' + new URLSearchParams({ workspace: workspaceId, repository: row.repositoryId });
  }
</script>

<div class="workspace-health" aria-busy={busy}>
  <div class="line health-heading">
    <h3>{$i18n.t('ui:health.title')}</h3>
    {#if subset && report}<strong>{$i18n.t('ui:health.selection')} ({report.total})</strong>{/if}
    {#if report?.checkedAt}
      <time datetime={report.checkedAt}>{format.format(new Date(report.checkedAt))}</time>
    {:else if report}
      <span>{$i18n.t('ui:health.recorded')}</span>
    {/if}
    {#if failed || report?.checkedAt || subset}
      <button disabled={busy} onclick={() => read()}>{$i18n.t('ui:health.recorded')}</button>
    {/if}
  </div>
  {#if failed}<p role="alert">{$i18n.t('ui:health.failed')}</p>{/if}
  {#if report}
    <div class="line catalog-status">
      <a href="#/catalog-sync">{$i18n.t(`ui:health.${report.catalog}`)}</a>
      {#if report.acceptedCommit}<code title={report.acceptedCommit}>{report.acceptedCommit.replace(/^git:/, '').slice(0, 8)}</code>{/if}
      {#if latest}
        <span>{$i18n.t('ui:sync.lastCheck')} · {$i18n.t(catalogCheckLabels[latest.state])}</span>
        <time datetime={latest.finishedAt}>{format.format(new Date(latest.finishedAt))}</time>
      {/if}
    </div>
    <div class="health-tools">
    {#key workspaceId}<UpdateScope {workspaceId} compare={locations ? id => locations?.inspectMissing(id) : undefined} />{/key}
    {#if report.rootLinked}
      {#key workspaceId}<WorkspaceUpdate {returning} {workspaceId} />{/key}
    {/if}
    </div>
    {#if report.total}
      <div class="recommendations">
        <div class="recommendation-heading">
          <h3>{$i18n.t('ui:health.details')} ({rows.length})</h3>
          <div class="line health-totals">
            {#each states as state}
              {#if report.counts[state]}
                <button aria-pressed={filter === state} disabled={busy} data-filter={state}
                  onclick={() => { filter = filter === state ? undefined : state; offset = 0; }}>
                  {$i18n.t(`ui:health.${state}`)} <strong>{report.counts[state]}</strong>
                </button>
              {/if}
            {/each}
          </div>
        </div>
        <div class="line inspection">
          <label>{$i18n.t('ui:health.names')} <input disabled={busy} bind:value={names} placeholder="API_KEY, TOKEN" /></label>
          <button disabled={busy} onclick={() => read(true, subset || (report?.total ?? 0) > 512 ? page.map(p => p.repositoryId) : undefined)}>
            {$i18n.t(subset || report.total > 512 ? 'ui:health.subset' : 'ui:health.inspect')}
          </button>
        </div>
        {#each page as row (row.repositoryId)}
          <div class="line project" data-state={row.state}>
            <strong>{row.path}</strong>
            <span>{$i18n.t(`ui:health.${row.state}`)}</span>
            <div class="git-evidence">
              {#if row.recordedGit?.observedAt}
                <small>Git · {row.recordedGit.branch ?? ''} · {format.format(new Date(row.recordedGit.observedAt))}</small>
              {/if}
              {#if row.recordedGit?.incoming}<small>{$i18n.t('ui:projects.incoming')} {row.recordedGit.incoming}</small>{/if}
              {#if row.recordedGit?.outgoing}<small>{$i18n.t('ui:projects.outgoing')} {row.recordedGit.outgoing}</small>{/if}
              {#if row.check ? row.check.dirty : row.recordedGit?.dirty}<small class="local-edits">{$i18n.t('ui:rehearsal.dirty')}</small>{/if}
            </div>
            {#if row.next === 'verify'}
              <button disabled={busy} onclick={() => read(true, [row.repositoryId])}>{$i18n.t('ui:health.verify')}</button>
            {:else if row.next === 'install-runtime' || row.next === 'review-runtime'}
              <span>{$i18n.t(`ui:health.${row.next}`)}</span>
              {#await import('./EnvironmentPanel.svelte') then { default: EnvironmentPanel }}
                <EnvironmentPanel {workspaceId} repositoryIds={[row.repositoryId]} disabled={busy} />
              {:catch}
                <p role="alert">{$i18n.t('ui:health.failed')}</p>
              {/await}
            {:else}
              <a href={link(row)}>{$i18n.t(`ui:health.${row.next}`)}</a>
            {/if}
          </div>
        {/each}
        {#if rows.length > size}
          <div class="line">
            <button disabled={busy || !offset} onclick={() => offset -= size}>{$i18n.t('ui:pagination.previous')}</button>
            {$i18n.t('ui:pagination.page', { current: offset / size + 1, total: Math.ceil(rows.length / size) })}
            <button disabled={busy || offset + size >= rows.length} onclick={() => offset += size}>{$i18n.t('ui:pagination.next')}</button>
          </div>
        {/if}
      </div>
      {#if report.rootLinked && (!locationIds || locationIds.length)}
        {#key JSON.stringify([workspaceId, locationIds])}
          <WorkspaceLocations bind:this={locations} {workspaceId} repositoryIds={locationIds} />
        {/key}
      {/if}
    {/if}
  {/if}
</div>

<style>
  .workspace-health { margin-block: 1rem; overflow-wrap: anywhere; }
  .line { display: flex; flex-wrap: wrap; align-items: center; gap: .6rem 1rem; padding-block: .45rem; }
  h3 { margin: 0; }
  .project { border-top: 1px solid currentColor; }
  .project strong { flex: 1 1 14rem; }
  button[aria-pressed=true] { outline: 2px solid currentColor; }
  input { max-width: 100%; }

</style>
