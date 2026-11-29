<script lang="ts">
  import { readArchiveUpdate, readLoginStartup, type ArchiveUpdateActivity, type AutoSyncActivity, type LoginStartupStatus } from './api';
  import { i18n } from './i18n';

  let { active, autoSync, runningVersion }: { active: boolean; autoSync: AutoSyncActivity | null; runningVersion: string } = $props();
  let archive = $state<ArchiveUpdateActivity | null>(null);
  let startup = $state<LoginStartupStatus | null>(null);
  let inspecting = $state(false);
  let inspection = $state(0);
  const format = $derived(new Intl.DateTimeFormat($i18n.locale, { dateStyle: 'short', timeStyle: 'short' }));
  const startupLabels = {
    enabled: 'ui:runtime.loginEnabled',
    disabled: 'ui:runtime.loginDisabled',
    multiple: 'ui:runtime.loginMultiple',
    'not-found': 'ui:runtime.loginNotFound',
    unavailable: 'ui:runtime.unavailable'
  } as const;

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
</script>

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
</section>

<style>
  section { margin-block: .9rem; }
  dl { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 13rem), 1fr)); gap: .75rem; margin: .65rem 0; }
  dl > div { padding: .65rem .8rem; border: 1px solid var(--line); border-radius: .5rem; overflow-wrap: anywhere; }
  dt { font-weight: 600; }
  dd { margin: .35rem 0 0; }
  small { display: block; margin-top: .3rem; }
  ul { margin: .3rem 0 0; padding-inline-start: 1.1rem; }
</style>
