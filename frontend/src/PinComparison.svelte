<script lang="ts">
  import type { RestorePlacement } from './api';
  import { i18n } from './i18n';

  let { row }: { row: RestorePlacement } = $props();
  const checkout = $derived(row.checkouts?.[0]);
  const distance = $derived(row.comparison);
</script>

{#if row.revision}
  <dl>
    <dt>{$i18n.t('ui:pinComparison.saved')}</dt>
    <dd><code>{row.savedBranch ?? ''}</code> <code title={row.revision}>{row.revision.slice(0, 12)}</code></dd>
    {#if checkout}
      <dt>{$i18n.t('ui:pinComparison.local')}</dt>
      <dd>
        <code>{checkout.branch ?? (checkout.dirty == null ? $i18n.t('ui:restore.unknown') : $i18n.t('ui:projects.detached'))}</code>
        {#if row.currentHead}<code title={row.currentHead}>{row.currentHead.slice(0, 12)}</code>{/if}
        {#if checkout.dirty}<strong>{$i18n.t('ui:rehearsal.dirty')}</strong>{/if}
      </dd>
    {/if}
  </dl>
{/if}
{#if distance}
  <div class="pin-comparison">
    <strong>{$i18n.t(`ui:pinComparison.${distance.relation}`)}</strong>
    {#if distance.relation !== 'same' && distance.localOnly != null && distance.savedOnly != null}
      <span>{$i18n.t('ui:pinComparison.localOnly')} {distance.localOnly}</span>
      <span>{$i18n.t('ui:pinComparison.savedOnly')} {distance.savedOnly}</span>
    {/if}
  </div>
  {#if distance.relation !== 'same' || checkout?.dirty}
    <p>{$i18n.t('ui:pinComparison.preserve')}</p>
  {/if}
{/if}

<style>
  dl { display: grid; grid-template-columns: fit-content(40%) 1fr; gap: .25rem .75rem; margin-block: .5rem; }
  dt { color: var(--text-muted); }
  dd, .pin-comparison { display: flex; flex-wrap: wrap; gap: .25rem .65rem; margin: 0; overflow-wrap: anywhere; }
  code { min-inline-size: 0; }
</style>
