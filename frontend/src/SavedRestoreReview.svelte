<script lang="ts">
  import type { WorkspaceRestoreOverview, SavedRestoreCheckout } from './api';
  import RestoreReviewSummary from './RestoreReviewSummary.svelte';
  import RestorePreviousAttempt from './RestorePreviousAttempt.svelte';
  import { i18n } from './i18n';

  let { result, preferredOnly, disabled, onbind, onclone }: {
    result: WorkspaceRestoreOverview;
    preferredOnly: boolean;
    disabled: boolean;
    onbind: (id: string, candidate: SavedRestoreCheckout) => void;
    onclone: (ids: string[]) => void;
  } = $props();

  let expanded = $state('');
  let remainingOnly = $state(false);
  const byID = $derived(new Map(result.rows.map(row => [row.repositoryId, row])));
  const cloneGroups = $derived(result.cloneGroups ?? []);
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
  <RestoreReviewSummary rows={result.rows} bind:remainingOnly />
  {#if result.scanComplete === false}
    <p role="status">{$i18n.t(preferredOnly ? 'ui:restoreBatch.expectedOnly' : 'ui:restoreBatch.incomplete')}</p>
  {/if}
  <ul class="batch-list">
    {#each result.rows.filter(row => !remainingOnly || row.state !== 'connected') as row (row.key)}
      {@const next = row.next}
      <li>
        <strong class="path">{row.path ?? row.key}</strong>
        <span>{$i18n.t(labels[next.kind])}</span>
        {#if next.kind === 'connected' && row.actualPath && row.actualPath !== row.path}
          <span class="path">{$i18n.t('ui:restore.connectedAt', { path: row.actualPath })}</span>
        {/if}
        {#if row.problem}
          <p>{row.problem.message}</p>
        {:else if row.reason && row.reason !== 'incomplete' && Object.hasOwn(reasons, row.reason)}
          <p>{$i18n.t(reasons[row.reason as keyof typeof reasons])}</p>
        {/if}
        <RestorePreviousAttempt {row} />
        {#if next.kind === 'choose-checkout' && row.repositoryId}
          {@const repositoryId = row.repositoryId}
          <button type="button" {disabled} aria-expanded={expanded === row.key}
            onclick={() => { expanded = expanded === row.key ? '' : row.key; }}>
            {$i18n.t('ui:restoreBatch.chooseCheckout')}
          </button>
          {#if expanded === row.key}
            <ul class="checkout-list">
              {#each row.checkouts ?? [] as candidate (candidate.relativePath)}
                <li>
                  <strong class="path">{candidate.relativePath}</strong>
                  <p>{candidate.dirty == null ? $i18n.t('ui:restore.unknown') :
                    (candidate.branch ?? $i18n.t('ui:projects.detached')) + ' · ' +
                    $i18n.t(candidate.dirty ? 'ui:git.localChanges' : 'ui:restore.clean')}</p>
                  <button type="button" {disabled} onclick={() => onbind(repositoryId, candidate)}>{$i18n.t('ui:restore.reviewBind')}</button>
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
          {#each ids as id (id)}<li class="path">{byID.get(id)?.path}</li>{/each}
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
