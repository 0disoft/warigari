<script lang="ts">
  import { onMount, type Snippet } from 'svelte';
  import { i18n } from './i18n';
  import { feedback, label, renderFeedback, type Feedback } from './ui-text';
  import { watchChanges } from './changes';
  import { command, commandOutcome } from './api';
  import { useToasts } from './toasts';
  import type { Category, Repository, GitStatus } from './ProjectTree.svelte';

  interface Plan {
    command: `repo.${'clone' | 'fetch' | 'pull' | 'push'}`;
    plan: { id: string };
    targets: { repository: { id: string; directoryName: string }; path: string; createParents?: string[]; error: { message: string } | null }[];
  }
  interface Totals { repositoryCount: number; incomingKnown: number; outgoingKnown: number; unknownCount: number }
  interface Batch {
    id: string;
    state: string;
    items: { entityId: string; status: string; error: { message: string } | null }[];
  }
  let {
    workspaceId, repositories, categories, cloning, paused, busy = $bindable(false),
    statuses = $bindable([]), onclose, actions, refreshPaths, children
  }: {
    workspaceId: string;
    repositories: Repository[];
    categories: Category[];
    cloning: boolean;
    paused: boolean;
    busy?: boolean;
    statuses?: GitStatus[];
    onclose: () => void;
    actions: Snippet;
    refreshPaths: Snippet;
    children: Snippet<[string[], (ids: string[]) => void]>;
  } = $props();
  const toasts = useToasts();

  let selected = $state<string[]>([]);
  const ids = $derived(new Set(repositories.map(repo => repo.id)));
  const selection = $derived(selected.filter(id => ids.has(id)));
  let error = $state<Feedback>('');
  let statusError = $state<Feedback>('');
  let totals = $state<Totals | null>(null);
  let preview = $state<Plan | null>(null);
  let batch = $state<Batch | null>(null);
  let verb = $state('fetch');
  let source = $state('');
  let cloneName = $state('');
  let category = $state('root');
  let transport = $state('https');
  let concurrency = $state<number | undefined>(4);
  let abort = $state<AbortController | null>(null);
  let request = 0;

  const batchLimit = 128;
  const canPreview = $derived(
    selection.length > 0 && selection.length <= batchLimit &&
    concurrency !== undefined && Number.isInteger(concurrency) && concurrency >= 1 && concurrency <= 16
  );

  $effect(() => {
    // Plans belong to the action that opened them.
    void cloning;
    void paused;
    preview = null;
    batch = null;
    error = '';
  });

  async function refresh(silent = false, showCache = false) {
    const current = ++request;
    if (!silent) {
      busy = true;
      preview = null;
    }
    try {
      if (showCache) {
        const cached = await command<{ repositories: GitStatus[]; totals: Totals }>('repo.status', { cached: true }, workspaceId).catch(() => null);
        if (current !== request) return;
        if (cached) {
          statuses = cached.repositories;
          totals = cached.totals;
        }
      }
      const next = await command<{ repositories: GitStatus[]; totals: Totals }>('repo.status', {}, workspaceId);
      if (current === request) {
        statuses = next.repositories;
        totals = next.totals;
        statusError = '';
      }
    } catch (cause) {
      if (current === request) statusError = feedback('ui:git.statusError', cause);
    } finally {
      if (!silent) busy = false;
    }
  }

  function select(ids: string[]) {
    selected = ids;
    preview = null;
  }

  async function prepare(event: SubmitEvent, clone = false) {
    event.preventDefault();
    if (busy || (!clone && !canPreview)) return;
    busy = true;
    error = '';
    preview = null;
    batch = null;
    try {
      const args = clone
        ? {
            github: source,
            categoryId: category === 'root' ? null : category,
            transport,
            ...(cloneName ? { directoryName: cloneName } : {})
          }
        : { repositoryIds: selection, concurrency };
      preview = await command<Plan>(`repo.${clone ? 'clone' : verb}`, args, workspaceId, 'plan');
    } catch (cause) {
      error = feedback('ui:git.planError', cause);
    } finally {
      busy = false;
    }
  }

  function canApply(plan: Plan) {
    return plan.command !== 'repo.clone' || plan.targets.some(target => !target.error);
  }

  async function apply() {
    if (!preview || busy || !canApply(preview)) return;
    busy = true;
    error = '';
    const finish = toasts.start(preview.command);
    const controller = new AbortController();
    abort = controller;
    try {
      const result = await commandOutcome<Batch>('plan.apply', { planId: preview.plan.id }, workspaceId, 'execute', controller.signal);
      finish(result);
      if (result.data?.id) batch = result.data;
      if (!result.ok) error = feedback('ui:status.commandFailed', result.errors.map(item => item.message).join(' '));
    } catch (cause) {
      finish('unconfirmed');
      error = feedback('ui:git.applyError', cause);
    } finally {
      preview = null;
      abort = null;
      busy = false;
    }
  }

  onMount(() => {
    void refresh(false, true);
    return () => abort?.abort();
  });
  onMount(() => watchChanges(() => refresh(true), () => busy));
