<script lang="ts">
  import type { RestoreNext, SavedRestoreCheckout } from './api';
  import { i18n } from './i18n';

  let { result, preferredOnly, disabled, onbind, onclone }: {
    result: RestoreNext;
    preferredOnly: boolean;
    disabled: boolean;
    onbind: (id: string, candidate: SavedRestoreCheckout) => void;
    onclone: (ids: string[]) => void;
  } = $props();

  let expanded = $state('');
  const review = $derived(result.review);
  const byID = $derived(new Map(review.projects.map(row => [row.id, row])));
  const actionByID = $derived(new Map(result.actions.map(action => [action.repositoryId, action])));
  const cloneGroups = $derived(result.cloneGroups);
  const labels = {
    connected: 'ui:restore.connectedState',
    'choose-checkout': 'ui:restore.existingState',
    'preview-clone': 'ui:restore.cloneState',
    'review-placement': 'ui:restore.conflictState',
    'scan-incomplete': 'ui:restore.reviewState',
    'wait-for-restore': 'ui:restoreBatch.waitInProgress',
    'review-recovery': 'ui:restoreBatch.reviewRecovery',
    attention: 'ui:restore.conflictState',
  } as const;
  const reasons = {
    missing: 'ui:restoreSelection.missing',
    'local-only': 'ui:restore.localOnlyHint',
    incomplete: 'ui:restoreBatch.incomplete',
    ambiguous: 'ui:restoreBatch.ambiguous',
    conflict: 'ui:restoreBatch.checkPath',
    unconfirmed: 'ui:restore.unconfirmedState',
    pending: 'ui:restore.reviewState',
  } as const;
</script>

<section class="batch-review" aria-label={$i18n.t('ui:restoreBatch.title')}>
  <h4>{$i18n.t('ui:restoreBatch.title')}</h4>
  {#if review.scanComplete === false}
    <p role="status">{$i18n.t(preferredOnly ? 'ui:restoreBatch.expectedOnly' : 'ui:restoreBatch.incomplete')}</p>
  {/if}
  <ul class="batch-list">
    {#each review.projects as row (row.id)}
      {@const next = actionByID.get(row.id)}
      {@const matches = row.checkoutGroup ? (review.checkouts[row.checkoutGroup] ?? []) : []}
      <li>
        <strong class="path">{row.desiredPath ?? row.previousPath}</strong>
        <span>{$i18n.t(labels[next?.kind ?? 'attention'])}</span>
        {#if next?.kind === 'connected' && row.actualPath && row.actualPath !== row.desiredPath}
          <span class="path">{$i18n.t('ui:restore.connectedAt', { path: row.actualPath })}</span>
        {/if}
        {#if row.problem}
          <p>{row.problem.message}</p>
        {:else if row.reason && row.reason !== 'incomplete'}
          <p>{$i18n.t(reasons[row.reason])}</p>
        {/if}
        {#if next?.operationId}
          <a href={'#/history?' + new URLSearchParams({ operation: next.operationId })}>{$i18n.t('ui:app.history')}</a>
        {:else if next?.kind === 'choose-checkout'}
          <button type="button" {disabled} aria-expanded={expanded === row.id}
            onclick={() => { expanded = expanded === row.id ? '' : row.id; }}>
            {$i18n.t('ui:restoreBatch.chooseCheckout')}
          </button>
          {#if expanded === row.id}
            <ul class="checkout-list">
              {#each matches as candidate (candidate.relativePath)}
                <li>
                  <strong class="path">{candidate.relativePath}</strong>
                  <p>{candidate.dirty == null ? $i18n.t('ui:restore.unknown') :
                    (candidate.branch ?? $i18n.t('ui:projects.detached')) + ' · ' +
                    $i18n.t(candidate.dirty ? 'ui:git.localChanges' : 'ui:restore.clean')}</p>
                  <button type="button" {disabled} onclick={() => onbind(row.id, candidate)}>{$i18n.t('ui:restore.reviewBind')}</button>
                </li>
              {/each}
            </ul>
          {/if}
        {/if}
      </li>
    {/each}
  </ul>
  {#each cloneGroups as ids, index}
    <div class="clone-group">
      {#if cloneGroups.length > 1}
        <p>{$i18n.t('ui:restoreBatch.group', { index: index + 1, count: cloneGroups.length })}</p>
        <ul>
          {#each ids as id (id)}<li class="path">{byID.get(id)?.desiredPath}</li>{/each}
        </ul>
      {/if}
      <button type="button" {disabled} onclick={() => onclone(ids)}>{$i18n.t('ui:restoreBatch.previewClones', { count: ids.length })}</button>
    </div>
  {/each}
</section>

<style>
  .batch-review { margin-block: 1rem; padding: .9rem; background: var(--subtle); border: 1px solid var(--line); border-radius: .375rem; }
  .batch-review h4 { margin-top: 0; }
  .batch-list, .checkout-list { list-style: none; padding-inline-start: 0; }
  .batch-list > li { padding-block: .5rem; border-block-end: 1px solid var(--line); }
  .batch-list > li > .path { margin-inline-end: .5rem; }
  .checkout-list { margin-block-start: .5rem; padding-inline-start: .6rem; }
  .checkout-list li + li { margin-top: .65rem; }
  .clone-group + .clone-group { margin-top: .7rem; }
  p { margin-block: .35rem; }
  .path { overflow-wrap: anywhere; }
</style>
