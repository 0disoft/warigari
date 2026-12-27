<script lang="ts">
  import { onMount, tick, untrack } from 'svelte';
  import Check from '@lucide/svelte/icons/check';
  import Folder from '@lucide/svelte/icons/folder';
  import GitBranch from '@lucide/svelte/icons/git-branch';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import Pagination from './Pagination.svelte';
  import MetadataBackups from './MetadataBackups.svelte';
  import { command, commandOutcome, readOperationHistory } from './api';
  import { latestRead, watchChanges } from './changes';
  import { i18n } from './i18n';
  import { feedback, label, matchingLabels, renderFeedback, type Feedback } from './ui-text';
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
  interface SyncHistoryRow {
    kind: 'sync'; id: string; time: string; command: string; state: string; error?: Problem; actions: string[];
  }
  type Finished = SyncHistoryRow |
    { kind: 'file'; id: string; time: string; row: FileRow; actions: string[] } |
    { kind: 'git'; id: string; time: string; row: GitBatch; actions: string[] };
  interface History {
    operations: FileRow[]; gitOperations: GitBatch[]; syncAttention: SyncHistoryRow[];
    actions: Record<string, string[]>;
    finished: Finished[]; count: number; page: number; pageCount: number;
    previous?: string; next?: string; recoveryIssue?: Problem;
  }
  interface RestorePlan { plan: { id: string; state: string; conflicts: Problem[] } }
  interface RetryPlan { plan: { id: string }; targets: { path: string; error: Problem | null }[] }
  type Review =
    | { kind: 'restore' | 'purge'; key: string; workspaceId: string; destination: string; data: RestorePlan }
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
  type CopyState = 'recoverable' | 'missing' | 'unknown' | 'restored' | 'purged';
  let checked = $state<{ key: string; status: CopyState } | null>(null);
  let acknowledged = $state(false);
  let review = $state<Review | null>(null);
  let busy = $state(false);
  let error = $state<Feedback>('');
  let cursor = '';
  let focus = '';
  let filtering: ReturnType<typeof setTimeout>;
  const finishedPage = $derived(history?.page ?? 1);
  const finishedPageCount = $derived(history?.pageCount ?? 1);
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
  const shownFinished = $derived(history?.finished ?? []);

  function readHistory() {
    const params = new URLSearchParams();
    if (cursor) params.set('cursor', cursor);
    if (focus) params.set('focus', focus);
    const search = query.trim().toLocaleLowerCase();
    if (search) {
      params.set('search', search);
      for (const value of matchingLabels($i18n.t, search)) params.append('alias', value);
    }
    if (!invalidDates) {
      if (from) params.set('from', new Date(from + 'T00:00:00').toISOString());
      if (through) {
        const limit = new Date(through + 'T00:00:00');
        limit.setDate(limit.getDate() + 1);
        params.set('until', limit.toISOString());
      }
    }
    return readOperationHistory<History>(params);
  }

  function changePage(page: number) {
    cursor = (page > finishedPage ? history?.next : history?.previous) ?? '';
    focus = '';
    void refreshHistory();
  }

  function refreshHistory() {
    return historyRead.refresh().catch(cause => { error = feedback('ui:operations.historyError', cause); });
  }

  function filterHistory() {
    cursor = '';
    focus = '';
    historyRead.invalidate();
    clearTimeout(filtering);
    if (!invalidDates) filtering = setTimeout(() => void refreshHistory(), 150);
  }

  function clearFilters() {
    query = '';
    from = '';
    through = '';
    filterHistory();
  }

  $effect(() => {
    const requested = requestedOperation;
    if (!requested) {
      focusedOperation = null;
      return;
    }
    if (focusedOperation === requested) return;
    focusedOperation = requested;
    query = '';
    from = '';
    through = '';
    cursor = '';
    focus = requested;
    clearTimeout(filtering);
    void refreshHistory().then(() => tick()).then(() => {
      if (requested === requestedOperation) recoveryPanel.querySelector<HTMLElement>('[data-operation="' + CSS.escape(requested) + '"]')?.focus();
    });
  });

  function fileEnded(row: FileRow) {
    return row.operation.state === 'succeeded' || row.operation.state === 'cancelled';
  }

  function can(id: string, action: string) {
    return history?.actions[id]?.includes(action) === true;
  }

  function gitCanRetry(batch: GitBatch) {
    return can(batch.id, 'operation.retry');
  }

  function receiptKey(receipt: Receipt) {
    return `${receipt.operationId}:${receipt.entityId}`;
  }

  function clearReview(key: string) {
    if (review?.key === key) review = null;
  }

  const historyRead = latestRead(readHistory, next => {
    const nextBatches = next.gitOperations ?? [];
    const eligible = nextBatches.filter(batch => next.actions[batch.id]?.includes('operation.retry'));
    selected = Object.fromEntries(eligible.map(batch => [
      batch.id, (selected[batch.id] ?? []).filter(id => batch.items.some(item => item.entityId === id && item.status !== 'succeeded'))
    ]));
    if (review?.kind === 'retry') {
      const planned = review;
      if (!planned.repositoryIds.every(id => selected[planned.key]?.includes(id))) review = null;
    } else if (review) {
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

  function inspectCopy(receipt: Receipt) {
    return perform('ui:operations.previewError', async () => {
      review = null;
      checked = null;
      acknowledged = false;
      const { receipts } = await command<{ receipts: { operationId: string; entityId: string; status: CopyState }[] }>('trash.inspect', {}, receipt.workspaceId);
      const item = receipts.find(row => row.operationId === receipt.operationId && row.entityId === receipt.entityId);
      checked = { key: receiptKey(receipt), status: item?.status ?? 'unknown' };
    });
  }

  function preparePurge(receipt: Receipt) {
    const key = receiptKey(receipt);
    if (!acknowledged || checked?.key !== key || checked.status !== 'recoverable') return;
    return perform('ui:operations.previewError', async () => {
      review = null;
      const args = { operationId: receipt.operationId, entityId: receipt.entityId, acknowledgeRisk: true };
      const data = await command<RestorePlan>('trash.purge', args, receipt.workspaceId, 'plan');
      review = { kind: 'purge', key, workspaceId: receipt.workspaceId, destination: receipt.originalRelativePath, data };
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
    if (!review || (review.kind !== 'retry' && review.data.plan.state !== 'ready')) return;
    const planned = review;
    return perform(planned.kind === 'purge' ? 'ui:operations.purgeError' : planned.kind === 'restore' ? 'ui:operations.restoreError' : 'ui:gitHistory.applyError', async () => {
      review = null;
      checked = null;
      const finish = toasts.start(planned.kind === 'purge' ? 'trash.purge' : planned.kind === 'restore' ? 'trash.restore' : 'operation.retry');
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

  $effect(() => {
    if (active && !requestedOperation) untrack(() => { void refreshHistory(); });
  });

  onMount(() => {
    const stop = watchChanges(() => {
      if (active) return refreshHistory();
    }, () => busy, undefined, ['state', 'files', 'git', 'sync']);
    return () => {
      stop();
      clearTimeout(filtering);
      historyRead.invalidate();
    };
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

{#snippet syncDescription(transfer: SyncHistoryRow)}
  <div class="recovery-content">
    <div class="recovery-name"><h3>{label($i18n.t, transfer.command)}</h3>{@render status(transfer.state)}</div>
    <small class="root-path">{transfer.id}</small>
    {#if transfer.error}<p class="error">{transfer.error.message}</p>{/if}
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
    {#if unresolvedFiles.length || quarantined.length || unresolvedBatches.length || history?.syncAttention.length}
      <p class="section-copy">{$i18n.t('ui:operations.attentionHint')}</p>
      <ul class="recovery-list">
        {#each unresolvedFiles as row (row.operation.id)}
          <li class="recovery-entry" data-operation={row.operation.id} tabindex="-1">
            <div class="recovery-row">
              {@render fileDescription(row, true)}
              <div class="recovery-actions file-actions">
                <p>{$i18n.t('ui:operations.recoveryHint')}</p>
                {#if can(row.operation.id, 'operation.resume')}
                  <button class="primary-button" onclick={() => operate(row.operation.id, 'resume', 'ui:operations.continueError')} disabled={busy}>{$i18n.t('ui:operations.resume')}</button>
                {/if}
                {#if can(row.operation.id, 'operation.cancel')}
                  <button onclick={() => operate(row.operation.id, 'cancel', 'ui:operations.stopError')} disabled={busy}>{$i18n.t('ui:operations.stop')}</button>
                {/if}
              </div>
            </div>
          </li>
        {/each}
        {#each quarantined as receipt (receiptKey(receipt))}
          {@const key = receiptKey(receipt)}
          {@const state = checked?.key === key ? checked.status : null}
          <li class="recovery-entry">
            <div class="recovery-row">
              <div class="recovery-summary">
                <Folder size={24} aria-hidden="true" />
                <div class="recovery-content">
                  <div class="recovery-name"><h3>{receipt.originalRelativePath}</h3>{@render status(receipt.state)}</div>
                  <small class="root-path">{receipt.operationId}</small>
                  <p aria-live="polite">{state === 'recoverable' ? $i18n.t('ui:operations.recoverable')
                    : state === 'missing' ? $i18n.t('ui:operations.missingCopy')
                    : state === 'purged' ? $i18n.t('ui:operations.purgedCopy')
                    : state === 'restored' ? $i18n.t('ui:operations.restored', { path: receipt.originalRelativePath })
                    : state ? $i18n.t('ui:operations.unknownCopy') : $i18n.t('ui:operations.uncheckedCopy')}</p>
                </div>
              </div>
              <form class="recovery-actions restore-actions" onsubmit={event => { event.preventDefault(); void prepareRestore(receipt); }}>
                <div class="form-field">
                  <label for={`restore-${key}`}>{$i18n.t('ui:operations.newDestination')}</label>
                  <input id={`restore-${key}`} bind:value={destinations[key]} oninput={() => clearReview(key)} disabled={busy} placeholder={$i18n.t('ui:operations.originalDestination')} />
                </div>
                <button type="button" disabled={busy} onclick={() => inspectCopy(receipt)}>{$i18n.t('ui:operations.inspectCopy')}</button>
                <button type="submit" disabled={busy || !!state && state !== 'recoverable'}>{$i18n.t('ui:operations.previewRestore')}</button>
              </form>
            </div>
            {#if state === 'recoverable' && (!review || review.kind === 'purge' && review.key === key)}
              <div class="plan-preview" aria-live="polite">
                <label><input type="checkbox" disabled={busy} bind:checked={acknowledged} onchange={() => clearReview(key)} /> {$i18n.t('ui:operations.purgeRisk')}</label>
                {#if review?.kind === 'purge'}
                  <p class="root-path">{review.destination} · {receipt.operationId}</p>
                  <button class="danger" onclick={applyReview} disabled={busy || !acknowledged || review.data.plan.state !== 'ready'}>{$i18n.t('ui:operations.applyPurge')}</button>
                {:else}
                  <button onclick={() => preparePurge(receipt)} disabled={busy || !acknowledged}>{$i18n.t('ui:operations.reviewPurge')}</button>
                {/if}
              </div>
            {/if}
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
        {#each history?.syncAttention ?? [] as transfer (transfer.id)}
          <li class="recovery-entry" data-operation={transfer.id} tabindex="-1">
            <div class="recovery-row">
              {@render syncDescription(transfer)}
              <div class="recovery-actions"><a href="#/catalog-sync">{$i18n.t('ui:app.catalogSync')}</a></div>
            </div>
          </li>
        {/each}
        {#each unresolvedBatches as batch (batch.id)}
          {@const stopping = batch.state === 'running' && batch.cancelRequested}
          <li class="recovery-entry" data-operation={batch.id} tabindex="-1">
            <div class="recovery-row">
              {@render gitDescription(batch, gitCanRetry(batch))}
              <div class="recovery-actions">
                {#if can(batch.id, 'operation.cancel')}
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
        onpage={changePage} disabled={busy} />
    </div>
    {#if history?.count}
      <div class="history-filters" role="search" aria-label={$i18n.t('ui:operations.searchHistory')}>
        <label class="form-field">
          <span>{$i18n.t('ui:operations.searchHistory')}</span>
          <input type="search" bind:value={query} oninput={filterHistory} />
        </label>
        <label class="form-field">
          <span>{$i18n.t('ui:operations.startDate')}</span>
          <input type="date" bind:value={from} onchange={filterHistory} />
        </label>
        <label class="form-field">
          <span>{$i18n.t('ui:operations.endDate')}</span>
          <input type="date" bind:value={through} onchange={filterHistory} />
        </label>
        {#if hasFilters}<button onclick={clearFilters}>{$i18n.t('ui:sync.clearPlacementFilters')}</button>{/if}
      </div>
      {#if invalidDates}
        <p class="error" role="alert">{$i18n.t('ui:operations.invalidDates')}</p>
      {:else if !shownFinished.length}
        <p role="status">{$i18n.t('ui:operations.noHistoryMatches')}</p>
      {/if}
      <ul class="recovery-list">
        {#each (invalidDates ? [] : shownFinished) as item (item.id)}
          <li class="recovery-entry" data-operation={item.id} tabindex="-1">
            <time datetime={item.time}>{timeFormat.format(new Date(item.time))}</time>
            <div class="recovery-row">
              {#if item.kind === 'file'}
                {@render fileDescription(item.row, false)}
                <div class="recovery-actions">
                  {@render status(item.row.operation.state)}
                  {#if item.actions.includes('operation.resume')}
                    <button onclick={() => operate(item.id, 'resume', 'ui:operations.continueError')} disabled={busy}>{$i18n.t('ui:operations.resume')}</button>
                  {/if}
                </div>
              {:else if item.kind === 'git'}
                {@render gitDescription(item.row, false)}
                <div class="recovery-actions">{@render status(item.row.state)}</div>
              {:else}
                {@render syncDescription(item)}
              {/if}
            </div>
          </li>
        {/each}
      </ul>
      {#if finishedPageCount > 1}
        <div class="section-heading">
          <Pagination page={finishedPage} pageCount={finishedPageCount} label={$i18n.t('ui:operations.finishedPages')}
            onpage={changePage} disabled={busy} />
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
