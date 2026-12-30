<script lang="ts">
  import { onDestroy } from 'svelte';
  import { command, type RestorePlacement } from './api';
  import { setupLabels } from './ui-text';
  import { i18n } from './i18n';
  import RestorePlacementRow from './RestorePlacementRow.svelte';

  const states = ['matched', 'mismatched', 'unlinked', 'excluded', 'unverified'] as const;
  type State = NonNullable<RestorePlacement['handoffState']>;
  type Snapshot = { profileId: string; pins: { revision: string; name: string } };
  type Result = {
    sessionProblem?: {message: string};
    rows: (RestorePlacement & { handoffState: State })[];
    handoff: { counts: Record<State, number>; snapshot: Snapshot; batchId: string;
      localProfile: boolean; setupId?: string; setupState?: keyof typeof setupLabels };
  };
  let { sessions, profiles, setup, busy, onreview }: {
    sessions: { profileId: string; revision: string; name: string }[];
    profiles: string[];
    setup?: { setupId: string; batches?: { profileId?: string; profileRevision?: string }[] };
    busy: boolean;
    onreview?: (id: string) => void;
  } = $props();
  const choices = $derived([...new Set([...profiles, ...(setup?.batches ?? []).flatMap(b => b.profileId ? [b.profileId] : [])])]);

  let result = $state.raw<Result>();
  let error = $state('');
  let pending = $state(false);
  const controller = new AbortController();
  onDestroy(() => controller.abort());

  async function compare(id: string, file?: File) {
    if (busy || pending) return;
    result = undefined;
    pending = true;
    error = '';
    try {
      let snapshot: Snapshot | undefined;
      if (file) {
        if (file.size > 2 ** 21) throw new Error($i18n.t('ui:compare.invalid'));
        snapshot = JSON.parse(await file.text());
        if (!snapshot?.profileId || !snapshot.pins?.revision) throw new Error($i18n.t('ui:compare.invalid'));
        id = snapshot.profileId;
      }
      const batch = setup?.batches?.find(b => b.profileId === id && b.profileRevision);
      const profileRevision = snapshot?.pins.revision ?? batch?.profileRevision ?? sessions.find(s => s.profileId === id)?.revision;
      const setupId = batch && batch.profileRevision === profileRevision ? setup?.setupId : undefined;
      result = await command<Result>('profile.restore-overview',
        { compare: true, profileId: id, profileRevision, setupId, snapshot }, undefined, 'execute', controller.signal);
    } catch (cause) {
      error = cause instanceof SyntaxError ? $i18n.t('ui:compare.invalid') : cause instanceof Error ? cause.message : String(cause);
    } finally { pending = false; }
  }

  function download(data: Snapshot) {
    const link = document.createElement('a');
    link.download = 'handoff-' + data.profileId + '.json';
    link.href = URL.createObjectURL(new Blob([JSON.stringify(data)], { type: 'application/json' }));
    link.click();
    setTimeout(() => URL.revokeObjectURL(link.href), 1000);
  }
</script>

<section class="session-comparison" aria-busy={pending}>
  <h3>{$i18n.t('ui:compare.title')}</h3>
  <p>{$i18n.t('ui:compare.hint')}</p>
  {#each choices as id}
    <button disabled={busy || pending} onclick={() => compare(id)}>{$i18n.t('ui:compare.title')} · {sessions.find(s => s.profileId === id)?.name ?? id}</button>
  {/each}
  <label>{$i18n.t('ui:compare.open')}
    <input type="file" accept=".json" disabled={busy || pending} onchange={event => {
      const file = event.currentTarget.files?.[0];
      event.currentTarget.value = '';
      if (file) void compare('', file);
    }} />
  </label>
  {#if error}<p role="alert">{error}</p>{/if}
  {#if result}
    {@const data = result.handoff}
    {@const snap = data.snapshot}
    <h4>{snap.pins.name}</h4>
    <div class="counts">
      {#each states as state}<span class:attention={data.counts[state] > 0 && (state === 'mismatched' || state === 'unverified')}>{$i18n.t(`ui:compare.${state}`)} <strong>{data.counts[state]}</strong></span>{/each}
    </div>
    <div class="evidence">
      <p><code>{snap.profileId} · {snap.pins.revision}</code></p>
      <p>{$i18n.t('ui:batch.group')} <code>{data.batchId}</code></p>
      {#if result.sessionProblem}<p role="alert">{result.sessionProblem.message}</p>{/if}
      {#if data.setupId && data.setupState}<p><code>{data.setupId}</code> · {$i18n.t(setupLabels[data.setupState])}</p>{/if}
    </div>
    <button onclick={() => download(snap)}>{$i18n.t('ui:compare.download')}</button>
    {#if data.counts.excluded}
      <p>{$i18n.t('ui:devicePolicy.hint')}</p>
    {/if}
    {#if data.localProfile && onreview && !data.counts.excluded}
      <button disabled={busy} onclick={() => onreview?.(snap.profileId)}>{$i18n.t('ui:restoreProfiles.reviewRestore')}</button>
    {:else if !data.counts.excluded && result.rows.some(row => row.next.kind !== 'attention' || row.handoffState !== 'unlinked')}
      <a href="#/catalog-sync?restore">{$i18n.t('ui:restore.project')}</a>
    {/if}
    {#each result.rows as row}
      <article>
        <strong>{$i18n.t(`ui:compare.${row.handoffState}`)}</strong>
        <RestorePlacementRow {row} profile />
      </article>
    {/each}
  {/if}
</section>

<style>
  section, code, button { overflow-wrap: anywhere; white-space: normal; }
  label { display: grid; gap: .35rem; margin-block: .75rem; }
  input { min-width: 0; max-width: 100%; }
  h4 { margin-block: 1.5rem .5rem; font-size: 1.15rem; }
  .evidence { color: var(--text-muted); margin-block: .75rem; }
  .evidence code { padding: 0; background: none; font-size: var(--text-small); }
  .evidence p { margin-block: .25rem; }
  .attention { color: var(--danger); }
  article:first-of-type { margin-top: 1rem; }
  .counts { display: flex; flex-wrap: wrap; gap: .5rem 1.25rem; margin-block: 1rem; }
  article { display: grid; grid-template-columns: minmax(7rem, 20%) minmax(0, 1fr); border-top: 1px solid var(--line); padding-block: .85rem; }
  @media(max-width: 40rem) { article { grid-template-columns: minmax(0, 1fr); } }
</style>
