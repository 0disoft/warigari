<script lang="ts">
  import { i18n } from './i18n';
  import { feedback, renderFeedback, type Feedback } from './ui-text';
  import { onMount } from 'svelte';
  import { command } from './api';

  type Status = {
    installedVersion: string;
    latestVersion: string | null;
    state: 'available' | 'current' | 'ahead' | 'unpublished' | 'prerelease-only';
  };
  let { installed, packaged, archiveUpdates, implementedCommands, availableVersion = $bindable(null) }: {
    installed: string;
    packaged: boolean;
    archiveUpdates: boolean;
    implementedCommands: string[];
    availableVersion: string | null;
  } = $props();
  let observation = $state<Status | null>(null);
  let error = $state<Feedback>('');
  let busy = $state(false);
  let controller: AbortController | undefined;
  const states = {
    current: 'ui:updates.current',
    ahead: 'ui:updates.ahead',
    unpublished: 'ui:updates.unpublished',
    'prerelease-only': 'ui:updates.prerelease'
  } as const;

  async function check() {
    busy = true;
    error = '';
    observation = null;
    availableVersion = null;
    controller = new AbortController();
    try {
      observation = await command<Status>('update.status', {}, undefined, 'execute', controller.signal);
      if (observation.state === 'available') availableVersion = observation.latestVersion;
    } catch (cause) {
      error = feedback('ui:updates.error', cause);
    } finally {
      busy = false;
    }
  }

  onMount(() => {
    if (packaged) void check();
    return () => controller?.abort();
  });
</script>

<section id="updates" class="diagnostics-updates" aria-labelledby="updates-title">
  <div class="section-heading">
    <h2 id="updates-title">{$i18n.t('ui:updates.heading')}</h2>
    <button onclick={check} disabled={busy}>{busy ? $i18n.t('ui:updates.checking') : $i18n.t('ui:updates.check')}</button>
  </div>
  <p class="runtime-meta">{$i18n.t('ui:updates.installed')} <strong data-testid="app-version">{installed}</strong></p>
  <dl class="runtime-meta">
    <div>
      <dt>{$i18n.t('ui:updates.namedVaultEntries')}</dt>
      <dd>{$i18n.t(implementedCommands.includes('vault.add') ? 'ui:updates.supported' : 'ui:updates.unsupported')}</dd>
    </div>
    <div>
      <dt>{$i18n.t('ui:updates.localCheckoutRemoval')}</dt>
      <dd>{$i18n.t(implementedCommands.includes('repo.remove-checkout') ? 'ui:updates.supported' : 'ui:updates.unsupported')}</dd>
    </div>
  </dl>
  {#if error}
    <p class="error" role="alert">{renderFeedback($i18n, error)}</p>
  {:else if observation?.state === 'available' && observation.latestVersion}
    <p class="section-copy" role="status">{$i18n.t('ui:updates.available', { latestVersion: observation.latestVersion })}</p>
    {#if packaged}
      <p class="section-copy">{$i18n.t('ui:updates.upgradePrefix')} <code>wrgr upgrade --yes</code> {$i18n.t('ui:updates.upgradeSuffix')}</p>
    {:else if archiveUpdates}
      <p class="section-copy">{$i18n.t('ui:updates.archiveUpgrade')}</p>
    {:else}
      <p class="section-copy">{$i18n.t('ui:updates.directUpgrade')}</p>
    {/if}
  {:else if observation && observation.state !== 'available'}
    <p class="section-copy" role="status">{$i18n.t(states[observation.state])}</p>
  {:else if !busy}
    <p class="section-copy">{$i18n.t('ui:updates.notChecked')}</p>
  {/if}
</section>
