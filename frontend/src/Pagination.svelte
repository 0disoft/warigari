<script lang="ts">
  import ChevronLeft from '@lucide/svelte/icons/chevron-left';
  import ChevronRight from '@lucide/svelte/icons/chevron-right';
  import { i18n } from './i18n';

  let { page, pageCount, label, onpage, disabled = false }: {
    page: number;
    pageCount: number;
    label: string;
    onpage: (page: number) => void;
    disabled?: boolean;
  } = $props();
</script>

{#if pageCount > 1}
  <nav class="pagination" aria-label={label}>
    <button type="button" onclick={() => onpage(page - 1)} disabled={disabled || page <= 1}>
      <ChevronLeft size={16} aria-hidden="true" />{$i18n.t('ui:pagination.previous')}
    </button>
    <span role="status">{$i18n.t('ui:pagination.page', { current: page, total: pageCount })}</span>
    <button type="button" onclick={() => onpage(page + 1)} disabled={disabled || page >= pageCount}>
      {$i18n.t('ui:pagination.next')}<ChevronRight size={16} aria-hidden="true" />
    </button>
  </nav>
{/if}

<style>
  .pagination { display: flex; flex-wrap: wrap; align-items: center; gap: 0.5rem; }
  .pagination span { color: var(--text-muted); font-size: var(--text-secondary); font-variant-numeric: tabular-nums; }
</style>
