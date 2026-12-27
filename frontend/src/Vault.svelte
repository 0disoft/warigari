<script lang="ts">
  import LockKeyhole from '@lucide/svelte/icons/lock-keyhole';
  import { onMount } from 'svelte';
  import { manageVault, readVault, type VaultAction, type VaultMergePreview, type VaultMergeSide, type VaultStatus } from './api';
  import { i18n } from './i18n';
  import { feedback, renderFeedback, type Feedback } from './ui-text';

  let status = $state<VaultStatus | null>(null);
  let entries = $state<string[] | null>(null);
  let recoveryInput: HTMLInputElement | undefined = $state();
  let valueInput: HTMLInputElement | undefined = $state();
  let showRecovery = $state(false);
  let editor = $state<{ existing?: string } | null>(null);
  let entryName = $state('');
  let confirmation = $state<{ action: 'upload'; revision: string; namedEntryFormat: boolean } | { action: 'remove'; name: string } | { action: 'backup-download'; review: string } | null>(null);
  let review = $state<VaultMergePreview | null>(null);
  let choices = $state<Record<string, VaultMergeSide | undefined>>({});
  let backup = $state<string | undefined>();
  const mergeLabels = {
    unchanged: 'ui:vault.mergeUnchanged',
    added: 'ui:vault.mergeAdded',
    updated: 'ui:vault.mergeUpdated',
    deleted: 'ui:vault.mergeDeleted',
  } as const;
  let busy = $state(false);
  let needsCatalog = $state(false);
  let error = $state<Feedback>('');
  let message = $state<Feedback>('');
  const controller = new AbortController();

  onMount(() => {
    void loadStatus();
    return () => controller.abort();
  });

  function updateStatus(next: VaultStatus) {
    if (next.entryNames) entries = next.entryNames;
    else if (!next.initialized || next.outcome === 'locked' || (status && next.revision !== status.revision)) entries = null;
    status = next;
  }

  async function operate(work: () => Promise<void>) {
    if (busy) return;
    busy = true;
    error = '';
    message = '';
    try { await work(); }
    catch (cause) {
      if (!controller.signal.aborted) error = feedback('ui:vault.error', cause);
    } finally { busy = false; }
  }

  function loadStatus() {
    return operate(async () => {
      needsCatalog = false;
      const next = await readVault(controller.signal).catch(cause => {
        if (cause?.code !== 'USER_SELECTION_REQUIRED') throw cause;
        needsCatalog = true;
        return null;
      });
      if (!next) return;
      updateStatus(next);
      if (next.initialized && next.remembered) {
        updateStatus(await manageVault({ action: 'list' }, undefined, controller.signal));
      }
    });
  }

  function apply(action: VaultAction) {
    return operate(async () => {
      const recovery = recoveryInput?.value;
      if (recoveryInput) recoveryInput.value = '';
      const next = await manageVault(action, recovery, controller.signal);
      updateStatus(next);
      review = next.merge ?? null;
      choices = {};
      backup = next.encryptedBackup;
      if (action.action === 'add' || action.action === 'update' || action.action === 'remove') {
        editor = null;
        message = feedback('ui:vault.saved');
      } else if (action.action === 'upload') message = feedback('ui:vault.uploaded');
      else if (action.action === 'download') message = feedback('ui:vault.downloaded');
      else if (action.action === 'merge') message = feedback('ui:vault.merged');
    });
  }

  function edit(existing?: string) {
    editor = { existing };
    entryName = existing ?? '';
    if (valueInput) valueInput.value = '';
    confirmation = null;
  }

  function save(event: SubmitEvent) {
    event.preventDefault();
    if (!editor || !status?.revision || busy) return;
    const value = valueInput?.value ?? '';
    if (valueInput) valueInput.value = '';
    const revision = status.revision;
    if (!editor.existing) {
      void apply({ action: 'add', name: entryName, value, revision });
    } else if (entryName !== editor.existing || value !== '') {
      void apply({ action: 'update', name: editor.existing, newName: entryName, ...(value === '' ? {} : { value }), revision });
    }
  }

  function confirmAction() {
    if (!confirmation) return;
    const selected = confirmation;
    confirmation = null;
    if (selected.action === 'upload') {
      void apply({ action: 'upload', confirmed: true, revision: selected.revision });
    } else if (selected.action === 'backup-download') {
      void apply({ action: 'download', keepBackup: true, confirmed: true, review: selected.review });
    } else if (status?.revision) {
      void apply({ action: 'remove', name: selected.name, revision: status.revision, confirmed: true });
    }
  }

  function applyMerge() {
    if (!review?.available) return;
    const selected: Record<string, VaultMergeSide> = {};
    for (const entry of review.entries ?? []) {
      if (!entry.conflict) continue;
      const side = choices[entry.name];
      if (!side) return;
      selected[entry.name] = side;
    }
    void apply({ action: 'merge', confirmed: true, review: review.review, choices: selected });
  }

  function reviewUpload() {
    if (status?.revision) {
      confirmation = { action: 'upload', revision: status.revision, namedEntryFormat: status.namedEntryFormat ?? true };
    }
  }
