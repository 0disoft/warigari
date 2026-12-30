<script lang="ts">
  import Circle from '@lucide/svelte/icons/circle';
  import CircleCheck from '@lucide/svelte/icons/circle-check';
  import CircleDot from '@lucide/svelte/icons/circle-dot';
  import SessionComparison from './SessionComparison.svelte';
  import RestorePlacementRow from './RestorePlacementRow.svelte';
  import DeviceExclusions from './DeviceExclusions.svelte';
  import OfflinePackage from './OfflinePackage.svelte';
  import NetworkLimit from './NetworkLimit.svelte';
  import { onMount } from 'svelte';
  import { command, applySetup, type RestorePlacement, type WorkspaceListing } from './api';
  import { setupLabels } from './ui-text';
  import { i18n } from './i18n';

  let { listing }: { listing: WorkspaceListing | null } = $props();
  const modes = ['all', 'selected', 'session', 'reconnect', 'catalog'] as const;
  const stages = ['workspace', 'root', 'discovery', 'checkout', 'runtime', 'credentials', 'verification'] as const;
  type Mode = typeof modes[number];
  type Stage = typeof stages[number] | 'complete' | 'cancelled' | 'catalog' | 'git';
  type Saved = { packBytes?: number; networkLimit?: number; batches?: {operationId?: string; profileId?: string; profileRevision?: string; state: keyof typeof setupLabels; done: number; failed: number; waiting: number}[]; setupId: string; workspaceId: string; mode: Mode; stage: Stage; cancelled?: boolean; jobIds?: string[] };
  type Inspection = { git: boolean; github: boolean; catalog: boolean; setups: Saved[] };
  type Report = Saved & {
    ready: boolean; completed: string[]; pending: string[]; review?: string;
    approval?: 'bind' | 'clone' | 'profile' | 'runtime';
    placements?: RestorePlacement[];
    items?: { repositoryId: string; action: string; path: string; remote?: string; commit?: string }[];
    tools?: { tool: string; version?: string; state: string }[];
    checks?: { repositoryId: string; issues: string[] }[];
    credentials?: { name: string; state: string }[];
  };
  type Project = { repositoryId: string; path: string };
  let inspection = $state<Inspection>();
  let report = $state.raw<Report>();
  let sessions = $state<{ profileId: string; revision: string; name: string }[]>([]);
  let projects = $state<Project[]>([]);
  let chosen = $state('');
  const workspace = $derived(chosen || listing?.activeWorkspaceId || listing?.workspaces[0]?.id || '');
  const current = $derived(listing?.workspaces.find(w => w.id === workspace));
  let mode = $state<Mode>('all');
  let policyVersion = $state(0);
  let selected = $state<string[]>([]);
  let independent = $state(false);
  let networkLimit = $state(2);
  let profiles = $state<string[]>([]);
  let names = $state('');
  let approved = $state(false);
  let busy = $state(false);
  let error = $state('');
  let accepted = $state('');
  const issues = $derived(new Map(report?.checks?.map(c => [c.repositoryId, c.issues])));
  const rootLink = $derived('#/catalog-sync?' + new URLSearchParams({ workspace, task: 'root' }));

  async function run(task: () => Promise<void>) {
    if (busy) return;
    busy = true;
    error = '';
    approved = false;
    try { await task(); }
    catch (cause) { error = cause instanceof Error ? cause.message : $i18n.t('ui:health.failed'); }
    finally { busy = false; }
  }
  async function inspect() {
    inspection = await command<Inspection>('setup.inspect');
  }
  onMount(() => { void run(inspect); });

  $effect(() => {
    void policyVersion;
    const id = workspace;
    const controller = new AbortController();
    projects = [];
    selected = [];
    profiles = [];
    if (mode === 'selected' && id) {
      command<{ projects: Project[] }>('workspace.health', {}, id, 'execute', controller.signal)
        .then(data => { if (!controller.signal.aborted) projects = data.projects; })
        .catch(() => { if (!controller.signal.aborted) error = $i18n.t('ui:health.failed'); });
    } else if (mode === 'session') {
      command<{ profiles: { id: string; revisions: { revision: string; name: string }[] }[] }>('profile.list', {}, undefined, 'execute', controller.signal)
        .then(data => { if (!controller.signal.aborted) sessions = data.profiles.map(p => ({ profileId: p.id, revision: p.revisions.at(-1)?.revision ?? '', name: p.revisions.at(-1)?.name ?? p.id })); })
        .catch(() => { if (!controller.signal.aborted) error = $i18n.t('ui:health.failed'); });
    }
    return () => controller.abort();
  });

  function downloadReport(result: Report) {
    const link = document.createElement('a');
    link.download = result.setupId + '.json';
    link.href = URL.createObjectURL(new Blob([JSON.stringify(result, null, 2)], {type: 'application/json'}));
    link.click();
    setTimeout(() => URL.revokeObjectURL(link.href), 1000);
  }
  function exportBundle() {
    const link = document.createElement('a');
    link.download = 'warigari-profiles.json';
    link.href = URL.createObjectURL(new Blob([JSON.stringify({ schemaVersion: 1, profileIds: profiles })], { type: 'application/json' }));
    link.click();
    setTimeout(() => URL.revokeObjectURL(link.href), 1000);
  }

  function plan() {
    void run(async () => {
      const keys = names.trim().split(/[\s,]+/).filter(Boolean);
      report = await command<Report>('setup.plan', {
        includePlacements: true, mode, repositoryIds: mode === 'selected' ? selected : undefined,
        profileIds: mode === 'session' ? profiles : undefined,
        continueIndependent: independent && (mode === 'selected' || mode === 'all') || undefined,
        networkLimit: mode !== 'catalog' ? networkLimit : undefined,
        credentialNames: mode !== 'catalog' && keys.length ? keys : undefined
      }, workspace);
      await inspect();
    });
  }
  function advance(id: string, action: 'resume' | 'verify' | 'cancel' | 'apply') {
    void run(async () => {
      if (action === 'apply') {
        if (!report?.review) return;
        try {
          const poll = new AbortController();
          const timer = setInterval(async () => {
            try {
              const state = await command<Saved>('setup.progress', { setupId: id }, undefined, 'execute', poll.signal);
              if (report && !poll.signal.aborted) report = { ...report, ...state };
            } catch { /* A job can hold the store lock. The final read remains authoritative. */ }
          }, 2500);
          try { await applySetup(report.review, job => accepted = job); }
          finally { clearInterval(timer); poll.abort(); }
        } catch (cause) {
          report = undefined;
          await inspect();
          throw cause;
        }
      }
      report = await command<Report>('setup.' + (action === 'apply' ? 'verify' : action), { setupId: id, includePlacements: action === 'cancel' ? undefined : true });
      chosen = report.workspaceId;
      await inspect();
    });
  }
  function reset() { report = undefined; approved = false; accepted = ''; }
