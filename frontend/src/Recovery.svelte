<script lang="ts">
  import { onMount, tick } from 'svelte';
  import Check from '@lucide/svelte/icons/check';
  import Folder from '@lucide/svelte/icons/folder';
  import GitBranch from '@lucide/svelte/icons/git-branch';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import Pagination from './Pagination.svelte';
  import MetadataBackups from './MetadataBackups.svelte';
  import { command, commandOutcome } from './api';
  import { latestRead, watchChanges } from './changes';
  import { i18n } from './i18n';
  import { feedback, label, renderFeedback, type Feedback } from './ui-text';
  import { useToasts } from './toasts';

  interface Problem { message: string }
  interface Receipt {
    operationId: string; workspaceId: string; entityId: string;
    originalRelativePath: string; restoredRelativePath?: string | null; state: string;
  }
  interface FileRow {
    operation: { id: string; state: string; startedAt: string; finishedAt: string | null; errors: Problem[] };
    command: string; completedSteps: number; totalSteps: number; quarantine: Receipt[];
  }
  interface GitBatch {
    id: string; state: string; startedAt: string; finishedAt: string | null; cancelRequested: boolean;
    plan: { command: string; plan: { workspaceId: string }; targets?: { repository: { id: string }; path: string }[] };
    items: { entityId: string; status: string; error: Problem | null }[];
  }
  interface History {
    operations: FileRow[]; gitOperations?: GitBatch[]; recoveryIssue?: Problem;
  }
  interface RestorePlan { plan: { id: string; state: string; conflicts: Problem[] } }
  interface RetryPlan { plan: { id: string }; targets: { path: string; error: Problem | null }[] }
  type Review =
    | { kind: 'restore'; key: string; workspaceId: string; destination: string; data: RestorePlan }
    | { kind: 'retry'; key: string; workspaceId: string; repositoryIds: string[]; data: RetryPlan };

  let { active = false, requestedOperation = null, showBackups = false }: {
    active?: boolean;
    requestedOperation?: string | null;
    showBackups?: boolean;
  } = $props();
  let recoveryPanel: HTMLDivElement;
  let focusedOperation: string | null = null;
  const toasts = useToasts();
  let history = $state<History | null>(null);
  let selected = $state<Record<string, string[]>>({});
  let destinations = $state<Record<string, string>>({});
  let review = $state<Review | null>(null);
  let busy = $state(false);
  let error = $state<Feedback>('');
  const finishedPageSize = 20;
  let finishedPage = $state(1);
  let query = $state('');
  let from = $state('');
  let through = $state('');
  const invalidDates = $derived(!!(from && through && through < from));
  const hasFilters = $derived(!!(query.trim() || from || through));
  const timeFormat = $derived(new Intl.DateTimeFormat($i18n.locale, { dateStyle: 'medium', timeStyle: 'short' }));

  const files = $derived(history?.operations ?? []);
  const batches = $derived(history?.gitOperations ?? []);
  const unresolvedFiles = $derived(files.filter(row => !fileEnded(row)));
  const quarantined = $derived(files.flatMap(row => row.quarantine).filter(receipt => receipt.state === 'quarantined'));
  const unresolvedBatches = $derived(batches.filter(batch => batch.state !== 'succeeded'));
  const finished = $derived([
    ...files.filter(fileEnded).map(row => ({ kind: 'file' as const, row, id: row.operation.id, time: row.operation.finishedAt ?? row.operation.startedAt })),
    ...batches.filter(batch => batch.state === 'succeeded').map(row => ({ kind: 'git' as const, row, id: row.id, time: row.finishedAt ?? row.startedAt }))
  ].sort((left, right) => (Date.parse(right.time) || 0) - (Date.parse(left.time) || 0)));
  const filteredFinished = $derived.by(() => {
    if (invalidDates) return [];
    const search = query.trim().toLocaleLowerCase();
    const first = from ? new Date(from + 'T00:00:00').getTime() : -Infinity;
    const last = through ? new Date(through + 'T00:00:00') : null;
    if (last) last.setDate(last.getDate() + 1);
    return finished.filter(item => {
      const at = Date.parse(item.time);
      if ((from || through) && (!Number.isFinite(at) || at < first || (last && at >= last.getTime()))) return false;
      const command = item.kind === 'git' ? item.row.plan.command : item.row.command;
      const state = item.kind === 'git' ? item.row.state : item.row.operation.state;
      const paths = item.kind === 'git'
        ? (item.row.plan.targets ?? []).map(target => target.path)
        : item.row.quarantine.flatMap(receipt => [receipt.originalRelativePath, receipt.restoredRelativePath || '']);
      return !search || [item.id, command, state, label($i18n.t, command), label($i18n.t, state), ...paths]
        .some(value => value.toLocaleLowerCase().includes(search));
    });
  });
  const finishedPageCount = $derived(Math.max(1, Math.ceil(filteredFinished.length / finishedPageSize)));
  const shownFinished = $derived(filteredFinished.slice((finishedPage - 1) * finishedPageSize, finishedPage * finishedPageSize));

  function clearFilters() {
    query = '';
    from = '';
    through = '';
    finishedPage = 1;
  }

  $effect(() => {
    if (finishedPage > finishedPageCount) finishedPage = finishedPageCount;
  });

  $effect(() => {
    const requested = requestedOperation;
    if (!requested) {
      focusedOperation = null;
      return;
    }
    if (!history || focusedOperation === requested) return;
    const index = finished.findIndex(row => row.id === requested);
    if (index === -1 && !unresolvedFiles.some(row => row.operation.id === requested) &&
      !unresolvedBatches.some(batch => batch.id === requested)) return;
    focusedOperation = requested;
    if (index >= 0) {
      clearFilters();
      finishedPage = Math.floor(index / finishedPageSize) + 1;
    }
    void tick().then(() => {
      if (requested === requestedOperation) recoveryPanel.querySelector<HTMLElement>('[data-operation="' + CSS.escape(requested) + '"]')?.focus();
    });
  });

  function fileEnded(row: FileRow) {
    return row.operation.state === 'succeeded' || row.operation.state === 'cancelled';
  }

  function gitCanStop(batch: GitBatch) {
    return batch.state === 'running' || batch.state === 'interrupted';
  }

  function gitCanRetry(batch: GitBatch) {
    return !gitCanStop(batch) && batch.state !== 'succeeded' && batch.items.some(item => item.status !== 'succeeded');
  }

  function receiptKey(receipt: Receipt) {
    return `${receipt.operationId}:${receipt.entityId}`;
  }

  function clearReview(key: string) {
    if (review?.key === key) review = null;
  }

  const historyRead = latestRead(() => command<History>('operation.list'), next => {
    const nextBatches = next.gitOperations ?? [];
    const eligible = nextBatches.filter(gitCanRetry);
    selected = Object.fromEntries(eligible.map(batch => [
      batch.id, (selected[batch.id] ?? []).filter(id => batch.items.some(item => item.entityId === id && item.status !== 'succeeded'))
    ]));
    if (review?.kind === 'retry') {
      const planned = review;
      if (!planned.repositoryIds.every(id => selected[planned.key]?.includes(id))) review = null;
    } else if (review?.kind === 'restore') {
      const key = review.key;
      if (!next.operations.some(row => row.quarantine.some(receipt => receiptKey(receipt) === key && receipt.state === 'quarantined'))) review = null;
    }
    history = next;
  });

  async function perform(key: Parameters<typeof feedback>[0], task: () => Promise<void>) {
    if (busy) return;
    busy = true;
    error = '';
    try { await task(); }
    catch (cause) { error = feedback(key, cause); }
    finally { busy = false; }
  }

  function refresh() {
    return perform('ui:operations.historyError', historyRead.refresh);
  }

  function operate(id: string, action: 'resume' | 'cancel', failure: 'ui:operations.continueError' | 'ui:operations.stopError' | 'ui:gitHistory.stopError') {
    return perform(failure, async () => {
      await command(`operation.${action}`, { operationId: id });
      await historyRead.refresh();
    });
  }

  function prepareRestore(receipt: Receipt) {
    return perform('ui:operations.previewError', async () => {
      review = null;
      const key = receiptKey(receipt);
      const destination = destinations[key];
      const args = { operationId: receipt.operationId, entityId: receipt.entityId, ...(destination ? { destination } : {}) };
      const data = await command<RestorePlan>('trash.restore', args, receipt.workspaceId, 'plan');
      review = { kind: 'restore', key, workspaceId: receipt.workspaceId, destination: destination || receipt.originalRelativePath, data };
    });
  }

  function prepareRetry(batch: GitBatch) {
    const repositoryIds = selected[batch.id];
    if (!repositoryIds?.length) return;
    return perform('ui:gitHistory.retryError', async () => {
      review = null;
      const data = await command<RetryPlan>('operation.retry', { operationId: batch.id, repositoryIds }, undefined, 'plan');
      review = { kind: 'retry', key: batch.id, workspaceId: batch.plan.plan.workspaceId, repositoryIds: [...repositoryIds], data };
    });
  }

  function applyReview() {
    if (!review || (review.kind === 'restore' && review.data.plan.state === 'blocked')) return;
    const planned = review;
    return perform(planned.kind === 'restore' ? 'ui:operations.restoreError' : 'ui:gitHistory.applyError', async () => {
      review = null;
      const finish = toasts.start(planned.kind === 'restore' ? 'trash.restore' : 'operation.retry');
      const result = await commandOutcome('plan.apply', { planId: planned.data.plan.id }, planned.workspaceId)
        .catch(cause => {
          finish('unconfirmed');
          throw cause;
        });
      finish(result);
      if (!result.ok) error = feedback('ui:status.commandFailed', result.errors.map(problem => problem.message).join(' '));
      await historyRead.refresh();
    });
  }

  onMount(() => {
    void refresh();
    return watchChanges(() => historyRead.refresh().catch(cause => {
      if (!busy) error = feedback('ui:operations.historyError', cause);
    }), () => busy);
  });
