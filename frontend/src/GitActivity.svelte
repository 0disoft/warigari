<script lang="ts">
  import { onDestroy, untrack } from 'svelte';
  import { command } from './api';
  import { watchChanges } from './changes';
  import { i18n } from './i18n';

  type Row = {
    repositoryId: string; path: string; branch?: string; errorCode?: string;
    dirty: boolean; incoming: number | null; outgoing: number | null; observedAt?: string; fetchedAt?: string;
  };
  type Check = {
    repositoryId: string; path: string; branch?: string; verified: boolean;
    state: 'dirty' | 'ready' | 'diverged' | 'unknown' | 'unpublished';
    problem?: { message: string };
  };
  type Group = { retry?: boolean; batchId: string; repositoryIds: string[]; profileId?: string; revision?: string };
  let groups = $state<Group[]>([]);
  let migration = $state(false);
  type Preview = {
    batchId?: string;
    review: string; branches: Record<string, string>;
    profile: { id: string; revisions: { revision: string; entries: { placementId: string; commit: string }[] }[] };
  };
  let { workspaceId }: { workspaceId: string } = $props();
  let rows = $state<Row[]>([]);
  let selected = $state<string[]>([]);
  let checks = $state<Check[]>([]);
  let preview = $state<Preview>();
  let saved = $state(false);
  let name = $state('');
  let transport = $state('https');
  let error = $state('');
  let active = $state<AbortController>();
  let open = $state(false);
  let now = $state(Date.now());
  const filters = ['all', 'dirty', 'incoming', 'outgoing', 'problem', 'unchecked', 'stale'] as const;
  type Filter = typeof filters[number];
  let filter = $state<Filter>('all');
  function matches(row: Row, mode: Filter) {
    switch (mode) {
      case 'all': return true;
      case 'dirty': return row.dirty;
      case 'incoming': return !!row.incoming;
      case 'outgoing': return !!row.outgoing;
      case 'problem': return !!row.errorCode;
      case 'unchecked': return !row.observedAt;
      case 'stale': return !!row.observedAt && now - Date.parse(row.observedAt) >= 15 * 60_000;
    }
  }
  const visible = $derived(rows.filter(row => matches(row, filter)));
  const counts = $derived(filters.map(mode => ({ mode, count: rows.filter(row => matches(row, mode)).length })));
  const groupedIds = $derived(new Set(groups.flatMap(g => g.repositoryIds)));
  const selectedIds = $derived(new Set(selected));
  const paths = $derived(new Map(rows.map(row => [row.repositoryId, row.path])));

  function resetReview() {
    preview = undefined;
    checks = [];
    groups = [];
    migration = false;
    saved = false;
  }

  async function run(action: (signal: AbortSignal) => Promise<void>) {
    if (active) return;
    const controller = new AbortController();
    active = controller;
    // Activity refreshes cannot resolve an unconfirmed session save.
    if (action !== read || !groups.some(group => group.retry)) error = '';
    try { await action(controller.signal); }
    catch (cause) {
      if (!controller.signal.aborted) error = cause instanceof Error ? cause.message : String(cause);
    } finally { active = undefined; }
  }

  async function read(signal: AbortSignal) {
    const data = await command<{ projects: Row[] }>('workspace.activity', {}, workspaceId, 'execute', signal);
    rows = data.projects;
    const linked = new Set(rows.map(row => row.repositoryId));
    if (selected.some(id => !linked.has(id))) {
      selected = selected.filter(id => linked.has(id));
      resetReview();
    }
    now = Date.now();
  }

  $effect(() => {
    if (!open) return;
    untrack(() => void run(read));
    const clock = setInterval(() => now = Date.now(), 60_000);
    const stop = watchChanges(() => run(read), () => !!active, undefined, ['catalog', 'placements', 'gitStatus']);
    return () => { clearInterval(clock); stop(); };
  });
  onDestroy(() => active?.abort());

  function refresh() {
    resetReview();
    void run(async signal => {
      for (let start = 0; start < selected.length; start += 128) {
        await command('repo.status', { repositoryIds: selected.slice(start, start + 128) }, workspaceId, 'execute', signal);
      }
      await read(signal);
    });
  }

  function check() {
    resetReview();
    void run(async signal => {
      const report = await command<{ projects: Check[]; groups?: Group[]; migrationRequired?: boolean }>('workspace.handoff-check',
        { repositoryIds: selected, transport, includeGroups: true }, workspaceId, 'execute', signal);
      checks = report.projects;
      groups = report.groups ?? [];
      migration = !!report.migrationRequired;
    });
  }

  function save(group: Group, index: number) {
    if (group.retry) {
      void run(async signal => {
        const report = await command<{ projects: Check[]; groups?: Group[]; migrationRequired?: boolean }>('workspace.handoff-check',
          { repositoryIds: group.repositoryIds, transport, includeGroups: true }, workspaceId, 'execute', signal);
        migration = !!report.migrationRequired;
        const checked = new Map(report.projects.map(item => [item.repositoryId, item]));
        checks = checks.map(item => checked.get(item.repositoryId) ?? item);
        const next = report.groups?.[0];
        if (next && next.repositoryIds.length === group.repositoryIds.length) groups[index] = next;
        else error = $i18n.t('ui:handoff.problem');
      });
      return;
    }
    const { batchId, repositoryIds } = group;
    const review = preview?.batchId === batchId ? preview.review : undefined;
    const suffix = groups.length > 1 ? ' (' + (index + 1) + '/' + groups.length + ')' : '';
    preview = undefined;
    saved = false;
    void run(async signal => {
      group.retry = true;
      const result = await command<Preview>('session.save',
        { name: name.trim() + suffix, repositoryIds, transport, batchId, review }, workspaceId, review ? 'execute' : 'plan', signal);
      group.retry = false;
      if (review) {
        group.profileId = result.profile.id;
        group.revision = result.profile.revisions.at(-1)?.revision;
        saved = true;
      } else preview = { ...result, batchId };
    });
  }
