<script lang="ts">
  import CatalogCheckSummary from './CatalogCheckSummary.svelte';
  import CommitReference from './CommitReference.svelte';
  import { saveCatalogAutoUpload, type AutoSyncActivity, type CatalogAutomationIssue, type SyncStatus } from './api';
  import { i18n } from './i18n';
  import { feedback, renderFeedback, type Feedback } from './ui-text';

  let { autoSync, connected, showHistory, transferTime }: {
    autoSync: AutoSyncActivity | null;
    connected: NonNullable<SyncStatus['configuration']>;
    showHistory: () => void;
    transferTime: Intl.DateTimeFormat;
  } = $props();
  let autoUploadSaving = $state(false);
  let autoUploadError = $state<Feedback>('');
  let autoUploadSaved = $state<{ connection: string; enabled: boolean } | null>(null);
  const autoUpload = $derived(autoSync?.upload);
  const autoUploadEnabled = $derived(autoUploadSaved && autoUploadSaved.connection === autoUpload?.connection
    ? autoUploadSaved.enabled : autoUpload?.enabled === true);
  $effect(() => {
    if (autoUploadSaved && (autoUploadSaved.connection !== autoUpload?.connection || autoUploadSaved.enabled === autoUpload?.enabled)) {
      autoUploadSaved = null;
    }
  });

  async function changeAutomaticUpload() {
    if (!autoUpload?.connection || autoUploadSaving) return;
    autoUploadSaving = true;
    autoUploadError = '';
    try {
      autoUploadSaved = await saveCatalogAutoUpload(autoUpload.connection, !autoUploadEnabled);
    } catch (cause) {
      autoUploadError = feedback('ui:sync.autoUploadSaveFailed', cause);
    } finally {
      autoUploadSaving = false;
    }
  }
</script>

{#snippet automationRecovery(issue: CatalogAutomationIssue)}
  {#if issue.operationId && issue.recovery}
    <p class="sync-copy">{$i18n.t(issue.recovery.phase === 'local-accepted' ? 'ui:sync.metadataAccepted' : `ui:sync.recovery.${issue.recovery.phase}`)} <code>{issue.operationId}</code></p>
    <button type="button" onclick={showHistory}>{$i18n.t('ui:sync.transferHistory')}</button>
  {/if}
{/snippet}

<div class="automation">
  <div>
    {#if autoSync?.state === 'disabled'}
      <p class="sync-copy">{$i18n.t('ui:sync.autoDisabled')}</p>
    {:else if autoSync}
      <p class="sync-copy">{$i18n.t('ui:sync.autoEnabled')}</p>
      {#if autoSync.state === 'conflict'}
        <p class="sync-notice error" role="status">{$i18n.t('ui:sync.autoConflict')}</p>
      {:else if autoSync.state === 'failed'}
        <p class="sync-notice error" role="status">{$i18n.t('ui:sync.autoFailed')}</p>
      {:else if autoSync.state === 'applied'}
        <p class="sync-notice success-message" role="status">{$i18n.t('ui:sync.autoApplied')}</p>
      {/if}
      <CatalogCheckSummary activity={autoSync} />
      {@render automationRecovery(autoSync)}
    {/if}
  </div>
  {#if autoUpload?.connection}
    <div class="sync-auto-upload">
      <label>
        <input type="checkbox" checked={autoUploadEnabled} disabled={autoUploadSaving}
          aria-describedby="catalog-auto-upload-help" onchange={(event) => {
            event.currentTarget.checked = autoUploadEnabled;
            void changeAutomaticUpload();
          }} />
        {$i18n.t('ui:sync.autoUploadLabel')}
      </label>
      <p id="catalog-auto-upload-help">{$i18n.t('ui:sync.autoUploadHint')}</p>
      {#if autoUploadError}
        <p class="error" role="alert">{renderFeedback($i18n, autoUploadError)}</p>
      {:else if autoUploadEnabled}
        <div role="status">
          {#if autoUpload.state === 'baseline-required'}
            <p>{$i18n.t('ui:sync.autoUploadBaseline')}</p>
          {:else if autoUpload.state === 'paused'}
            <p>{$i18n.t('ui:sync.autoUploadPaused')}</p>
          {:else if autoUpload.state === 'waiting'}
            <p>{$i18n.t('ui:sync.autoUploadWaiting')}</p>
          {:else if autoUpload.state === 'uploading'}
            <p>{$i18n.t('ui:sync.autoUploadSending')}</p>
          {:else if autoUpload.state === 'conflict'}
            <p class="error">{$i18n.t('ui:sync.autoUploadConflict')}</p>
          {:else if autoUpload.state === 'blocked'}
            <p class="error">{$i18n.t('ui:sync.checkBlocked')}</p>
          {:else if autoUpload.state === 'failed'}
            <p class="error">{$i18n.t('ui:sync.autoUploadFailed')}</p>
          {:else if autoUpload.state === 'uploaded' && autoUpload.commit}
            <p>{$i18n.t('ui:sync.autoUploadSent')} <CommitReference revision={'git:' + autoUpload.commit} repository={connected.repository} /></p>
          {:else if autoUpload.state === 'current' || autoUpload.state === 'idle'}
            <p>{$i18n.t('ui:sync.autoUploadCurrent')}</p>
          {/if}
          {#if autoUpload.errorCode}<p><code>{autoUpload.errorCode}</code></p>{/if}
          {#if autoUpload.nextAttemptAt}
            <p>{$i18n.t('ui:sync.nextUploadAttempt')} <time datetime={autoUpload.nextAttemptAt}>
              {transferTime.format(new Date(autoUpload.nextAttemptAt))}
            </time></p>
          {/if}
          {@render automationRecovery(autoUpload)}
        </div>
      {/if}
    </div>
  {/if}

</div>

<style>
  .automation { display: grid; gap: .25rem 2rem; margin: .75rem 0; font-size: var(--text-secondary); }
  @media (min-width: 68rem) { .automation:has(.sync-auto-upload) { grid-template-columns: 1.2fr 1fr; } }
  .automation > div { min-width: 0; overflow-wrap: anywhere; }

  button { min-height: 2.625rem; font-size: var(--text-body); }
  .sync-auto-upload { margin: 0; }
  .sync-auto-upload label { display: inline-flex; align-items: center; gap: 0.5rem; font-weight: 650; }
  .sync-auto-upload p { margin: 0.35rem 0; }
  .sync-auto-upload p:not(.error) { color: var(--text-muted); }
  .sync-copy { margin: 0; color: var(--text-muted); }
  .sync-notice { margin-block: 0 1rem; }
</style>
