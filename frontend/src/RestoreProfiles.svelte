<script lang="ts">
  import { onDestroy } from 'svelte';
  import { applyRestoreProfile, command } from './api';
  import { i18n } from './i18n';

  type Pin = { placementId: string; role: 'origin' | 'upstream'; commit: string };
  type Revision = { revision: string; name: string; entries: Pin[] };
  type Profile = { id: string; revisions: Revision[] };
  type Row = Pin & {
    workspaceId?: string; path?: string; remote?: string; action: 'reuse' | 'bind' | 'clone' | 'conflict';
    problem?: { message: string };
  };
  type Review = { profileId: string; review: string; rows: Row[] };
  type Run = { jobId: string; items: (Row & { state: 'pending' | 'running' | 'reused' | 'succeeded' | 'blocked' | 'failed' | 'interrupted' })[] };
  type Change = { profile: Profile; review: string };
  let { workspaces }: { workspaces: { id: string; name: string }[] } = $props();

  const controller = new AbortController();
  onDestroy(() => controller.abort());
  let available = $state<boolean>();
  let profiles = $state<Profile[]>([]);
  let selection = $state('');
  let name = $state('');
  let workspace = $state('');
  let file = $state<File>();
  let useSaved = $state(false);
  let append = $state(false);
  let rollback = $state('');
  let busy = $state(false);
  let error = $state('');
  let edit = $state<{ change: Change; args: Record<string, unknown> }>();
  let review = $state<Review>();
  let progress = $state<Run>();
  let jobId = $state('');
  const active = $derived(profiles.find(profile => profile.id === selection));
  const names = $derived(new Map(workspaces.map(ws => [ws.id, ws.name])));
  const ready = $derived(review?.rows.some(row => row.action === 'bind' || row.action === 'clone') ?? false);

  async function perform(action: () => Promise<void>) {
    if (busy) return;
    busy = true;
    error = '';
    try { await action(); }
    catch (cause) {
      if (!controller.signal.aborted) error = cause instanceof Error ? cause.message : String(cause);
    } finally { busy = false; }
  }

  async function refresh() {
    const result = await command<{ enabled: boolean; profiles: Profile[] }>('profile.list', {}, undefined, 'execute', controller.signal);
    available = result.enabled;
    profiles = result.profiles;
  }

  function choose(id: string) {
    selection = id;
    name = profiles.find(profile => profile.id === id)?.revisions.at(-1)?.name ?? '';
    review = edit = undefined;
    progress = undefined;
    jobId = '';
    rollback = '';
    append = false;
  }

  function previewChange(restore = false) {
    return perform(async () => {
      let args: Record<string, unknown>;
      if (restore) {
        args = { profileId: selection, rollback };
      } else {
        args = { name, ...(selection ? { profileId: selection, append } : {}) };
        if (useSaved) {
          Object.assign(args, { savedSelection: true, workspace });
        } else if (file) {
          if (file.size > 8 * 1024 * 1024) throw new Error($i18n.t('ui:restoreProfiles.fileLimit'));
          const value = JSON.parse(await file.text());
          if (Array.isArray(value)) args.entries = value;
          else if (value?.format === 'warigari.workspace-bundle') args.bundle = value;
          else Object.assign(args, { manifest: value, workspace });
        }
      }
      const change = await command<Change>('profile.save', args, undefined, 'plan', controller.signal);
      edit = { change, args };
    });
  }

  function save() {
    const preview = edit;
    if (!preview) return;
    return perform(async () => {
      const change = await command<Change>('profile.save', { ...preview.args, review: preview.change.review }, undefined, 'execute', controller.signal);
      await refresh();
      choose(change.profile.id);
    });
  }

  function inspect() {
    return perform(async () => {
      review = await command<Review>('profile.review', { profileId: selection }, undefined, 'execute', controller.signal);
    });
  }

  function restore() {
    const approved = review;
    if (!approved) return;
    review = undefined;
    return perform(async () => {
      const outcome = await applyRestoreProfile<Run>(approved.profileId, approved.review, id => jobId = id, controller.signal);
      if (outcome.data?.jobId) progress = outcome.data;
      if (!outcome.ok) error = outcome.errors.map(problem => problem.message).join(' ');
    });
  }

  function readProgress() {
    return perform(async () => {
      progress = await command<Run>('profile.progress', jobId ? { jobId } : { profileId: selection }, undefined, 'execute', controller.signal);
      jobId = progress.jobId;
    });
  }
</script>

