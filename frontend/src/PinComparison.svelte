<script lang="ts">
  import type { RestorePlacement } from './api';
  import { i18n } from './i18n';

  let { row, profile = false }: { row: RestorePlacement; profile?: boolean } = $props();
  const checkout = $derived(profile ? row.checkouts?.[0] : undefined);
  const distance = $derived(row.comparison);
</script>

{#if row.revision || row.currentHead || checkout}
  <dl>
    {#if row.revision}
      <dt>{$i18n.t('ui:pinComparison.saved')}</dt>
      <dd>{#if row.savedBranch}<code>{row.savedBranch}</code>{/if}<code>{row.revision}</code></dd>
    {/if}
    {#if row.currentHead || checkout}
      <dt>{$i18n.t('ui:pinComparison.local')}</dt>
      <dd>
        {#if checkout}<code>{checkout.branch ?? (checkout.dirty == null ? $i18n.t('ui:restore.unknown') : $i18n.t('ui:projects.detached'))}</code>{/if}
        {#if row.currentHead}<code>{row.currentHead}</code>{/if}
        {#if checkout?.dirty}<strong>{$i18n.t('ui:rehearsal.dirty')}</strong>{/if}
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
  dl { display: grid; grid-template-columns: fit-content(40%) minmax(0,1fr); gap: .25rem .75rem; margin-block: .5rem; }
  dt { color: var(--text-muted); }
  dd, .pin-comparison { display: flex; flex-wrap: wrap; gap: .25rem .65rem; margin: 0; overflow-wrap: anywhere; }
  code { white-space: normal; min-inline-size: 0; font-size: .8125rem; text-wrap: balance; }
  @media (max-width: 32rem) {
    dl { grid-template-columns: minmax(0, 1fr); }
  }
</style>