</script>

{#snippet outcome()}
  {#if error}<p class="error" role="alert">{renderFeedback($i18n, error)}</p>{/if}
  {#if preview}
    <section class="plan-preview git-preview" aria-label={$i18n.t('ui:git.reviewGit')}>
      <h3>{$i18n.t('ui:git.reviewGit')}</h3>
      <ul>
        {#each preview.targets as target}
          <li>
            <span class="root-path">{target.path}</span>
            {#if target.error}
              <p class="error">{$i18n.t('ui:git.itemBlocked', { error_message: target.error.message })}</p>
            {:else if target.createParents?.length}
              <p>{$i18n.t('ui:git.createParents')}</p>
              <ul>
                {#each target.createParents as folder (folder)}<li class="root-path">{folder}</li>{/each}
              </ul>
            {/if}
          </li>
        {/each}
      </ul>
      <p>{$i18n.t('ui:git.reviewHint')}</p>
      <div class="workspace-actions">
        <button class="primary-button" onclick={apply} disabled={busy || !canApply(preview)}>{$i18n.t('ui:git.applyGit')}</button>
        {#if abort}
          <button onclick={() => abort?.abort()}>{$i18n.t('ui:git.cancelGit')}</button>
        {:else}
          <button onclick={() => preview = null} disabled={busy}>{$i18n.t('ui:projects.closePreview')}</button>
        {/if}
      </div>
    </section>
  {/if}
  {#if batch}
    <section class="plan-preview git-preview">
      <h3>{$i18n.t('ui:git.gitResult', { state: label($i18n.t, batch.state) })}</h3>
      <p class="root-path">{batch.id}</p>
      <ul>
        {#each batch.items as item}
          <li>
            <span class="root-path">{repositories.find(repo => repo.id === item.entityId)?.desiredPath ?? item.entityId}</span>
            · {label($i18n.t, item.status)}
            {#if item.error}<p class="error">{item.error.message}</p>{/if}
          </li>
        {/each}
      </ul>
      <p>{$i18n.t('ui:git.resultHint')}</p>
    </section>
  {/if}
{/snippet}

{#if cloning}
  <section class="project-tool-panel" id="project-clone" aria-labelledby="project-clone-title">
    <div class="section-heading">
      <h2 id="project-clone-title" tabindex="-1">{$i18n.t('ui:git.cloneGitHub')}</h2>
      <button onclick={onclose} disabled={busy}>{$i18n.t('ui:projects.closePanel')}</button>
    </div>
    <form class="project-git-form" onsubmit={event => prepare(event, true)}>
      <label class="form-field">
        <span>{$i18n.t('ui:git.githubRepo')}</span>
        <input bind:value={source} oninput={() => preview = null} required disabled={busy} placeholder="owner/repository" />
      </label>
      <label class="form-field">
        <span>{$i18n.t('ui:git.optionalName')}</span>
        <input bind:value={cloneName} oninput={() => preview = null} disabled={busy} />
      </label>
      <label class="form-field">
        <span>{$i18n.t('ui:manage.parent')}</span>
        <select bind:value={category} onchange={() => preview = null} disabled={busy}>
          <option value="root">{$i18n.t('ui:manage.root')}</option>
          {#each categories as item (item.id)}<option value={item.id}>{item.desiredPath}</option>{/each}
        </select>
      </label>
      <label class="form-field">
        <span>{$i18n.t('ui:git.cloneTransport')}</span>
        <select bind:value={transport} onchange={() => preview = null} disabled={busy}>
          <option value="https">HTTPS</option>
          <option value="ssh">{$i18n.t('ui:git.sshAgent')}</option>
        </select>
      </label>
      <button class="primary-button" disabled={busy}>{$i18n.t('ui:git.previewClone')}</button>
    </form>
    {@render outcome()}
  </section>
{/if}

<section id="git-work" aria-label={$i18n.t('ui:app.projects')}>
  <div class="project-action-row">
    <form class="batch-actions" onsubmit={prepare}>
      <strong aria-live="polite">{$i18n.t('ui:projects.selected', { count: selection.length })}</strong>
      {#if selection.length}
        <button type="button" onclick={() => select([])} disabled={busy || paused}>{$i18n.t('ui:projects.clearSelection')}</button>
      {/if}
      <label class="operation-select">
        <span>{$i18n.t('ui:git.selectedOperation')}</span>
        <select class="operation-picker" bind:value={verb} onchange={() => preview = null} disabled={busy || paused}>
          <option value="fetch">{$i18n.t('ui:git.fetch')}</option>
          <option value="pull">{$i18n.t('ui:projects.pull')}</option>
          <option value="push">{$i18n.t('ui:projects.push')}</option>
          <option value="clone">{$i18n.t('ui:projects.cloneSelected')}</option>
        </select>
      </label>
      <button class:primary-button={canPreview} disabled={busy || paused || !canPreview}>{$i18n.t('ui:git.previewSelected')}</button>
    </form>
    <div class="project-actions">
      {#if repositories.length}
        <button onclick={() => refresh()} disabled={busy || paused}>{$i18n.t('ui:git.refreshStatus')}</button>
      {/if}
      {@render actions()}
    </div>
  </div>
  {#if selection.length > batchLimit}
    <p>{$i18n.t('ui:projects.batchLimit', { count: batchLimit })}</p>
  {/if}
  {#if !cloning && !paused}{@render outcome()}{/if}
  {#if statusError}<p class="error" role="alert">{renderFeedback($i18n, statusError)}</p>{/if}
  {@render children(selection, select)}
  <div class="project-meta">
    <div>
      {#if totals?.repositoryCount}
        <p>{$i18n.t('ui:git.statusSummary', {
          length: totals.repositoryCount,
          value: totals.incomingKnown,
          value_3: totals.outgoingKnown,
          length_4: totals.unknownCount
        })}</p>
      {/if}
      <p>{$i18n.t('ui:projects.trackingHint')}</p>
    </div>
    <div class="project-git-settings">
      <label class="operation-select">
        <span>{$i18n.t('ui:git.parallel')}</span>
        <input type="number" min="1" max="16" bind:value={concurrency}
          oninput={() => preview = null} disabled={busy || paused} />
      </label>
      {@render refreshPaths()}
    </div>
  </div>
</section>

<style>
  .project-action-row, .project-actions, .batch-actions, .operation-select, .project-meta, .project-git-settings {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.625rem 1rem;
  }
  .project-action-row { justify-content: space-between; padding-block: 1.375rem; }
  .batch-actions strong { padding-inline-end: 1rem; border-inline-end: 1px solid var(--line); }
  .operation-select { gap: 0.5rem 0.625rem; }
  .operation-select input[type="number"] { width: 4.25rem; min-width: 0; }
  .operation-select select.operation-picker { width: 9.125rem; max-width: 100%; }
  .project-meta {
    justify-content: space-between;
    padding-block: 0.875rem 0;
    color: var(--text-muted);
    font-size: var(--text-secondary);
  }
  .project-meta p { margin: 0; }
  .project-meta p + p { margin-block-start: 0.1875rem; }
  .project-git-form { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 0.875rem; margin-block-start: 1rem; }
  .project-git-form label { display: grid; gap: 0.375rem; }
  .project-git-form button { justify-self: start; }
  .git-preview { margin-block: 0.75rem 1.25rem; }
  @media (max-width: 45rem) {
    .batch-actions strong { padding: 0; border: 0; }
    .project-git-form { grid-template-columns: minmax(0, 1fr); }
  }
</style>
