<script lang="ts">
  import { command, readArchiveUpdate, readLoginStartup, type ArchiveUpdateActivity, type AutoSyncActivity, type CheckHistory, type CheckRecord, type LoginStartupStatus } from './api';
  import { i18n } from './i18n';
  import { catalogCheckLabel, checkSourceLabels } from './ui-text';
  import CatalogCheckSummary from './CatalogCheckSummary.svelte';

  let { active, autoSync, runningVersion }: { active: boolean; autoSync: AutoSyncActivity | null; runningVersion: string } = $props();
  let archive = $state<ArchiveUpdateActivity | null>(null);
  let startup = $state<LoginStartupStatus | null>(null);
  let inspecting = $state(false);
  let inspection = $state(0);
  let showHistory = $state(false);
  let checks = $state<CheckHistory | null>(null);
  let historyUnavailable = $state(false);
  const timeline = $derived(startup?.timeline);
  const lastStage = $derived(timeline?.stages?.at(-1));
  const format = $derived(new Intl.DateTimeFormat($i18n.locale, { dateStyle: 'short', timeStyle: 'short' }));
  const historyTime = $derived(new Intl.DateTimeFormat($i18n.locale, { dateStyle: 'short', timeStyle: 'medium' }));
  const archiveResults = {
    current: 'ui:updates.current',
    ahead: 'ui:updates.ahead',
    'prerelease-only': 'ui:updates.prerelease',
    unpublished: 'ui:updates.unpublished',
    upgraded: 'ui:runtime.checkInstalled',
    failed: 'ui:runtime.archiveFailed',
  } as const;
  const startupLabels = {
    enabled: 'ui:runtime.loginEnabled',
    disabled: 'ui:runtime.loginDisabled',
    multiple: 'ui:runtime.loginMultiple',
    'not-found': 'ui:runtime.loginNotFound',
    unavailable: 'ui:runtime.unavailable'
  } as const;
  const stageLabels = {
    'launcher-entered': 'ui:runtime.stageLauncher',
    'app-launch-request': 'ui:runtime.stageRequest',
    'app-process-observed': 'ui:runtime.stageProcess',
    'ui-ready': 'ui:runtime.stageReady',
    'ui-reused': 'ui:runtime.stageReused',
    'catalog-startup-finished': 'ui:runtime.stageCatalogStartup',
    'catalog-interval-finished': 'ui:runtime.stageCatalogInterval',
  } as const;
  const expectedStages = [
    'launcher-entered', 'app-launch-request', 'app-process-observed', 'ui-ready',
    'catalog-startup-finished', 'catalog-interval-finished',
  ] as const;

  function stageLabel(kind: string) {
    const label = stageLabels[kind as keyof typeof stageLabels];
    return label ? $i18n.t(label) : kind;
  }

  $effect(() => {
    if (!active) return;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    async function updateArchive() {
      try {
        const result = await readArchiveUpdate(controller.signal);
        if (!controller.signal.aborted) archive = result;
      } catch {
        if (!controller.signal.aborted) archive = null;
      }
      if (!controller.signal.aborted) timer = setTimeout(updateArchive, 5000);
    }
    void updateArchive();
    return () => { controller.abort(); clearTimeout(timer); };
  });

  $effect(() => {
    if (!active) return;
    void inspection;
    const controller = new AbortController();
    inspecting = true;
    readLoginStartup(controller.signal)
      .then((result) => { if (!controller.signal.aborted) startup = result; })
      .catch(() => { if (!controller.signal.aborted) startup = null; })
      .finally(() => { if (!controller.signal.aborted) inspecting = false; });
    return () => controller.abort();
  });

  $effect(() => {
    if (!active || !showHistory) return;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    const read = async () => {
      try {
        const result = await command<CheckHistory>('ui.check-history', {}, undefined, 'execute', controller.signal);
        if (controller.signal.aborted) return;
        checks = result;
        historyUnavailable = false;
      } catch {
        if (controller.signal.aborted) return;
        historyUnavailable = true;
      }
      timer = setTimeout(read, 5000);
    };
    void read();
    return () => { controller.abort(); clearTimeout(timer); };
  });
