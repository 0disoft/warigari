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

  let { rows, selected, disabled, onselect, picks, allowMore, onpick }: {
    rows: RestoreRow[];
    selected: string;
    disabled: boolean;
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
  const pageSize = 8;
  let search = $state('');
  let requestedPage = $state(1);
  const matching = $derived(rows.filter(row => [row.desiredPath, row.actualPath ?? '']
    .some(path => path.toLocaleLowerCase().includes(search.trim().toLocaleLowerCase()))));
  const pageCount = $derived(Math.max(1, Math.ceil(matching.length / pageSize)));
  const page = $derived(Math.min(requestedPage, pageCount));
  const visible = $derived(matching.slice((page - 1) * pageSize, page * pageSize));
</script>

{#if rows.length}
  <label class="form-field">
    <span>{$i18n.t('ui:restore.findProject')}</span>
    <input type="search" bind:value={search} oninput={() => requestedPage = 1} />
  </label>
  <ul class="restore-list" aria-label={$i18n.t('ui:restore.projects')}>
    {#each visible as row (row.id)}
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
  <Pagination {page} {pageCount} label={$i18n.t('ui:restore.projects')} onpage={next => requestedPage = next} />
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
