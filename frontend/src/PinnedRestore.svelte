<script lang="ts">
  import { command, importWorkspaceBundle, type RestorePlacement, type WorkspaceRestoreOverview } from './api';
  import RestoreReviewSummary from './RestoreReviewSummary.svelte';
  import RestorePreviousAttempt from './RestorePreviousAttempt.svelte';
  import { i18n } from './i18n';
  import { refreshWorkbench } from './changes';
  import { feedback, renderFeedback, type Feedback } from './ui-text';

  interface Entry {
    repositoryId?: string;
    path: string;
    remote: string;
    revision: string;
    transport?: 'https' | 'ssh';
  }
  interface Manifest {
    format: string;
    schemaVersion: number;
    entries: Entry[];
  }
  interface CaptureReport {
    manifest: Manifest;
    projects: { repositoryId: string; path?: string; state: 'verified' | 'unverified'; problem?: { message: string } }[];
  }
  interface ReposReview {
    review: string;
    applied: boolean;
    repositories: number;
    categories: number;
    existing: number;
    conflicts: { path: string; reason: 'category-at-path' | 'different-remote' | 'repository-at-parent' }[];
    manifest: Manifest | null;
  }
  let repos = $state<{ document: string; review: ReposReview } | null>(null);
  const conflictLabels = {
    'category-at-path': 'ui:pin.reposCategoryAtPath',
    'different-remote': 'ui:pin.reposRemoteConflict',
    'repository-at-parent': 'ui:pin.reposRepositoryParent'
  } as const;

  let { workspaceId, selected, disabled, bundle, generation, onplan, onclear, onimport }: {
    workspaceId: string;
    selected: string[];
    disabled: boolean;
    bundle?: File;
    generation: number;
    onplan: (command: string, args: Record<string, unknown>, evidence: Pick<WorkspaceRestoreOverview, 'catalogRevision' | 'localStateRevision'>) => void;
    onclear: () => void;
    onimport: () => Promise<void>;
  } = $props();
  let file = $state<File>();
  let captureTransport = $state<'https' | 'ssh'>('https');
  let captureReport = $state<CaptureReport | null>(null);
  let captureFilter = $derived(JSON.stringify([selected, captureTransport]));

  $effect(() => { if (captureFilter) captureReport = null; });
  let review = $state<WorkspaceRestoreOverview | null>(null);
  let remainingOnly = $state(false);
  let reviewedManifest: unknown;
  let alternateNames = $state<Record<string, string>>({});
  let waiting = $state(false);
  let detailsOpen = $state(false);
  let previousBundle: File | undefined;
  let previousGeneration = -1;
  let error = $state<Feedback>('');
  const labels = {
    reuse: 'ui:pin.reuse', bind: 'ui:pin.bind', clone: 'ui:pin.clone',
    'revision-conflict': 'ui:pin.conflict', 'identity-conflict': 'ui:pin.identity',
    'missing-entry': 'ui:pin.missing', 'placement-review': 'ui:pin.pathConflict',
    'unverified-revision': 'ui:pin.unverified'
  } as const;

  $effect(() => {
    const source = bundle;
    const current = generation;
    if (source === previousBundle && current === previousGeneration) return;
    const changed = current !== previousGeneration;
    const newBundle = source !== previousBundle;
    previousBundle = source;
    previousGeneration = current;
    if (source && (newBundle || !reviewedManifest)) {
      detailsOpen = true;
      void inspectBundle(source);
    } else if (changed && reviewedManifest) {
      void perform(() => reviewManifest(reviewedManifest));
    }
  });

  async function perform(work: () => Promise<void>) {
    waiting = true;
    error = '';
    try {
      await work();
    } catch (cause) {
      error = feedback('ui:pin.error', cause);
    } finally {
      waiting = false;
    }
  }

  function download(data: string, filename: string, type: string) {
    const url = URL.createObjectURL(new Blob([data], { type }));
    const link = document.createElement('a');
    link.href = url;
    link.download = filename;
    link.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  function capture() {
    return perform(async () => {
      const filter = captureFilter;
      const report = await command<CaptureReport>('workspace.restore-capture', {
        repositoryIds: selected, transport: captureTransport
      }, workspaceId);
      if (filter === captureFilter) captureReport = report;
    });
  }

  function exportRepos() {
    return perform(async () => {
      const result = await command<{ document: string }>('workspace.repos-export', { repositoryIds: selected }, workspaceId);
      download(result.document, 'warigari.repos', 'text/yaml');
    });
  }

  async function reviewManifest(manifest: unknown) {
    const body = { manifest };
    if (new TextEncoder().encode(JSON.stringify(body)).length > 60 * 1024) {
      error = feedback('ui:transfer.tooLarge');
      return;
    }
    review = await command<WorkspaceRestoreOverview>('workspace.restore-overview', body, workspaceId);
    reviewedManifest = manifest;
  }

  function inspectBundle(source: File) {
    return perform(async () => {
      review = await importWorkspaceBundle<WorkspaceRestoreOverview>(source, 'checkout-overview');
    });
  }

  function inspect(source: File) {
    onclear();
    review = null;
    reviewedManifest = undefined;
    remainingOnly = false;
    repos = null;
    alternateNames = {};
    return perform(async () => {
      if (source.size > 60 * 1024) {
        error = feedback('ui:transfer.tooLarge');
        return;
      }
      const document = await source.text();
      if (source.name.toLowerCase().endsWith('.repos')) {
        if (source.size > 48 * 1024 || new TextEncoder().encode(JSON.stringify({ document })).length > 60 * 1024) {
          error = feedback('ui:transfer.tooLarge');
          return;
        }
        const review = await command<ReposReview>('workspace.repos-import', { document }, workspaceId, 'plan');
        repos = { document, review };
      } else {
        await reviewManifest(JSON.parse(document));
      }
    });
  }

  function importRepos(current: NonNullable<typeof repos>) {
    return perform(async () => {
      const { document } = current;
      const review = await command<ReposReview>('workspace.repos-import', { document, review: current.review.review }, workspaceId);
      repos = { document, review };
      if (review.applied) {
        // The next clone plan must be based on the newly imported metadata.
        await onimport();
        refreshWorkbench();
      }
      if (review.manifest) await reviewManifest(review.manifest);
    });
  }

  function clone(row: RestorePlacement, name?: string) {
    if (!review || !row.repositoryId) return;
    onplan('repo.clone', {
      repositoryIds: [row.repositoryId],
      expectedRemote: row.remote,
      ...(row.transport ? { transport: row.transport } : {}),
      ...(row.revision ? { checkoutRevision: row.revision } : {}),
      ...(name ? { alternateName: name } : {})
    }, review);
  }
</script>

<details class="restore-pins" bind:open={detailsOpen}>
  <summary>{$i18n.t('ui:pin.title')}</summary>
  <p>{$i18n.t('ui:pin.hint')}</p>
  <label class="form-field">
    <span>{$i18n.t('ui:capture.transport')}</span>
    <select bind:value={captureTransport} disabled={disabled || waiting}>
      <option value="https">HTTPS</option>
      <option value="ssh">SSH</option>
    </select>
  </label>
  <button disabled={disabled || waiting || selected.length === 0 || selected.length > 128} onclick={capture}>
    {$i18n.t('ui:capture.verify')}
  </button>
  {#if captureReport}
    {@const result = captureReport}
    <ul class="pin-rows">
      {#each result.projects as project (project.repositoryId)}
        <li>
          <code>{project.path ?? project.repositoryId}</code>
          <p>{$i18n.t(project.state === 'verified' ? 'ui:capture.verified' : 'ui:capture.unverified')}</p>
          {#if project.problem}<p class="error">{project.problem.message}</p>{/if}
        </li>
      {/each}
    </ul>
    {#if result.manifest.entries.length}
      <button disabled={disabled || waiting} onclick={() => download(
        JSON.stringify(result.manifest, null, 2) + '\n', 'warigari-restore.json', 'application/json'
      )}>{$i18n.t('ui:pin.capture')}</button>
    {/if}
  {/if}
  <button disabled={disabled || waiting || selected.length === 0 || selected.length > 128} onclick={exportRepos}>
    {$i18n.t('ui:pin.exportRepos')}
  </button>
  <label class="form-field">
    <span>{$i18n.t('ui:pin.file')}</span>
    <input type="file" accept=".json,.repos,application/json" disabled={disabled || waiting}
      onchange={event => { file = event.currentTarget.files?.[0]; review = null; reviewedManifest = undefined; repos = null; onclear(); }} />
  </label>
  <button disabled={disabled || waiting || !(file ?? bundle)} onclick={() => file ? inspect(file) : bundle && inspectBundle(bundle)}>{$i18n.t('ui:pin.preview')}</button>
  {#if error}<p role="alert" class="error">{renderFeedback($i18n, error)}</p>{/if}
  {#if repos}
    {@const { repositories, categories, existing, conflicts, applied, manifest } = repos.review}
    <p role="status">{$i18n.t('ui:pin.reposSummary', { repositories, categories, existing })}</p>
    {#if conflicts.length}
      <ul class="pin-rows">
        {#each conflicts as conflict (conflict.path)}
          <li><code>{conflict.path}</code> · {$i18n.t(conflictLabels[conflict.reason])}</li>
        {/each}
      </ul>
    {:else if applied}
      <p role="status">{$i18n.t('ui:pin.reposApplied')}</p>
    {:else}
      {#if manifest}
        <ul class="pin-rows">
          {#each manifest.entries as entry (entry.path)}
            <li><code>{entry.path}</code> · {entry.remote} · {entry.revision || $i18n.t('ui:pin.defaultRevision')}</li>
          {/each}
        </ul>
      {/if}
      <button disabled={disabled || waiting} onclick={() => repos && importRepos(repos)}>{$i18n.t('ui:pin.reposApply')}</button>
    {/if}
  {/if}
  {#if review}
    {@const evidence = review}
    <RestoreReviewSummary rows={evidence.rows} bind:remainingOnly />
    <ul class="pin-rows">
      {#each evidence.rows.filter(row => !remainingOnly || row.state !== 'connected') as row (row.key)}
        {@const next = row.next}
        {@const label = row.reason && Object.hasOwn(labels, row.reason) ? labels[row.reason as keyof typeof labels] : 'ui:restore.reviewState'}
        <li>
          <strong>{row.path ?? row.key}</strong>
          <code class="root-path">{row.revision || $i18n.t('ui:pin.defaultRevision')}</code>
          <p>{$i18n.t(next?.kind === 'wait-for-restore' ? 'ui:restoreBatch.waitInProgress'
            : next?.kind === 'review-recovery' ? 'ui:restoreBatch.reviewRecovery'
            : next?.kind === 'connected' ? (row.revision ? 'ui:pin.reuse' : 'ui:pin.reuseDefault') : label)}</p>
          {#if row.actualPath}<code class="root-path">{row.actualPath} {row.currentHead}</code>{/if}
          <RestorePreviousAttempt {row} />
          {#if next?.kind === 'choose-checkout'}
            {#each row.checkouts ?? [] as checkout (checkout.relativePath)}
              <button disabled={disabled || waiting} onclick={() => onplan('repo.bind', {
                repositoryId: row.repositoryId, relativePath: checkout.relativePath,
                expectedDirectoryIdentity: checkout.directoryIdentity, expectedRemote: row.remote,
                ...(row.revision ? { expectedCommit: row.revision } : {})
              }, evidence)}>{$i18n.t('ui:pin.previewBind', { path: checkout.relativePath })}</button>
            {/each}
          {/if}
          {#if next?.kind === 'preview-clone' || (next?.kind === 'review-placement' && row.canClone)}
            <button disabled={disabled || waiting} onclick={() => clone(row)}>{$i18n.t('ui:pin.previewClone')}</button>
          {/if}
          {#if next?.alternativeClone}
            <label class="form-field">
              <span>{$i18n.t('ui:pin.alternateName')}</span>
              <input bind:value={alternateNames[row.key]} oninput={() => onclear()} disabled={disabled || waiting} />
            </label>
            <button disabled={disabled || waiting || !alternateNames[row.key]?.trim()} onclick={() => clone(row, alternateNames[row.key].trim())}>
              {$i18n.t('ui:pin.previewAlternate')}
            </button>
          {/if}
        </li>
      {/each}
    </ul>
  {/if}
</details>

<style>
  .restore-pins { margin-block: .8rem; }
  .form-field { margin-block: .7rem; }
  .pin-rows { padding-inline-start: 1.25rem; }
  .pin-rows li { padding-block: .7rem; border-bottom: 1px solid var(--line); }
  .root-path { display: block; margin-block: .25rem; overflow-wrap: anywhere; }
</style>