</script>

{#snippet status(state: string)}
  <span class="recovery-status" class:success={state === 'succeeded'} class:danger={state === 'failed' || state === 'interrupted'} class:warning={state === 'quarantined' || state === 'partially-succeeded'}>
    {#if state === 'succeeded'}<Check size={15} aria-hidden="true" />{/if}
    {label($i18n.t, state)}
  </span>
{/snippet}

{#snippet fileDescription(row: FileRow, showStatus: boolean)}
  <div class="recovery-summary">
    <Folder size={24} aria-hidden="true" />
    <div class="recovery-content">
      <div class="recovery-name">
        <h3>{label($i18n.t, row.command)}</h3>
        {#if showStatus}{@render status(row.operation.state)}{/if}
      </div>
      <div class="recovery-meta">
        <span>{$i18n.t('ui:operations.progress', { completedSteps: row.completedSteps, totalSteps: row.totalSteps })}</span>
        <small class="root-path">{row.operation.id}</small>
      </div>
      {#each row.operation.errors as problem}<p class="error">{problem.message}</p>{/each}
      {#each row.quarantine.filter(receipt => receipt.state === 'restored') as receipt (receiptKey(receipt))}
        <p>{$i18n.t('ui:operations.restored', { path: receipt.restoredRelativePath || receipt.originalRelativePath })}</p>
      {/each}
    </div>
  </div>
{/snippet}

{#snippet gitDescription(batch: GitBatch, allowSelection: boolean)}
  {@const paths = new Map(batch.plan.targets?.map(target => [target.repository.id, target.path]))}
  <div class="recovery-summary">
    <GitBranch size={24} aria-hidden="true" />
    <div class="recovery-content">
      <div class="recovery-name">
        <h3>{label($i18n.t, batch.plan.command)}</h3>
        {#if batch.state === 'succeeded' && batch.items.length === 1}
          <span>{paths.get(batch.items[0].entityId) || batch.items[0].entityId}</span>
        {:else if batch.state !== 'succeeded' && (batch.items.length !== 1 || batch.items[0].status !== batch.state)}
          {@render status(batch.state)}
        {/if}
      </div>
      {#if batch.state !== 'succeeded' || batch.items.length > 1}
        <ul class="recovery-items">
          {#each batch.items as item (item.entityId)}
            <li>
              {#if allowSelection && item.status !== 'succeeded'}
                <label class="recovery-choice">
                  <input type="checkbox" value={item.entityId} bind:group={selected[batch.id]} onchange={() => clearReview(batch.id)} disabled={busy} />
                  <span>{paths.get(item.entityId) || item.entityId}</span>
                  {@render status(item.status)}
                </label>
              {:else}
                <div class="recovery-name">
                  <span>{paths.get(item.entityId) || item.entityId}</span>
                  {#if batch.state !== 'succeeded'}{@render status(item.status)}{/if}
                </div>
              {/if}
              {#if item.error}<p class="error">{item.error.message}</p>{/if}
            </li>
          {/each}
        </ul>
      {/if}
      <small class="root-path">{batch.id}</small>
    </div>
  </div>
{/snippet}

<div class="recovery-page workspace-section" bind:this={recoveryPanel}>
  <section aria-labelledby="recovery-attention-title">
    <div class="section-heading">
      <h2 id="recovery-attention-title">{$i18n.t('ui:operations.attention')}</h2>
      <div class="workspace-actions">
        <a href="#/history?backups">{$i18n.t('ui:operations.metadataBackups')}</a>
        <button onclick={() => refresh()} disabled={busy}><RefreshCw size={17} aria-hidden="true" />{$i18n.t('ui:operations.refresh')}</button>
      </div>
    </div>
    {#if error}<p class="error" role="alert">{renderFeedback($i18n, error)}</p>{/if}
    {#if history?.recoveryIssue}<p class="error" role="alert">{history.recoveryIssue.message}</p>{/if}
    {#if unresolvedFiles.length || quarantined.length || unresolvedBatches.length}
      <p class="section-copy">{$i18n.t('ui:operations.attentionHint')}</p>
      <ul class="recovery-list">
        {#each unresolvedFiles as row (row.operation.id)}
          <li class="recovery-entry" data-operation={row.operation.id} tabindex="-1">
            <div class="recovery-row">
              {@render fileDescription(row, true)}
              <div class="recovery-actions file-actions">
                <p>{$i18n.t('ui:operations.recoveryHint')}</p>
                {#if row.operation.state !== 'running'}
                  <button class="primary-button" onclick={() => operate(row.operation.id, 'resume', 'ui:operations.continueError')} disabled={busy}>{$i18n.t('ui:operations.resume')}</button>
                {/if}
                <button onclick={() => operate(row.operation.id, 'cancel', 'ui:operations.stopError')} disabled={busy}>{$i18n.t('ui:operations.stop')}</button>
              </div>
            </div>
          </li>
        {/each}
        {#each quarantined as receipt (receiptKey(receipt))}
          {@const key = receiptKey(receipt)}
          <li class="recovery-entry">
            <div class="recovery-row">
              <div class="recovery-summary">
                <Folder size={24} aria-hidden="true" />
                <div class="recovery-content">
                  <div class="recovery-name"><h3>{receipt.originalRelativePath}</h3>{@render status(receipt.state)}</div>
                  <p>{$i18n.t('ui:operations.recoverable')}</p>
                </div>
              </div>
              <form class="recovery-actions restore-actions" onsubmit={event => { event.preventDefault(); void prepareRestore(receipt); }}>
                <div class="form-field">
                  <label for={`restore-${key}`}>{$i18n.t('ui:operations.newDestination')}</label>
                  <input id={`restore-${key}`} bind:value={destinations[key]} oninput={() => clearReview(key)} disabled={busy} placeholder={$i18n.t('ui:operations.originalDestination')} />
                </div>
                <button type="submit" disabled={busy}>{$i18n.t('ui:operations.previewRestore')}</button>
              </form>
            </div>
            {#if review?.kind === 'restore' && review.key === key}
              <div class="plan-preview" aria-live="polite">
                <h3>{$i18n.t('ui:operations.reviewRestore')}</h3>
                <p class="root-path">{review.destination}</p>
                {#if review.data.plan.state === 'blocked'}
                  {#each review.data.plan.conflicts as conflict}<p class="error">{conflict.message}</p>{/each}
                  <p>{$i18n.t('ui:operations.blocked')}</p>
                {:else}
                  <p>{$i18n.t('ui:operations.restoreHint')}</p>
                  <button class="primary-button" onclick={applyReview} disabled={busy}>{$i18n.t('ui:operations.applyRestore')}</button>
                {/if}
              </div>
            {/if}
          </li>
        {/each}
        {#each unresolvedBatches as batch (batch.id)}
          {@const stopping = batch.state === 'running' && batch.cancelRequested}
          <li class="recovery-entry" data-operation={batch.id} tabindex="-1">
            <div class="recovery-row">
              {@render gitDescription(batch, gitCanRetry(batch))}
              <div class="recovery-actions">
                {#if gitCanStop(batch)}
                  <p>{$i18n.t('ui:gitHistory.recoveryHint')}</p>
                  <button onclick={() => operate(batch.id, 'cancel', 'ui:gitHistory.stopError')} disabled={busy || stopping}>{stopping ? $i18n.t('ui:gitHistory.stopRequested') : $i18n.t('ui:gitHistory.stop')}</button>
                {:else if gitCanRetry(batch)}
                  {@const retryable = batch.items.filter(item => item.status !== 'succeeded').map(item => item.entityId)}
                  {#if retryable.length > 1 && (selected[batch.id]?.length ?? 0) < retryable.length}
                    <button type="button" onclick={() => { selected = { ...selected, [batch.id]: retryable }; }} disabled={busy}>
                      {$i18n.t('ui:gitHistory.selectAllFailed')}
                    </button>
                  {/if}
                  <button onclick={() => prepareRetry(batch)} disabled={busy || !selected[batch.id]?.length}>{$i18n.t('ui:gitHistory.previewRetry')}</button>
                {/if}
              </div>
            </div>
            {#if review?.kind === 'retry' && review.key === batch.id}
              <div class="plan-preview" aria-live="polite">
                <h3>{$i18n.t('ui:gitHistory.reviewRetry')}</h3>
                {#each review.data.targets as target}
                  <p class="root-path">{target.path}</p>
                  {#if target.error}<p class="error">{target.error.message}</p>{/if}
                {/each}
                <p>{$i18n.t('ui:gitHistory.retryHint')}</p>
                <button class="primary-button" onclick={applyReview} disabled={busy}>{$i18n.t('ui:gitHistory.applyRetry')}</button>
              </div>
            {/if}
          </li>
        {/each}
      </ul>
    {:else if history && !history.recoveryIssue}
      <p class="section-copy">{$i18n.t('ui:operations.attentionEmpty')}</p>
    {:else if busy}
      <p class="section-copy" role="status">{$i18n.t('ui:app.checking')}</p>
    {/if}
  </section>

  <section class="recovery-finished" aria-labelledby="recovery-finished-title">
    <div class="section-heading">
      <h2 id="recovery-finished-title">{$i18n.t('ui:operations.finished')}</h2>
      <Pagination page={finishedPage} pageCount={finishedPageCount} label={$i18n.t('ui:operations.finishedPages')}
        onpage={page => finishedPage = page} />
    </div>
    {#if finished.length}
      <div class="history-filters" role="search" aria-label={$i18n.t('ui:operations.searchHistory')}>
        <label class="form-field">
          <span>{$i18n.t('ui:operations.searchHistory')}</span>
          <input type="search" bind:value={query} oninput={() => finishedPage = 1} />
        </label>
        <label class="form-field">
          <span>{$i18n.t('ui:operations.startDate')}</span>
          <input type="date" bind:value={from} onchange={() => finishedPage = 1} />
        </label>
        <label class="form-field">
          <span>{$i18n.t('ui:operations.endDate')}</span>
          <input type="date" bind:value={through} onchange={() => finishedPage = 1} />
        </label>
        {#if hasFilters}<button onclick={clearFilters}>{$i18n.t('ui:sync.clearPlacementFilters')}</button>{/if}
      </div>
      {#if invalidDates}
        <p class="error" role="alert">{$i18n.t('ui:operations.invalidDates')}</p>
      {:else if !filteredFinished.length}
        <p role="status">{$i18n.t('ui:operations.noHistoryMatches')}</p>
      {/if}
      <ul class="recovery-list">
        {#each shownFinished as item (item.id)}
          <li class="recovery-entry" data-operation={item.id} tabindex="-1">
            <time datetime={item.time}>{timeFormat.format(new Date(item.time))}</time>
            <div class="recovery-row">
              {#if item.kind === 'file'}
                {@render fileDescription(item.row, false)}
                <div class="recovery-actions">
                  {@render status(item.row.operation.state)}
                  {#if item.row.operation.state === 'cancelled'}
                    <button onclick={() => operate(item.id, 'resume', 'ui:operations.continueError')} disabled={busy}>{$i18n.t('ui:operations.resume')}</button>
                  {/if}
                </div>
              {:else}
                {@render gitDescription(item.row, false)}
                <div class="recovery-actions">{@render status(item.row.state)}</div>
              {/if}
            </div>
          </li>
        {/each}
      </ul>
      {#if finishedPageCount > 1}
        <div class="section-heading">
          <Pagination page={finishedPage} pageCount={finishedPageCount} label={$i18n.t('ui:operations.finishedPages')}
            onpage={page => finishedPage = page} />
        </div>
      {/if}
    {:else if history && !history.recoveryIssue}
      <p class="section-copy">{$i18n.t('ui:operations.finishedEmpty')}</p>
    {/if}
  </section>
  {#if active}<MetadataBackups focused={showBackups} />{/if}
</div>

<style>
  .history-filters { display: flex; flex-wrap: wrap; align-items: end; gap: .7rem; margin-block: .9rem; }
  .recovery-entry > time { display: block; margin-block: 0 .45rem; color: var(--text-muted); }
  .recovery-page { padding-block-start: 0.375rem; }
  h2 { font-size: 1.5rem; }
  h3 { font-size: 1.125rem; }
  .recovery-list, .recovery-items { list-style: none; padding: 0; }
  .recovery-list { margin: 1.375rem 0 0; border-block-end: 1px solid var(--line); }
  .recovery-entry { border-block-start: 1px solid var(--line); padding-block: 1.125rem; }
  .recovery-row { display: grid; grid-template-columns: minmax(0, 43fr) minmax(0, 57fr); align-items: center; gap: 1rem; }
  .recovery-summary { display: grid; grid-template-columns: auto minmax(0, 1fr); align-items: start; gap: 0.875rem; }
  .recovery-summary > :global(svg) { margin-top: 0.125rem; }
  .recovery-name, .recovery-actions, .recovery-choice { display: flex; flex-wrap: wrap; align-items: center; gap: 0.5rem 0.75rem; }
  .recovery-content { overflow-wrap: anywhere; min-width: 0; }
  .recovery-meta { display: flex; flex-wrap: wrap; align-items: baseline; gap: 0.25rem 0.75rem; margin-block-start: 0.375rem; color: var(--text-muted); }
  .recovery-content p { margin: 0.375rem 0 0; }
  .recovery-content p:not(.error), .recovery-content .root-path, .recovery-actions p { color: var(--text-muted); }
  .recovery-actions { justify-content: flex-end; }
  .recovery-actions p { flex: 1 1 9rem; margin: 0; }
  .restore-actions { align-items: end; }
  .restore-actions .form-field { flex: 1 1 12rem; }
  .recovery-actions button { min-height: 2.75rem; }
  .recovery-status {
    display: inline-flex; align-items: center; gap: 0.375rem;
    border-radius: 0.375rem; padding: 0.1875rem 0.5rem;
    background: var(--subtle); color: var(--text-muted); font-size: var(--text-secondary); font-weight: 650;
  }
  .recovery-status.success { color: var(--success); background: var(--success-bg); }
  .recovery-status.warning { color: var(--warning); background: var(--warning-bg); }
  .recovery-status.danger { color: var(--danger); background: var(--subtle); }
  .recovery-items { display: grid; gap: 0.625rem; margin: 0.5rem 0 0; }
  .recovery-choice { justify-content: start; cursor: pointer; }
  .recovery-choice input { margin: 0; }
  .recovery-entry .plan-preview { margin-inline-start: 2.375rem; }
  .recovery-finished { margin-block-start: 2.25rem; }
  .recovery-finished .recovery-entry { padding-block: 0.875rem; }

  @media (max-width: 62.5rem) {
    .recovery-row { grid-template-columns: minmax(0, 1fr); }
    .recovery-actions { justify-content: start; padding-inline-start: 2.375rem; }
    .file-actions p { flex-basis: 100%; }
    .recovery-finished .recovery-row { grid-template-columns: minmax(0, 1fr) auto; }
    .recovery-finished .recovery-actions { max-inline-size: 11rem; padding-inline-start: 0; justify-content: flex-end; }
  }

  @media (max-width: 30rem) {
    .recovery-actions { padding-inline-start: 0; }
    .restore-actions .form-field { flex-basis: 100%; }
    .recovery-entry .plan-preview { margin-inline-start: 0; }
  }
</style>