</script>

{#snippet checkList(records: CheckRecord[], kind: 'catalog' | 'archive')}
  {#if records.length === 0}
    <p>{$i18n.t('ui:runtime.noCheckHistory')}</p>
  {:else}
    <ul class="check-records">
      {#each records as check (check.instanceId + check.startedAt)}
        {@const label = kind === 'catalog' ? catalogCheckLabel(check.state) : archiveResults[check.state as keyof typeof archiveResults]}
        {@const detailed = kind === 'catalog' ? autoSync?.checks?.find(c => c.instanceId === check.instanceId && c.startedAt === check.startedAt) : undefined}
        {@const trigger = kind === 'archive' ? check.source : detailed?.trigger ?? (check.source === 'interval' ? 'unknown' : check.source)}
        <li>
          <time datetime={check.startedAt}>{historyTime.format(new Date(check.startedAt))}</time>
          <span aria-hidden="true"> → </span>
          <time datetime={check.finishedAt}>{historyTime.format(new Date(check.finishedAt))}</time>
          · {$i18n.t(checkSourceLabels[trigger] ?? checkSourceLabels.unknown)} · {label ? $i18n.t(label) : check.state}
          {#if check.commit}<code title={check.commit}>{check.commit.slice(0, 12)}</code>{/if}
          {#if check.version}<code>{check.version}</code>{/if}
          {#if check.errorCode}<code title={check.errorMessage}>{check.errorCode}</code>{/if}
          {#if kind === 'catalog' && (!detailed?.connection || detailed.connection !== autoSync?.connection)}
            <small>{$i18n.t('ui:sync.otherConnection')}</small>
          {/if}
          <small>{$i18n.t('ui:runtime.checkInstance')} <code>{check.instanceId}</code></small>
        </li>
      {/each}
    </ul>
  {/if}
{/snippet}

<section aria-labelledby="runtime-status-title">
  <div class="section-heading">
    <h2 id="runtime-status-title">{$i18n.t('ui:runtime.heading')}</h2>
    <button onclick={() => inspection++} disabled={inspecting}>{$i18n.t('ui:runtime.refresh')}</button>
  </div>
  <dl>
    <div>
      <dt>{$i18n.t('ui:runtime.login')}</dt>
      <dd>
        {inspecting ? $i18n.t('ui:runtime.checking') : $i18n.t(startupLabels[startup?.state ?? 'unavailable'])}
        {#if startup?.source === 'windows-tasks'}<small>{$i18n.t('ui:runtime.loginSource')}</small>{/if}
        {#if startup?.entries?.length}
          <ul>
            {#each startup.entries as entry (entry.name)}
              <li><code>{entry.name}</code> · {$i18n.t(startupLabels[entry.enabled ? 'enabled' : 'disabled'])}</li>
            {/each}
          </ul>
        {/if}
      </dd>
    </div>
    <div>
      <dt>{$i18n.t('ui:runtime.sync')}</dt>
      <dd>
        {#if autoSync?.state === 'disabled'}
          {$i18n.t('ui:runtime.loginDisabled')}
        {:else if autoSync}
          {$i18n.t('ui:runtime.syncInterval')}
          <CatalogCheckSummary activity={autoSync} />
        {:else}
          {$i18n.t('ui:runtime.unavailable')}
        {/if}
        <small><a href="#/catalog-sync">{$i18n.t('ui:runtime.syncDetails')}</a></small>
      </dd>
    </div>
    <div>
      <dt>{$i18n.t('ui:runtime.archive')}</dt>
      <dd>
        {#if !archive}
          {$i18n.t('ui:runtime.unavailable')}
        {:else if archive.state === 'unsupported'}
          {$i18n.t('ui:runtime.archiveUnsupported')}
        {:else if archive.state === 'disabled'}
          {$i18n.t('ui:runtime.loginDisabled')}
        {:else if archive.state === 'restart-required'}
          <span role="status">{$i18n.t('ui:runtime.restartRequired')}</span>
        {:else}
          {$i18n.t('ui:runtime.archiveInterval')}
          {#if archive.state === 'checking'}
            <small>{$i18n.t('ui:runtime.checking')}</small>
          {:else if archive.state === 'failed'}
            <small>{$i18n.t('ui:runtime.archiveFailed')}</small>
          {/if}
          {#if archive.nextCheckAt}
            <small>{$i18n.t('ui:runtime.nextCheck')} <time datetime={archive.nextCheckAt}>{format.format(new Date(archive.nextCheckAt))}</time></small>
          {/if}
        {/if}
      </dd>
    </div>
    {#if archive?.installedVersion}
      <div>
        <dt>{$i18n.t('ui:runtime.installedVersion')}</dt>
        <dd><code>{archive.installedVersion}</code><small>{$i18n.t('ui:runtime.runningVersion')} <code>{runningVersion}</code></small></dd>
      </div>
    {/if}
  </dl>
  {#if autoSync?.historyWriteFailed || archive?.historyWriteFailed}
    <p class="error" role="status">{$i18n.t('ui:runtime.checkHistoryWriteFailed')}</p>
  {/if}
  {#if timeline}
    {@const unobserved = expectedStages.filter((kind) => !timeline.stages?.some((stage) => stage.kind === kind))}
    <div class="login-timeline">
      <h3>
        {$i18n.t('ui:runtime.loginTimeline')}
        {#if lastStage} · {stageLabel(lastStage.kind)}{/if}
      </h3>
      {#if timeline.taskStartedAt}
        <p>
          {$i18n.t('ui:runtime.taskLastRun')}
          <time datetime={timeline.taskStartedAt}>{historyTime.format(new Date(timeline.taskStartedAt))}</time>
        </p>
      {/if}
      {#if timeline.runId}<p>{$i18n.t('ui:runtime.launchId')} <code>{timeline.runId}</code></p>{/if}
      {#if timeline.stages?.length}
        <ol class="check-records">
          {#each timeline.stages as stage}
            <li>
              <time datetime={stage.at}>{historyTime.format(new Date(stage.at))}</time>
              · {stageLabel(stage.kind)}
              {#if stage.pid}<code>PID {stage.pid}</code>{/if}
              {#if stage.exitCode !== undefined}<code>{$i18n.t('ui:runtime.launchExitCode')} {stage.exitCode}</code>{/if}
              {#if stage.state}
                {@const result = catalogCheckLabel(stage.state)}
                · {result ? $i18n.t(result) : stage.state}
              {/if}
              {#if stage.commit}<code title={stage.commit}>{stage.commit.slice(0, 12)}</code>{/if}
              {#if stage.errorCode}<code>{stage.errorCode}</code>{/if}
            </li>
          {/each}
        </ol>
      {/if}
      {#if unobserved.length}
        <p>{$i18n.t('ui:runtime.launchUnobserved')} {unobserved.map(stageLabel).join(' · ')}</p>
      {/if}
    </div>
  {/if}
  <details bind:open={showHistory}>
    <summary>{$i18n.t('ui:runtime.checkHistory')}</summary>
    {#if historyUnavailable}
      <p class="error" role="status">{$i18n.t('ui:runtime.unavailable')}</p>
    {:else if checks}
      <h3>{$i18n.t('ui:runtime.sync')}</h3>
      {@render checkList(checks.catalog, 'catalog')}
      <h3>{$i18n.t('ui:runtime.archive')}</h3>
      {@render checkList(checks.archive, 'archive')}
    {:else}
      <p role="status">{$i18n.t('ui:runtime.checking')}</p>
    {/if}
  </details>
</section>

<style>
  section { margin-block: .9rem; }
  dl { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 13rem), 1fr)); gap: .75rem; margin: .65rem 0; }
  dl > div { padding: .65rem .8rem; border: 1px solid var(--line); border-radius: .5rem; overflow-wrap: anywhere; }
  dt { font-weight: 600; }
  dd { margin: .35rem 0 0; }
  small { display: block; margin-top: .3rem; }
  ul { margin: .3rem 0 0; padding-inline-start: 1.1rem; }
  .check-records li { margin-bottom: .55rem; overflow-wrap: anywhere; }
</style>
