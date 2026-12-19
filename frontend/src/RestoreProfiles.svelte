<script lang="ts">
  import PinComparison from './PinComparison.svelte';
  import NetworkLimit from './NetworkLimit.svelte';
  import EnvironmentPanel from './EnvironmentPanel.svelte';
  import { onDestroy } from 'svelte';
  import { applyRestoreProfile, command, type ProfileRestoreOverview, type RestorePlacement } from './api';
  import RestoreReviewSummary from './RestoreReviewSummary.svelte';
  import RestorePreviousAttempt from './RestorePreviousAttempt.svelte';
  import { i18n } from './i18n';

  type Pin = { placementId: string; role: 'origin' | 'upstream'; commit: string };
  type Revision = { revision: string; name: string; entries: Pin[] };
  type Profile = { id: string; revisions: Revision[] };
  type Row = Pin & {
    workspaceId?: string; path?: string; remote?: string; action: 'reuse' | 'bind' | 'clone' | 'conflict';
    problem?: { message: string };
  };
  type Run = { networkLimit?: number; preparedSources?: number; packBytes?: number; jobId: string; items: (Row & { state: 'pending' | 'running' | 'reused' | 'succeeded' | 'blocked' | 'failed' | 'interrupted' })[] };
  type Change = { profile: Profile; review: string };
  let { workspaces }: { workspaces: { id: string; name: string }[] } = $props();

  const controller = new AbortController();
  onDestroy(() => controller.abort());
  let available = $state<boolean>();
  type Session = { profileId: string; revision: string; name: string; createdAt: string; branches: Record<string, string> };
  let sessions = $state<Session[]>([]);
  let profiles = $state<Profile[]>([]);
  let selection = $state('');
  let favorites = $state<string[]>([]);
  let recent = $state<string[]>([]);
  try {
    const values: unknown = JSON.parse(localStorage.getItem('warigari.recentProfiles') ?? '[]');
    if (Array.isArray(values)) recent = values.filter(v => typeof v === 'string').slice(0, 5);
  } catch { /* Optional on this device. */ }
  const favoriteKey = 'warigari.favoriteProfiles';
  try {
    const saved: unknown = JSON.parse(localStorage.getItem(favoriteKey) ?? '[]');
    if (Array.isArray(saved)) favorites = saved.filter(v => typeof v === 'string').slice(0, 128);
  } catch { /* Browser storage can be disabled. */ }
  function toggleFavorite(id: string) {
    favorites = favorites.includes(id) ? favorites.filter(v => v !== id) : [id, ...favorites].slice(0, 128);
    try { localStorage.setItem(favoriteKey, JSON.stringify(favorites)); } catch { /* Keep in memory. */ }
  }
  let name = $state('');
  let workspace = $state('');
  let file = $state<File>();
  let useSaved = $state(false);
  let append = $state(false);
  let rollback = $state('');
  let busy = $state(false);
  let error = $state('');
  let edit = $state<{ change: Change; args: Record<string, unknown> }>();
  let review = $state<ProfileRestoreOverview>();
  let remainingOnly = $state(false);
  let progress = $state<Run>();
  let jobId = $state('');
  let networkLimit = $state(2);
  const active = $derived(profiles.find(profile => profile.id === selection));
  let differencesOnly = $state(false);
  function differs(row: RestorePlacement) {
    const checkout = row.checkouts?.[0];
    return row.state !== 'connected' || row.comparison?.relation !== 'same' ||
      checkout?.dirty !== false || (!!row.savedBranch && row.savedBranch !== checkout.branch);
  }
  const differences = $derived(review?.rows.filter(differs) ?? []);
  const names = $derived(new Map(workspaces.map(ws => [ws.id, ws.name])));
  const ready = $derived(review?.rows.some(row => row.state === 'bind' || row.state === 'clone') &&
    !review.rows.some(row => row.next.kind === 'wait-for-restore' || row.next.kind === 'review-recovery'));
  const stateLabels = {
    connected: 'ui:restoreProfiles.action.reuse',
    bind: 'ui:restoreProfiles.action.bind',
    clone: 'ui:restoreProfiles.action.clone',
    attention: 'ui:restoreProfiles.action.conflict',
  } as const;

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
    sessions = [];
    if (available && profiles.length) {
      try {
        sessions = (await command<{ sessions: Session[] }>('session.list', {}, undefined, 'execute', controller.signal)).sessions;
      } catch (cause) {
        if (!controller.signal.aborted) error = cause instanceof Error ? cause.message : String(cause);
      }
    }
  }

  function choose(id: string) {
    selection = id;
    if (id) {
      recent = [id, ...recent.filter(key => key !== id)].slice(0, 5);
      try { localStorage.setItem('warigari.recentProfiles', JSON.stringify(recent)); } catch { /* Optional. */ }
    }
    name = profiles.find(profile => profile.id === id)?.revisions.at(-1)?.name ?? '';
    review = edit = undefined;
    remainingOnly = false;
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

  function inspect(remaining = false) {
    return perform(async () => {
      differencesOnly = false;
      remainingOnly = remaining;
      review = await command<ProfileRestoreOverview>('profile.restore-overview', { profileId: selection }, undefined, 'execute', controller.signal);
    });
  }

  function restore() {
    const approved = review;
    if (!approved || !ready) return;
    review = undefined;
    return perform(async () => {
      const poll = new AbortController();
      let timer: ReturnType<typeof setInterval> | undefined;
      try {
        const outcome = await applyRestoreProfile<Run>(approved.profileId, approved.review, id => {
          jobId = id;
          timer = setInterval(async () => {
            try {
              const state = await command<Run>('profile.progress', { jobId: id }, undefined, 'execute', poll.signal);
              if (!poll.signal.aborted) progress = state;
            } catch { /* Progress may not be recorded yet. */ }
          }, 2500);
        }, controller.signal, networkLimit);
        if (outcome.data?.jobId) progress = outcome.data;
        if (!outcome.ok) error = outcome.errors.map(problem => problem.message).join(' ');
      } finally { clearInterval(timer); poll.abort(); }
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
    {#if sessions.length}
      <h3>{$i18n.t('ui:handoff.sessions')}</h3>
      <div class="profile-controls">
        {#each sessions as item (item.profileId)}
          <button type="button" disabled={busy} onclick={() => { choose(item.profileId); void inspect(); }}>
            {item.name} · {new Date(item.createdAt).toLocaleString()}
          </button>
        {/each}
      </div>
    {/if}
    <label>
      {$i18n.t('ui:restoreProfiles.profile')}
      <select value={selection} onchange={event => choose(event.currentTarget.value)} disabled={busy}>
        <option value="">{$i18n.t('ui:restoreProfiles.newProfile')}</option>
        {#each [...profiles].sort((a,b) => Number(favorites.includes(b.id)) - Number(favorites.includes(a.id))) as profile (profile.id)}
          <option value={profile.id}>{favorites.includes(profile.id) ? '★ ' : ''}{profile.revisions.at(-1)?.name}</option>
        {/each}
      </select>
    </label>
    {#if recent.some(id => profiles.some(p => p.id === id))}
      <div class="profile-controls">{$i18n.t('ui:restoreProfiles.recent')}
        {#each recent as id}
          {@const profile = profiles.find(p => p.id === id)}
          {#if profile}<button type="button" disabled={busy || id === selection} onclick={() => choose(id)}>{profile.revisions.at(-1)?.name}</button>{/if}
        {/each}
      </div>
    {/if}
    {#if active}
      <div class="profile-controls">
        <button type="button" aria-pressed={favorites.includes(selection)} onclick={() => toggleFavorite(selection)}>{favorites.includes(selection) ? '★' : '☆'} {$i18n.t('ui:restoreProfiles.favorite')}</button>
        <button type="button" disabled={busy} onclick={() => inspect()}>{$i18n.t('ui:restoreProfiles.reviewRestore')}</button>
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
        <RestoreReviewSummary rows={review.rows} bind:remainingOnly />
        {#if review.sessionProblem}<p role="alert">{review.sessionProblem.message}</p>{/if}
        {#if review.rows.some(row => row.comparison)}
          <label><input type="checkbox" bind:checked={differencesOnly} onchange={() => remainingOnly = false} />
            {$i18n.t('ui:pinComparison.differences')} ({differences.length})</label>
        {/if}
        <ul class="preview-list">
          {#each (differencesOnly ? differences : review.rows).filter(row => !remainingOnly || row.state !== 'connected') as row (row.key)}
            <li>
              <strong>{$i18n.t(row.next.kind === 'wait-for-restore' ? 'ui:restoreBatch.waitInProgress'
                : row.next.kind === 'review-recovery' ? 'ui:restoreBatch.reviewRecovery' : stateLabels[row.state])}</strong>
              {names.get(row.workspaceId ?? '') ?? ''} <code>{row.path ?? row.key}</code>
              · {row.remote ?? row.role}
              {#if row.origin && row.origin !== row.remote}<code>{row.origin}</code>{/if}
              <PinComparison {row} />
              {#if row.problem}<p>{row.problem.message}</p>{/if}
              <RestorePreviousAttempt {row} />
            </li>
          {/each}
        </ul>
        <NetworkLimit bind:limit={networkLimit} disabled={busy} />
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
        <p>{$i18n.t('ui:batch.done')} {progress.items.filter(i => i.state === 'succeeded' || i.state === 'reused').length} / {progress.items.length}
          {#if progress.networkLimit} · {$i18n.t('ui:batch.network')} {progress.networkLimit}
            · {$i18n.t('ui:batch.prepared')} {progress.preparedSources ?? 0}
            · {$i18n.t('ui:batch.bytes')} {progress.packBytes ?? 0}
          {/if}
        </p>
        <button type="button" disabled={busy} onclick={() => inspect(true)}>{$i18n.t('ui:restoreProgress.review')}</button>
        <ul class="preview-list">
          {#each progress.items as item (item.placementId)}
            <li><strong>{$i18n.t(`ui:restoreProfiles.state.${item.state}`)}</strong> <code>{item.path ?? item.placementId}</code>
              {#if item.problem}<p>{item.problem.message}</p>{/if}
            </li>
          {/each}
        </ul>
        {#each [...new Set(progress.items.map(item => item.workspaceId))] as id}
          {#if id}<strong>{names.get(id)}</strong><EnvironmentPanel workspaceId={id} profileId={selection} disabled={busy} />{/if}
        {/each}
      </section>
    {/if}
  {/if}
</details>

<style>
  .restore-profiles { margin-block-end: 1rem; }
  .profile-controls { display: flex; flex-wrap: wrap; align-items: end; gap: 0.75rem; margin-block: 0.75rem; }
</style>
