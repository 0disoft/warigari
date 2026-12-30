<script lang="ts">
  import type { WorkspaceRestoreOverview, SavedRestoreCheckout } from './api';
  import RestoreReviewSummary from './RestoreReviewSummary.svelte';
  import RestorePlacementRow from './RestorePlacementRow.svelte';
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
</script>

<section class="batch-review" aria-label={$i18n.t('ui:restoreBatch.title')}>
  <h4>{$i18n.t('ui:restoreBatch.title')}</h4>
  <RestoreReviewSummary rows={result.rows} bind:remainingOnly />
  {#if result.scanComplete === false}
    <p role="status">{$i18n.t(preferredOnly ? 'ui:restoreBatch.expectedOnly' : 'ui:restoreBatch.incomplete')}</p>
  {/if}
  <ul class="batch-list">
    {#each result.rows.filter(row => !remainingOnly || row.state !== 'connected') as row (row.key)}
      <li>
        <RestorePlacementRow {row}>
          {#snippet candidateAction(candidate)}
            {#if expanded === row.key && row.repositoryId}
              {@const repositoryId = row.repositoryId}
              <button type="button" {disabled} onclick={() => onbind(repositoryId, candidate)}>{$i18n.t('ui:restore.reviewBind')}</button>
            {/if}
          {/snippet}
          {#if row.next.kind === 'choose-checkout' && row.repositoryId && expanded !== row.key}
            <button type="button" {disabled} onclick={() => { expanded = row.key; }}>
              {$i18n.t('ui:restoreBatch.chooseCheckout')}
            </button>
          {/if}
        </RestorePlacementRow>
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
  .batch-review { margin-block: 1rem; padding-block: .75rem; border-top: 1px solid var(--line); }
  .batch-review h4 { margin-top: 0; }
  .batch-list { list-style: none; padding-inline-start: 0; }
  .batch-list > li { padding-block: .5rem; border-block-end: 1px solid var(--line); }
  .clone-group + .clone-group { margin-top: .7rem; }
  p { margin-block: .35rem; }
  .path { overflow-wrap: anywhere; }
</style>
