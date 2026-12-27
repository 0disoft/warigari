<script lang="ts">
  import type { AutoSyncActivity } from './api';
  import { i18n } from './i18n';
  import { catalogCheckLabels, checkSourceLabels } from './ui-text';

  let { activity }: { activity: AutoSyncActivity } = $props();
  const latest = $derived(activity.lastAttempt);
  const format = $derived(new Intl.DateTimeFormat($i18n.locale, { dateStyle: 'short', timeStyle: 'medium' }));
</script>

<div class="check-summary">
  <div>
    <span>{$i18n.t('ui:sync.lastCheck')}</span>
    {#if latest}
      <time datetime={latest.finishedAt}>{format.format(new Date(latest.finishedAt))}</time>
      <span>{$i18n.t(checkSourceLabels[latest.trigger ?? 'unknown'])} · {$i18n.t(catalogCheckLabels[latest.state])}</span>
    {:else}
      <span>{$i18n.t('ui:sync.checkPending')}</span>
    {/if}
    {#if activity.checking}<span>{$i18n.t('ui:sync.checkRunning')}</span>{/if}
  </div>
  <div>
    <span>{$i18n.t('ui:sync.lastSuccess')}</span>
    {#if activity.lastSuccess}
      <time datetime={activity.lastSuccess.finishedAt}>{format.format(new Date(activity.lastSuccess.finishedAt))}</time>
      {#if activity.lastSuccess.commit}<code title={activity.lastSuccess.commit}>{activity.lastSuccess.commit.slice(0,7)}</code>{/if}
    {:else}
      <span>—</span>
    {/if}
  </div>
  {#if activity.nextRetryAt}
    <div class="retry"><span>{$i18n.t('ui:sync.nextRetry')}</span>
      <time datetime={activity.nextRetryAt}>{format.format(new Date(activity.nextRetryAt))}</time>
    </div>
  {/if}
  {#if activity.nextRegularAt}
    <div><span>{$i18n.t('ui:sync.nextRegular')}</span>
      <time datetime={activity.nextRegularAt}>{format.format(new Date(activity.nextRegularAt))}</time>
    </div>
  {/if}
</div>

<style>
  .check-summary { font-size: var(--text-small); margin-block: .5rem; }
  .check-summary > div { display: flex; flex-wrap: wrap; gap: .125rem .65rem; margin-top: .25rem; }
  span:first-child { font-weight: 600; }
  time { font-variant-numeric: tabular-nums; }
  .retry { color: var(--warning); }
</style>