<details class="preview restore-profiles" ontoggle={event => {
  if (event.currentTarget.open) void perform(refresh);
}}>
  <summary>{$i18n.t('ui:restoreProfiles.title')}</summary>
  {#if error}<p role="alert" class="sync-notice error">{error}</p>{/if}
  {#if available === false}
    <p>{$i18n.t('ui:restoreProfiles.requiresV2')}</p>
  {:else if available}
    <label>
      {$i18n.t('ui:restoreProfiles.profile')}
      <select value={selection} onchange={event => choose(event.currentTarget.value)} disabled={busy}>
        <option value="">{$i18n.t('ui:restoreProfiles.newProfile')}</option>
        {#each profiles as profile (profile.id)}
          <option value={profile.id}>{profile.revisions.at(-1)?.name}</option>
        {/each}
      </select>
    </label>
    {#if active}
      <div class="profile-controls">
        <button type="button" disabled={busy} onclick={inspect}>{$i18n.t('ui:restoreProfiles.reviewRestore')}</button>
        {#if active.revisions.length > 1}
          <label>
            {$i18n.t('ui:restoreProfiles.previousRevision')}
            <select bind:value={rollback} disabled={busy}>
              <option value="">{$i18n.t('ui:restoreProfiles.chooseRevision')}</option>
              {#each active.revisions.slice(0, -1).reverse() as revision (revision.revision)}
                <option value={revision.revision}>{revision.name} · {revision.revision.slice(7, 19)}</option>
              {/each}
            </select>
          </label>
          <button type="button" disabled={busy || !rollback} onclick={() => previewChange(true)}>{$i18n.t('ui:restoreProfiles.reviewRollback')}</button>
        {/if}
      </div>
    {/if}
    <details class="preview">
      <summary>{$i18n.t('ui:restoreProfiles.editProfile')}</summary>
      <div class="profile-controls">
        <label>{$i18n.t('ui:restoreProfiles.name')} <input bind:value={name} maxlength="160" disabled={busy} /></label>
        {#if active}
          <label><input type="checkbox" bind:checked={append} disabled={busy} /> {$i18n.t('ui:restoreProfiles.append')}</label>
        {/if}
        <label><input type="checkbox" bind:checked={useSaved} disabled={busy} /> {$i18n.t('ui:restoreProfiles.savedSelection')}</label>
        {#if !useSaved}
          <label>
            {$i18n.t('ui:restoreProfiles.file')}
            <input type="file" accept=".json,application/json" disabled={busy}
              onchange={event => file = event.currentTarget.files?.[0]} />
          </label>
        {/if}
        <label>
          {$i18n.t('ui:restoreProfiles.sourceWorkspace')}
          <select bind:value={workspace} disabled={busy}>
            <option value="">{$i18n.t('ui:restoreProfiles.chooseWorkspace')}</option>
            {#each workspaces as item (item.id)}<option value={item.id}>{item.name}</option>{/each}
          </select>
        </label>
        <button type="button" disabled={busy || !name.trim() || (useSaved ? !workspace : !file)}
          onclick={() => previewChange()}>{$i18n.t('ui:restoreProfiles.reviewSave')}</button>
      </div>
    </details>
    {#if edit}
      {@const next = edit.change.profile.revisions.at(-1)}
      <section class="preview" aria-label={$i18n.t('ui:restoreProfiles.reviewSave')}>
        <strong>{next?.name}</strong>
        <ul class="preview-list">
          {#each next?.entries ?? [] as pin (pin.placementId)}
            <li><code>{pin.placementId}</code> · {pin.role} · <code title={pin.commit}>{pin.commit.slice(0, 12)}</code></li>
          {/each}
        </ul>
        <button type="button" disabled={busy} onclick={save}>{$i18n.t('ui:restoreProfiles.save')}</button>
      </section>
    {/if}
    {#if review}
      <section class="preview" aria-label={$i18n.t('ui:restoreProfiles.reviewRestore')}>
        <ul class="preview-list">
          {#each review.rows as row (row.placementId)}
            <li>
              <strong>{$i18n.t(`ui:restoreProfiles.action.${row.action}`)}</strong>
              {names.get(row.workspaceId ?? '') ?? ''} <code>{row.path ?? row.placementId}</code>
              · {row.remote ?? row.role} · <code title={row.commit}>{row.commit.slice(0, 12)}</code>
              {#if row.problem}<p>{row.problem.message}</p>{/if}
            </li>
          {/each}
        </ul>
        <button class="primary-button" type="button" disabled={busy || !ready} onclick={restore}>{$i18n.t('ui:restoreProfiles.apply')}</button>
      </section>
    {/if}
    {#if active}
      <div class="profile-controls">
        {#if jobId}<code>{jobId}</code>{/if}
        <button type="button" disabled={busy} onclick={readProgress}>{$i18n.t('ui:restoreProfiles.progress')}</button>
      </div>
    {/if}
    {#if progress}
      <section class="preview" aria-label={$i18n.t('ui:restoreProfiles.progress')}>
        <ul class="preview-list">
          {#each progress.items as item (item.placementId)}
            <li><strong>{$i18n.t(`ui:restoreProfiles.state.${item.state}`)}</strong> <code>{item.path ?? item.placementId}</code>
              {#if item.problem}<p>{item.problem.message}</p>{/if}
            </li>
          {/each}
        </ul>
      </section>
    {/if}
  {/if}
</details>

<style>
  .restore-profiles { margin-block-end: 1rem; }
  .profile-controls { display: flex; flex-wrap: wrap; align-items: end; gap: 0.75rem; margin-block: 0.75rem; }
</style>