</script>

<section class="workspace-section vault" aria-label={$i18n.t('ui:vault.title')}>
  {#if status}
    <div class="vault-scope">
      <LockKeyhole size={30} color="var(--accent-edge)" aria-hidden="true" />
      <code>{status.scope}</code>
      {#if status.localChanges}<span>{$i18n.t('ui:vault.unpublished')}</span>{/if}
    </div>
    {#if !status.initialized}
      <p class="section-copy">{$i18n.t('ui:vault.initialize')} <code>warigari vault init</code></p>
    {/if}
    {#if status.remembered && !showRecovery}
      <div><button type="button" disabled={busy} onclick={() => showRecovery = true}>{$i18n.t('ui:vault.useRecovery')}</button></div>
    {/if}
    {#if !status.remembered || showRecovery}
      <label class="form-field recovery">
        <span>{$i18n.t('ui:vault.recovery')}</span>
        <input type="password" bind:this={recoveryInput} autocomplete="off" spellcheck="false" maxlength="43" />
      </label>
    {/if}
    <div class="vault-actions">
      {#if status.initialized}
        <button type="button" disabled={busy} onclick={() => apply({ action: 'list' })}>{$i18n.t('ui:vault.loadEntries')}</button>
        {#if status.remembered}
          <button type="button" disabled={busy} onclick={() => apply({ action: 'lock' })}>{$i18n.t('ui:vault.forget')}</button>
        {:else if status.canRemember}
          <button type="button" disabled={busy} onclick={() => apply({ action: 'unlock' })}>{$i18n.t('ui:vault.remember')}</button>
        {/if}
      {/if}
      <button type="button" disabled={busy} onclick={() => apply({ action: 'download' })}>{$i18n.t('ui:vault.download')}</button>
      {#if status.initialized}
        <button type="button" disabled={busy || !status.localChanges} onclick={() => { confirmation = null; void apply({ action: 'merge-preview' }); }}>{$i18n.t('ui:vault.reviewMerge')}</button>
        <button type="button" disabled={busy || !status.localChanges || !status.revision} onclick={reviewUpload}>{$i18n.t('ui:vault.upload')}</button>
      {/if}
    </div>
  {:else}
    <div class="vault-entry">
    {#if needsCatalog}
      <div class="vault-connect" role="status">
        <h2>{$i18n.t('ui:overview.connectCatalog')}</h2>
        <p>{$i18n.t('ui:vault.connectHint')}</p>
        <a class="button-link primary-button" href="#/catalog-sync">{$i18n.t('ui:app.catalogSync')}</a>
      </div>
    {/if}
    <button type="button" disabled={busy} onclick={loadStatus}>{$i18n.t('ui:vault.refresh')}</button>
    </div>
  {/if}

  {#if error}<p class="error" role="alert">{renderFeedback($i18n, error)}</p>{/if}
  {#if message}<p role="status">{renderFeedback($i18n, message)}</p>{/if}

  {#if backup}<p>{$i18n.t('ui:vault.encryptedBackup', { name: backup })}</p>{/if}

  {#if review}
    <div class="vault-panel" role="group" aria-label={$i18n.t('ui:vault.reviewMerge')}>
      {#if review.available}
        <p>{$i18n.t('ui:vault.mergeHelp')}</p>
        {#if review.entries?.length}
          <ul class="vault-entries">
            {#each review.entries as entry (entry.name)}
              <li>
                <div>
                  <code>{entry.name}</code>
                  <div>{$i18n.t('ui:vault.mergeSides', { local: $i18n.t(mergeLabels[entry.local]), remote: $i18n.t(mergeLabels[entry.remote]) })}</div>
                </div>
                {#if entry.conflict}
                  <select aria-label={$i18n.t('ui:vault.chooseSide', { name: entry.name })} bind:value={choices[entry.name]} disabled={busy}>
                    <option value={undefined}>{$i18n.t('ui:vault.choose')}</option>
                    <option value="local">{$i18n.t('ui:vault.keepLocal')}</option>
                    <option value="remote">{$i18n.t('ui:vault.keepRemote')}</option>
                  </select>
                {/if}
              </li>
            {/each}
          </ul>
        {/if}
        <div><button type="button" disabled={busy || review.entries?.some(entry => entry.conflict && !choices[entry.name])} onclick={applyMerge}>{$i18n.t('ui:vault.applyMerge')}</button></div>
      {:else}
        <p>{$i18n.t('ui:vault.mergeUnavailable')}</p>
        <div><button type="button" disabled={busy} onclick={() => { if (review) confirmation = { action: 'backup-download', review: review.review }; }}>{$i18n.t('ui:vault.backupDownload')}</button></div>
      {/if}
    </div>
  {/if}

  {#if confirmation}
    <div class="vault-panel" role="group" aria-label={$i18n.t('ui:vault.confirm')}>
      {#if confirmation.action === 'upload'}
        <p>{$i18n.t('ui:vault.confirmUpload')}</p>
      {:else if confirmation.action === 'remove'}
        <p>{$i18n.t('ui:vault.confirmRemove', { name: confirmation.name })}</p>
      {:else}
        <p>{$i18n.t('ui:vault.confirmBackupDownload')}</p>
      {/if}
      {#if confirmation.action === 'upload' && confirmation.namedEntryFormat}
        <p>{$i18n.t('ui:vault.namedEntryCompatibility')}</p>
      {/if}
      <div class="vault-actions">
        <button type="button" disabled={busy} onclick={confirmAction}>{$i18n.t('ui:vault.confirm')}</button>
        <button type="button" onclick={() => confirmation = null}>{$i18n.t('ui:vault.cancel')}</button>
      </div>
    </div>
  {/if}

  {#if entries !== null}
    <div class="section-heading">
      <h2>{$i18n.t('ui:vault.entries')}</h2>
      <button type="button" disabled={busy} onclick={() => edit()}>{$i18n.t('ui:vault.add')}</button>
    </div>
    {#if entries.length === 0}<p class="section-copy">{$i18n.t('ui:vault.empty')}</p>{/if}
    {#if entries.length > 0}
      <ul class="vault-entries">
        {#each entries as name (name)}
          <li>
            <code>{name}</code>
            <div class="vault-actions">
              <button type="button" disabled={busy} onclick={() => edit(name)}>{$i18n.t('ui:vault.edit')}</button>
              <button type="button" disabled={busy} onclick={() => { editor = null; confirmation = { action: 'remove', name }; }}>
                {$i18n.t('ui:vault.remove')}
              </button>
            </div>
          </li>
        {/each}
      </ul>
    {/if}
  {/if}

  {#if entries !== null && editor}
    <form class="vault-panel" aria-label={editor.existing ? $i18n.t('ui:vault.edit') : $i18n.t('ui:vault.add')} onsubmit={save}>
      <label class="form-field">
        <span>{$i18n.t('ui:vault.name')}</span>
        <input bind:value={entryName} required pattern={'[A-Z_][A-Z0-9_]{0,63}'} maxlength="64" autocomplete="off" spellcheck="false" placeholder="SERVICE_API_TOKEN" />
      </label>
      <label class="form-field">
        <span>{editor.existing ? $i18n.t('ui:vault.optionalValue') : $i18n.t('ui:vault.value')}</span>
        <input type="password" bind:this={valueInput} required={!editor.existing} maxlength="2048" autocomplete="new-password" spellcheck="false" />
      </label>
      <div class="vault-actions">
        <button type="submit" disabled={busy}>{$i18n.t('ui:vault.save')}</button>
        <button type="button" onclick={() => editor = null}>{$i18n.t('ui:vault.cancel')}</button>
      </div>
    </form>
  {/if}
</section>

<style>
  .vault { display: grid; gap: 1rem; }
  .vault-scope, .vault-actions, .vault-entries li { display: flex; flex-wrap: wrap; align-items: center; gap: .6rem; }
  .vault-scope code, .vault-entries code { overflow-wrap: anywhere; }
  .vault-scope span { color: var(--muted); }
  .vault-panel { display: grid; gap: .8rem; max-width: 34rem; }
  .recovery { max-width: 24rem; }
  .vault-entries { padding: 0; margin: 0; list-style: none; }
  .vault-entries li { justify-content: space-between; padding: .55rem 0; border-bottom: 1px solid var(--line); }
</style>
