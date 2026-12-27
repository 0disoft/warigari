<script lang="ts">
  import type { AutoSyncActivity } from './api';
  import { i18n } from './i18n';
  import { catalogCheckLabels, checkSourceLabels } from './ui-text';

  let { activity }: { activity: AutoSyncActivity } = $props();
  const checks = $derived(activity.checks ?? []);
  let expanded = $state(false);
  const format = $derived(new Intl.DateTimeFormat($i18n.locale, { dateStyle: 'short', timeStyle: 'medium' }));
</script>

<section class="check-journal">
  <div class="journal-head">
    <h2>{$i18n.t('ui:sync.checkHistory')}</h2>
  </div>

  {#if checks.length > 0}
    <ol>
      {#each (expanded ? checks : checks.slice(0, 3)) as check (check.instanceId + check.startedAt)}
        <li class:success={check.state === 'current' || check.state === 'applied'}>
          <time datetime={check.finishedAt}>{format.format(new Date(check.finishedAt))}</time>
          <span>{$i18n.t(checkSourceLabels[check.trigger ?? 'unknown'])}</span>
          <span>{$i18n.t(catalogCheckLabels[check.state])}</span>
          {#if check.commit}<code title={check.commit}>{check.commit.slice(0, 7)}</code>{/if}
          {#if check.errorCode}<code>{check.errorCode}</code>{/if}
          {#if check.instanceId !== activity.instanceId}
            <small>{$i18n.t('ui:sync.previousRun')}</small>
          {:else if !check.connection || check.connection !== activity.connection}
            <small>{$i18n.t('ui:sync.otherConnection')}</small>
          {/if}
        </li>
      {/each}
    </ol>
    {#if checks.length > 3}
      <button type="button" aria-expanded={expanded} onclick={() => expanded = !expanded}>
        {$i18n.t('ui:sync.checkHistory')} ({checks.length}) {expanded ? '−' : '+'}
      </button>
    {/if}
  {:else}
    <p>{$i18n.t('ui:sync.checkPending')}</p>
  {/if}
</section>

<style>
  .check-journal { padding: 1.5rem 0; border-block: 1px solid var(--line); margin-bottom: 1.5rem; }
  .journal-head, li { display: flex; flex-wrap: wrap; align-items: baseline; gap: .5rem 1.25rem; }
  .journal-head { justify-content: space-between; }
  small { color: var(--text-muted); }
  ol { margin: 1rem 0 1rem .375rem; padding: 0; list-style: none; }
  li { position: relative; padding: .625rem 0 .625rem 1.5rem; border-inline-start: 1px solid var(--line); }
  li::before { content: ''; position: absolute; left: -.35rem; top: 1.05rem; width: .45rem; height: .45rem; background: var(--bg); border: 2px solid var(--warning); border-radius: 50%; }
  li.success::before { border-color: var(--success); }
  time { font-variant-numeric: tabular-nums; }
  .success span { color: var(--success); }
</style>