</script>

<details class="preview git-activity" bind:open>
  <summary>{$i18n.t('ui:handoff.title')}</summary>
  {#if open}
    <div class="controls">
      {#each counts as entry}
        <button aria-pressed={filter === entry.mode} onclick={() => filter = entry.mode}>
          {$i18n.t(`ui:handoff.${entry.mode}`)} · {entry.count}
        </button>
      {/each}
    </div>
    <div class="list">
      {#each visible as row (row.repositoryId)}
        <div class="row">
          <input type="checkbox" aria-label={row.path} disabled={!!active || (selected.length >= 2048 && !selectedIds.has(row.repositoryId))}
            checked={selectedIds.has(row.repositoryId)} onchange={event => {
              resetReview();
              selected = event.currentTarget.checked ? [...selected, row.repositoryId] : selected.filter(id => id !== row.repositoryId);
            }} />
          <div>
            <a href={`#/projects?workspace=${workspaceId}&repository=${row.repositoryId}`}>{row.path}</a>
            {#if row.branch} · <code>{row.branch}</code>{/if}
            {#if row.dirty} · {$i18n.t('ui:rehearsal.dirty')}{/if}
            {#if row.incoming != null} · ↓ {row.incoming} ↑ {row.outgoing}{/if}
            {#if row.errorCode} · <code>{row.errorCode}</code>{/if}
            <small>{row.observedAt ? $i18n.t('ui:git.statusDates', {
              value: new Date(row.observedAt).toLocaleString(),
              value_2: row.fetchedAt ? new Date(row.fetchedAt).toLocaleString() : '—'
            }) : $i18n.t('ui:handoff.unchecked')}
            {#if matches(row, 'stale')} · {$i18n.t('ui:label.stale')}{/if}</small>
          </div>
        </div>
      {/each}
    </div>
    <div class="controls">
      <button disabled={!!active || !visible.length || visible.length > 2048}
        onclick={() => { resetReview(); selected = visible.map(row => row.repositoryId); }}>{$i18n.t('ui:handoff.select')}</button>
      <button disabled={!!active || !selected.length} onclick={() => { resetReview(); selected = []; }}>{$i18n.t('ui:handoff.clear')}</button>
      <span>{$i18n.t('ui:restoreSelection.count', { count: selected.length })} / 2048</span>
      <button disabled={!!active || !selected.length} onclick={refresh}>{$i18n.t('ui:git.refreshStatus')}</button>
      <select aria-label={$i18n.t('ui:readiness.remoteTransport')} disabled={!!active} bind:value={transport} onchange={resetReview}>
        <option value="https">HTTPS</option><option value="ssh">SSH</option>
      </select>
      <button class="primary-button" disabled={!!active || !selected.length} onclick={check}>{$i18n.t('ui:handoff.check')}</button>
      {#if active}<button onclick={() => active?.abort()}>{$i18n.t('ui:sync.stopCurrent')}</button>{/if}
    </div>
    {#if selected.length && selected.length <= 512}
      {#await import('./EnvironmentPanel.svelte') then { default: EnvironmentPanel }}
        {#key selected}<EnvironmentPanel {workspaceId} repositoryIds={selected} disabled={!!active} />{/key}
      {:catch cause}
        <p role="alert" class="error">{String(cause)}</p>
      {/await}
    {/if}
    {#if error}<p role="alert" class="error">{error}</p>{/if}
    {#each checks.filter(item => !groupedIds.has(item.repositoryId) || !item.verified || item.state !== 'ready') as item}
      <p><strong>{item.path}</strong> · {item.branch ?? '—'} · {$i18n.t(`ui:handoff.${item.state}`)}
        {#if item.problem} · {item.problem.message}{/if}</p>
    {/each}
    {#if migration}
      <p>{$i18n.t('ui:restoreProfiles.requiresV2')} <code>wrgr catalog migrate --json</code></p>
    {/if}
    {#if groups.length}
      <p>{$i18n.t('ui:handoff.ready')} {groups.reduce((sum, g) => sum + g.repositoryIds.length, 0)} / {checks.length}</p>
    {/if}
    {#if groups.some(g => !g.profileId)}
      <label>{$i18n.t('ui:handoff.name')} <input bind:value={name} maxlength={groups.length > 1 ? 152 : 160} disabled={!!active} oninput={() => preview = undefined} /></label>
    {/if}
    {#each groups as group, i (group.batchId)}
      <div class="group">
        <strong>{$i18n.t('ui:batch.group')} {i+1}/{groups.length} · {$i18n.t('ui:restoreSelection.count', { count: group.repositoryIds.length })}</strong>
        <code title={group.batchId}>{group.batchId.slice(7, 19)}</code>
        {#if group.profileId}
          <p>✓ <code>{group.profileId} · {group.revision}</code></p>
        {:else}
          <button disabled={!!active || (!group.retry && !name.trim())} onclick={() => save(group, i)}>{$i18n.t(group.retry ? 'ui:handoff.check' : preview?.batchId === group.batchId ? 'ui:handoff.save' : 'ui:handoff.preview')}</button>
        {/if}
        {#if preview?.batchId === group.batchId}
          {#each preview.profile.revisions.at(-1)?.entries ?? [] as pin}
            <p>{paths.get(pin.placementId)} · {preview.branches[pin.placementId]} · <code>{pin.commit}</code></p>
          {/each}
        {:else}
          <p>{group.repositoryIds.map(id => paths.get(id)).join(' · ')}</p>
        {/if}
      </div>
    {/each}
    {#if saved}<p role="status">{$i18n.t('ui:handoff.saved')}</p>{/if}
  {/if}
</details>

<style>
  .controls { display: flex; flex-wrap: wrap; align-items: center; gap: .5rem; margin-block: .8rem; }
  .controls [aria-pressed=true] { font-weight: 700; border-color: currentColor; }
  .list { max-height: 22rem; overflow: auto; }
  .row { display: flex; gap: .75rem; align-items: center; padding-block: .5rem; border-bottom: 1px solid var(--line); }
  .row, p { overflow-wrap: anywhere; }
  small { display: block; margin-top: .25rem; }
  .group { overflow-wrap: anywhere; padding-block: .8rem; border-top: 1px solid var(--line); }
</style>
