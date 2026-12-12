<script lang="ts">
  import type { AutoSyncActivity } from './api';
  import { i18n } from './i18n';

  let { activity }: { activity: AutoSyncActivity } = $props();
  const checks = $derived(activity.checks ?? []);
  const latest = $derived(checks.find((check) => check.instanceId === activity.instanceId));
  const format = $derived(new Intl.DateTimeFormat($i18n.locale, { dateStyle: 'short', timeStyle: 'medium' }));
  const states = {
    unconfigured: 'ui:sync.checkUnconfigured',
    'no-catalog': 'ui:sync.checkNoCatalog',
    current: 'ui:sync.checkCurrent',
    applied: 'ui:sync.checkApplied',
    conflict: 'ui:sync.checkConflict',
    waiting: 'ui:sync.checkDeferred',
    blocked: 'ui:sync.checkBlocked',
    failed: 'ui:sync.checkFailed'
  } as const;
</script>

<dl>
  <div>
    <dt>{$i18n.t('ui:sync.lastCheck')}</dt>
    <dd>
      {#if latest}
        <time datetime={latest.finishedAt}>{format.format(new Date(latest.finishedAt))}</time>
        <span>{$i18n.t(states[latest.state])}</span>
        {#if latest.commit}<code title={latest.commit}>{latest.commit.slice(0, 7)}</code>{/if}
      {:else}
        {$i18n.t('ui:sync.checkPending')}
      {/if}
    </dd>
  </div>
  {#if activity.nextCheckAt}
    <div>
      <dt>{$i18n.t('ui:sync.nextCheck')}</dt>
      <dd>
        <time datetime={activity.nextCheckAt}>{format.format(new Date(activity.nextCheckAt))}</time>
        {#if activity.checking}<span>{$i18n.t('ui:sync.checkRunning')}</span>{/if}
      </dd>
    </div>
  {/if}
</dl>

{#if checks.length > 0}
  <details>
    <summary>{$i18n.t('ui:sync.checkHistory')}</summary>
    <ol>
      {#each checks as check (check.instanceId + check.startedAt)}
        <li>
          <time datetime={check.finishedAt}>{format.format(new Date(check.finishedAt))}</time>
          <span>{$i18n.t(states[check.state])}</span>
          {#if check.commit}<code title={check.commit}>{check.commit.slice(0, 7)}</code>{/if}
          {#if check.instanceId !== activity.instanceId}<small>{$i18n.t('ui:sync.previousRun')}</small>{/if}
        </li>
      {/each}
    </ol>
  </details>
{/if}

<style>
  dl { display: grid; grid-template-columns: minmax(0, 1fr); gap: .4rem; margin: .65rem 0; }
  dl div, dd, li { display: flex; flex-wrap: wrap; column-gap: .6rem; align-items: baseline; }
  dt { font-weight: 600; overflow-wrap: anywhere; }
  dd { margin: 0; }
  details { margin-bottom: .65rem; }
  summary { cursor: pointer; }
  ol { border-inline-start: 1px solid var(--line); padding-inline-start: .75rem; margin: .5rem 0; }
  li + li { margin-top: .35rem; }
</style>
