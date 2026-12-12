<script lang="ts">
  import type { RestorePlacement } from './api';
  import { i18n } from './i18n';

  let { row }: { row: RestorePlacement } = $props();
  const operation = $derived(row.next.operationId ?? row.previous?.operationId);
</script>

{#if row.previous}
  <p>
    {$i18n.t('ui:restoreProgress.lastAttempt')} ·
    {$i18n.t(row.previous.state === 'running' ? 'ui:restoreProgress.group.running' : `ui:restoreProgress.item.${row.previous.state}`)}
    {#if row.previous.path && row.previous.path !== row.path && row.previous.path !== row.actualPath}
      <code>{row.previous.path}</code>
    {/if}
    {#if !operation && row.previous.jobId}<code>{row.previous.jobId}</code>{/if}
    {#if !operation && row.previous.planId}<code>{row.previous.planId}</code>{/if}
  </p>
{/if}
{#if operation}
  <a href={'#/history?' + new URLSearchParams({ operation })}>{$i18n.t('ui:app.history')}</a>
{/if}
