<script lang="ts">
  import type { SavedRestoreCheckout, SavedRestoreReviewResult } from './api';
  import { i18n } from './i18n';

  let { result, disabled, onbind, onclone }: {
    result: SavedRestoreReviewResult;
    disabled: boolean;
    onbind: (id: string, candidate: SavedRestoreCheckout) => void;
    onclone: (ids: string[]) => void;
  } = $props();

  let expanded = $state('');
  const byID = $derived(new Map(result.projects.map(row => [row.id, row])));
  const labels = {
    connected: 'ui:restore.connectedState',
    existing: 'ui:restore.existingState',
    clone: 'ui:restore.cloneState',
    attention: 'ui:restore.conflictState',
  } as const;
  const reasons = {
    missing: 'ui:restoreSelection.missing',
    'local-only': 'ui:restore.localOnlyHint',
    incomplete: 'ui:restoreBatch.incomplete',
    ambiguous: 'ui:restoreBatch.ambiguous',
    conflict: 'ui:restoreBatch.checkPath',
    unconfirmed: 'ui:restore.unconfirmedState',
  } as const;
</script>

<section class="batch-review" aria-label={$i18n.t('ui:restoreBatch.title')}>
  <h4>{$i18n.t('ui:restoreBatch.title')}</h4>
  {#if result.scanComplete === false}<p role="status">{$i18n.t('ui:restoreBatch.incomplete')}</p>{/if}
  <ul class="batch-list">
    {#each result.projects as row (row.id)}
      {@const matches = row.checkoutGroup ? (result.checkouts[row.checkoutGroup] ?? []) : []}
      <li>
        <strong class="path">{row.desiredPath ?? row.previousPath}</strong>
        <span>{$i18n.t(labels[row.action])}</span>
        {#if row.action === 'connected' && row.actualPath && row.actualPath !== row.desiredPath}
          <span class="path">{$i18n.t('ui:restore.connectedAt', { path: row.actualPath })}</span>
        {/if}
        {#if row.problem}
          <p>{row.problem.message}</p>
        {:else if row.reason && row.reason !== 'incomplete'}
          <p>{$i18n.t(reasons[row.reason])}</p>
        {/if}
        {#if matches.length}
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
  {#each result.cloneGroups as ids, index}
    <div class="clone-group">
      {#if result.cloneGroups.length > 1}
        <p>{$i18n.t('ui:restoreBatch.group', { index: index + 1, count: result.cloneGroups.length })}</p>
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
