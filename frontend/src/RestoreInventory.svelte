<script lang="ts" module>
  export type RestoreState = 'connected' | 'review' | 'existing' | 'clone' | 'conflict' | 'failed' | 'unconfirmed' | 'local-only';
  export interface RestoreRow {
    id: string;
    desiredPath: string;
    actualPath: string | null;
    state: RestoreState;
    movedFrom?: string;
  }
</script>

<script lang="ts">
  import { i18n } from './i18n';
  import Pagination from './Pagination.svelte';

  let { rows, total, search, page, pageCount, selected, disabled, onsearch, onpage, onselect, picks, allowMore, onpick }: {
    rows: RestoreRow[];
    total: number;
    search: string;
    page: number;
    pageCount: number;
    selected: string;
    disabled: boolean;
    onsearch: (search: string) => void;
    onpage: (page: number) => void;
    onselect: (id: string) => void;
    picks: string[];
    allowMore: boolean;
    onpick?: (id: string, selected: boolean) => void;
  } = $props();

  const labels = {
    connected: 'ui:restore.connectedState',
    review: 'ui:restore.reviewState',
    existing: 'ui:restore.existingState',
    clone: 'ui:restore.cloneState',
    conflict: 'ui:restore.conflictState',
    failed: 'ui:restore.failedState',
    unconfirmed: 'ui:restore.unconfirmedState',
    'local-only': 'ui:restore.localOnlyState'
  } as const;
</script>

{#if total || search}
  <label class="form-field">
    <span>{$i18n.t('ui:restore.findProject')}</span>
    <input type="search" maxlength="256" value={search} oninput={event => onsearch(event.currentTarget.value)} />
  </label>
  <ul class="restore-list" aria-label={$i18n.t('ui:restore.projects')}>
    {#each rows as row (row.id)}
      <li class:selected={selected === row.id}>
        {#if onpick}
          <input type="checkbox" aria-label={$i18n.t('ui:restoreSelection.include', { path: row.desiredPath })}
            checked={picks.includes(row.id)} disabled={disabled || (!allowMore && !picks.includes(row.id))}
            onchange={event => onpick?.(row.id, event.currentTarget.checked)} />
        {/if}
        <button type="button" aria-pressed={selected === row.id} {disabled} onclick={() => onselect(row.id)}>
          <span class="root-path">{row.desiredPath}</span>
        </button>
        <span>{$i18n.t(labels[row.state])}</span>
        {#if row.movedFrom}<span class="moved">{$i18n.t('ui:restoreSelection.moved', { path: row.movedFrom })}</span>{/if}
      </li>
    {:else}
      <li>{$i18n.t('ui:restore.noMatches')}</li>
    {/each}
  </ul>
  <Pagination {page} {pageCount} label={$i18n.t('ui:restore.projects')} {onpage} />
{:else}
  <p>{$i18n.t('ui:restore.noProjects')}</p>
{/if}

<style>
  .restore-list { list-style: none; padding: 0; margin-block: .75rem; }
  li { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: .4rem 1rem; padding: .45rem .6rem; border-block-end: 1px solid var(--line); }
  li.selected { background: var(--subtle); }
  .moved { flex-basis: 100%; overflow-wrap: anywhere; }
  li button { text-align: start; white-space: normal; overflow-wrap: anywhere; }
</style>
