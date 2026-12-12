<script lang="ts">
  import type { RestorePlacement } from './api';
  import { i18n } from './i18n';

  let { rows, remainingOnly = $bindable(false) }: { rows: RestorePlacement[]; remainingOnly?: boolean } = $props();
  const counts = $derived.by(() => {
    const result = { connected: 0, bind: 0, clone: 0, attention: 0 };
    for (const row of rows) result[row.state]++;
    return result;
  });
</script>

<p class="restore-counts">
  {counts.connected} {$i18n.t('ui:restore.connectedState')} ·
  {counts.bind} {$i18n.t('ui:restore.existingState')} ·
  {counts.clone} {$i18n.t('ui:restore.cloneState')} ·
  {counts.attention} {$i18n.t('ui:restore.reviewState')}
</p>
{#if counts.connected > 0}
  <label><input type="checkbox" bind:checked={remainingOnly} /> {$i18n.t('ui:restoreProgress.remainingOnly')}</label>
{/if}
