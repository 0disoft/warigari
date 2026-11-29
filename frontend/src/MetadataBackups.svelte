<script lang="ts">
  import { tick } from 'svelte';
  import { command } from './api';
  import { i18n } from './i18n';
  import { feedback, renderFeedback, type Feedback } from './ui-text';

  interface Backup { id: string; workspaces: number; savedAt: string }
  interface Review { backupId: string; currentDigest: string | null; workspaceCount: number }

  let { active = true, focused = false, onrestored }: {
    active?: boolean;
    focused?: boolean;
    onrestored?: () => Promise<void>;
  } = $props();
  const prefix = $props.id();
  let heading: HTMLHeadingElement;
  let backups = $state<Backup[] | null>(null);
  let backupId = $state('');
  let review = $state<Review | null>(null);
  let error = $state<Feedback>('');
  let restored = $state(false);
  let busy = $state(false);
  const format = $derived(new Intl.DateTimeFormat($i18n.locale, { dateStyle: 'medium', timeStyle: 'short' }));

  async function load(signal?: AbortSignal) {
    const data = await command<{ backups: Backup[] }>('storage.backups', {}, undefined, 'execute', signal);
    if (signal?.aborted) return;
    backups = data.backups;
    if (!backups.some(backup => backup.id === backupId)) {
      backupId = '';
      review = null;
    }
  }

  async function run(task: () => Promise<void>) {
    if (busy) return;
    busy = true;
    error = '';
    try { await task(); }
    catch (cause) { error = feedback('ui:workspaces.error', cause); }
    finally { busy = false; }
  }

  $effect(() => {
    if (!active) return;
    const controller = new AbortController();
    void (async () => {
      try { await load(controller.signal); }
      catch (cause) {
        if (!controller.signal.aborted) error = feedback('ui:workspaces.error', cause);
      }
    })();
    return () => controller.abort();
  });

  $effect(() => {
    if (active && focused) void tick().then(() => { if (active && focused) heading?.focus(); });
  });

  function preview() {
    return run(async () => {
      review = null;
      restored = false;
      review = await command<Review>('storage.restore', { backupId }, undefined, 'dry-run');
    });
  }

  function restore() {
    const reviewed = review;
    if (!reviewed) return;
    return run(async () => {
      review = null;
      await command('storage.restore', { backupId: reviewed.backupId, expectedCurrentDigest: reviewed.currentDigest });
      restored = true;
      if (onrestored) await onrestored();
      else await load();
    });
  }
</script>

<section class="metadata-backups" aria-labelledby={prefix + '-heading'}>
  <div class="section-heading">
    <h2 id={prefix + '-heading'} bind:this={heading} tabindex="-1">{$i18n.t('ui:operations.metadataBackups')}</h2>
    <button onclick={() => run(() => load())} disabled={busy}>{$i18n.t('ui:operations.refreshBackups')}</button>
  </div>
  {#if error}<p class="error" role="alert">{renderFeedback($i18n, error)}</p>{/if}
  {#if restored && !onrestored}<p role="status">{$i18n.t('ui:workspaces.restored')}</p>{/if}
  {#if backups?.length}
    <div class="workspace-actions">
      <div class="form-field">
        <label for={prefix + '-backup'}>{$i18n.t('ui:workspaces.backup')}</label>
        <select id={prefix + '-backup'} bind:value={backupId} onchange={() => { review = null; restored = false; }} disabled={busy}>
          <option value="">{$i18n.t('ui:workspaces.chooseBackup')}</option>
          {#each backups as backup (backup.id)}
            <option value={backup.id}>{$i18n.t('ui:workspaces.backupSummary', {
              savedAt: format.format(new Date(backup.savedAt)), workspaces: backup.workspaces, id: backup.id
            })}</option>
          {/each}
        </select>
      </div>
      <button onclick={preview} disabled={busy || !backupId}>{$i18n.t('ui:workspaces.previewRecovery')}</button>
    </div>
  {:else if backups}
    <p class="section-copy">{$i18n.t('ui:operations.noBackups')}</p>
  {/if}
  {#if review}
    <section class="plan-preview" aria-labelledby={prefix + '-review'}>
      <h3 id={prefix + '-review'}>{$i18n.t('ui:workspaces.confirmRecovery')}</h3>
      <p>{$i18n.t('ui:workspaces.recoveryHint', { workspaceCount: review.workspaceCount })}</p>
      <p class="root-path">{review.backupId}</p>
      <div class="workspace-actions">
        <button class="primary-button" onclick={restore} disabled={busy}>{$i18n.t('ui:workspaces.restore')}</button>
        <button onclick={() => review = null} disabled={busy}>{$i18n.t('ui:projects.closePreview')}</button>
      </div>
    </section>
  {/if}
</section>

<style>
  .metadata-backups { margin-block: 1rem; }
  .workspace-actions { align-items: end; }
  .form-field { min-width: min(19rem, 100%); max-width: 100%; }
</style>