</script>

{#snippet stepMark(done: boolean, current = false)}
  {#if done}<CircleCheck size={16} color="var(--success)" aria-label={$i18n.t('ui:batch.done')} />
  {:else if current}<CircleDot size={16} color="var(--accent-edge)" aria-hidden="true" />
  {:else}<Circle size={13} color="var(--control-line)" aria-label={$i18n.t('ui:label.pending')} />{/if}
{/snippet}

<section id="setup" aria-busy={busy}>
  <p>{$i18n.t('ui:setup.intro')}</p>
  <DeviceExclusions {workspace} disabled={busy} changed={() => { policyVersion++; reset(); }} />
  <ol>
    <li>{@render stepMark(!!inspection?.git && inspection.github)}
      <div><a href="#/github">{$i18n.t('ui:setup.auth')}</a>
        {#if inspection}
          <small>Git · {$i18n.t(inspection.git ? 'ui:health.ready' : 'ui:scope.review')}</small>
          <small>GitHub · {$i18n.t(inspection.github ? 'ui:health.ready' : 'ui:scope.review')}</small>
        {/if}
      </div>
    </li>
    <li>{@render stepMark(!!inspection?.catalog)} <a href="#/catalog-sync">{$i18n.t('ui:app.catalogSync')}</a></li>
    {#each stages as stage}
      {#if stage === 'workspace' || (report?.mode ?? mode) !== 'catalog'}
        <li class:active={report?.stage === stage} aria-current={report?.stage === stage ? 'step' : undefined}>
          {@render stepMark(!!report?.completed.includes(stage), report?.stage === stage)}
          {#if stage === 'root' && workspace}<a href={rootLink}>{$i18n.t('ui:setup.root')}</a>
          {:else if stage === 'credentials'}<a href="#/vault">{$i18n.t('ui:setup.credentials')}</a>
          {:else if stage === 'workspace'}<a href="#/workspaces">{$i18n.t('ui:setup.workspace')}</a>
          {:else}{$i18n.t(`ui:setup.${stage}`)}{/if}
        </li>
      {/if}
    {/each}
  </ol>

  <fieldset disabled={busy}>
    <label>{$i18n.t('ui:setup.workspace')}
      <select value={workspace} onchange={event => { reset(); chosen = event.currentTarget.value; }}>
        {#each listing?.workspaces ?? [] as w}<option value={w.id}>{w.name}</option>{/each}
      </select>
    </label>
    {#if current?.root}<code>{current.root}</code>{/if}
    <label>{$i18n.t('ui:setup.mode')}
      <select bind:value={mode} onchange={reset}>
        {#each modes as item}<option value={item}>{$i18n.t(`ui:setup.${item}`)}</option>{/each}
      </select>
    </label>
    {#if mode === 'session'}

      <strong>{$i18n.t('ui:batch.profiles')}</strong>
      <div class="scroll">
        {#each sessions as s}
          <label><input type="checkbox" value={s.profileId} bind:group={profiles} onchange={reset}
            disabled={profiles.length >= 16 && !profiles.includes(s.profileId)} />{s.name}</label>
        {/each}
      </div>
      <button disabled={!profiles.length} onclick={exportBundle}>{$i18n.t('ui:batch.bundle')}</button>
    {:else if mode === 'selected'}
      <div class="scroll">
        {#each projects as p}
          <label><input type="checkbox" value={p.repositoryId} bind:group={selected} onchange={reset} />{p.path}</label>
        {/each}
      </div>
    {/if}
    {#if mode !== 'catalog'}
      <NetworkLimit bind:limit={() => networkLimit, value => {
        if (networkLimit !== value) {
          networkLimit = value;
          reset();
        }
      }} />
      {#if mode === 'all' || mode === 'selected'}
        <label><input type="checkbox" bind:checked={independent} onchange={reset} />{$i18n.t('ui:setup.independent')}</label>
      {/if}
      <label>{$i18n.t('ui:health.names')} <input bind:value={names} oninput={reset} placeholder="API_KEY, TOKEN" /></label>
    {/if}
    <div class="actions">
      <button disabled={!current || (mode === 'session' && !profiles.length) || (mode === 'selected' && !selected.length)} onclick={plan}>{$i18n.t('ui:setup.plan')}</button>
      <button onclick={() => run(inspect)}>{$i18n.t('ui:app.refresh')}</button>
    </div>
  </fieldset>
  {#if mode === 'session' || report?.mode === 'session'}
    {#key JSON.stringify([workspace, profiles, report, policyVersion, sessions])}
      <SessionComparison {busy} {sessions} {profiles} setup={report}
        onreview={mode === 'session' && current ? (id) => { reset(); profiles = [id]; plan(); } : undefined} />
    {/key}
  {/if}
  {#if error}<p role="alert">{error}</p>{/if}
  {#if accepted}<code>{accepted}</code>{/if}
  {#if report}
    {@const result = report}
    {@const recovery = result.placements?.some(row => row.next.kind === 'wait-for-restore' || row.next.kind === 'review-recovery')}
    <h2>{$i18n.t(`ui:setup.${result.stage}`)} · {$i18n.t(`ui:setup.${result.mode}`)}</h2>
    <p>{$i18n.t('ui:setup.saved')} · <code>{result.setupId}</code></p>
    {#if result.networkLimit}<p>{$i18n.t('ui:batch.network')} {result.networkLimit} · {$i18n.t('ui:batch.bytes')} {result.packBytes ?? 0}</p>{/if}
    {#each result.batches ?? [] as batch, i}
      <div class="setup-batch" data-state={batch.state}>
        <strong>{$i18n.t('ui:batch.group')} {i + 1} · {$i18n.t(setupLabels[batch.state])}</strong>
        <span>{$i18n.t('ui:batch.done')} {batch.done}</span>
        <span class:failure={batch.failed > 0}>{$i18n.t('ui:batch.failed')} {batch.failed}</span>
        <span>{$i18n.t('ui:batch.waiting')} {batch.waiting}</span>
        {#if batch.profileId}<code>{batch.profileId}</code>{/if}
        {#if batch.operationId && batch.failed}
          <a href={'#/history?' + new URLSearchParams({operation: batch.operationId})}>{$i18n.t('ui:app.history')} · {batch.operationId}</a>
        {/if}
      </div>
    {/each}
    <button onclick={() => downloadReport(result)}>{$i18n.t('ui:environment.download')}</button>
    {#if result.checks?.length}
      <p>{$i18n.t('ui:setup.verification')} · ✓ {result.checks.filter(c => !c.issues.length).length} / {result.checks.length}</p>
    {/if}
    {#if result.ready}<p role="status">✓ {$i18n.t('ui:health.ready')}</p>{/if}
    <div class="review-items">
      {#each result.items ?? [] as p, index}
        {@const row = result.placements?.[index]}
        {#if row && row.repositoryId === p.repositoryId}
          <RestorePlacementRow {row} profile={result.mode === 'session'}
            href={'#/projects?' + new URLSearchParams({ workspace: result.workspaceId, repository: p.repositoryId })}>
            {#if p.action === 'bind'}<p>{$i18n.t('ui:setup.bind')} · <code>{p.path}</code></p>{/if}
            {#if p.action === 'missing'}<p>{$i18n.t('ui:setup.reconnect')} · {$i18n.t('ui:restore.noLocalMatch')}</p>{/if}
            {#if p.remote && result.mode !== 'session'}<code>{p.remote}</code>{/if}
            {#if issues.get(p.repositoryId)?.length}<p>{issues.get(p.repositoryId)?.join(', ')}</p>{/if}
          </RestorePlacementRow>
        {:else}
          <p><strong>{p.action}</strong> · <a href={'#/projects?' + new URLSearchParams({ workspace: result.workspaceId, repository: p.repositoryId })}>{p.path}</a>
            <code>{p.remote ?? ''} {p.commit ?? ''}</code> {issues.get(p.repositoryId)?.join(', ') ?? ''}</p>
        {/if}
      {/each}
      {#each result.tools ?? [] as t}<p>{t.tool} {t.version ?? ''} · {t.state}</p>{/each}
      {#each result.credentials ?? [] as c}<p>{c.name} · {c.state}</p>{/each}
    </div>
    {#if !result.cancelled}
      {#if result.approval && result.review && !recovery}
        <label><input type="checkbox" bind:checked={approved} disabled={busy} />{$i18n.t('ui:setup.confirm')} · {$i18n.t(`ui:setup.${result.approval}`)}</label>
        <button disabled={busy || !approved} onclick={() => advance(result.setupId, 'apply')}>{$i18n.t('ui:setup.apply')}</button>
      {/if}
      <div class="actions">
        <button disabled={busy} onclick={() => advance(result.setupId, 'verify')}>{$i18n.t('ui:setup.verify')}</button>
        <button disabled={busy} onclick={() => advance(result.setupId, 'cancel')}>{$i18n.t('ui:setup.cancel')}</button>
      </div>
    {/if}
  {/if}
  {#if inspection?.setups.length}
    <h2>{$i18n.t('ui:setup.history')}</h2>
    <div class="scroll saved-setups">
      {#each inspection.setups as saved}
        <p>{listing?.workspaces.find(w => w.id === saved.workspaceId)?.name} · {$i18n.t(`ui:setup.${saved.mode}`)} · {$i18n.t(`ui:setup.${saved.stage}`)}
          <code>{saved.setupId}</code>
          {#each saved.batches ?? [] as batch}
            {#if batch.operationId && batch.failed}
              <a href={'#/history?' + new URLSearchParams({operation: batch.operationId})}>{$i18n.t('ui:batch.failed')} {batch.failed} · {batch.operationId}</a>
            {/if}
          {/each}
          {#if !saved.cancelled}<button disabled={busy} onclick={() => advance(saved.setupId, 'resume')}>{$i18n.t('ui:setup.resume')}</button>{/if}
        </p>
      {/each}
    </div>
  {/if}
  <OfflinePackage />
</section>

<style>
  section { overflow-wrap: anywhere; }
  ol { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 16rem), 1fr)); gap: .8rem 2rem; }
  .active { font-weight: 700; }
  fieldset { display: grid; gap: .9rem; border: none; min-width: 0; padding: 1rem 0; }
  label, .actions { display: flex; align-items: center; flex-wrap: wrap; gap: .7rem; margin-block: .5rem; }
  .setup-batch, .saved-setups p {
    display: flex; flex-wrap: wrap; align-items: center; gap: .4rem 1.25rem;
    border-top: 1px solid var(--line); margin: 0; padding-block: .85rem;
    font-variant-numeric: tabular-nums;
  }
  .saved-setups button { margin-inline-start: auto; }
  .saved-setups code, .setup-batch code { font-size: var(--text-small); color: var(--text-muted); background: none; padding: 0; }
  .failure { color: var(--danger); font-weight: 650; }
  .review-items { margin-block: 1rem; }
  h2 { margin-block: 1.75rem 1rem; }
  .scroll { max-height: 20rem; overflow: auto; }
  input, select { max-width: 100%; }
</style>
