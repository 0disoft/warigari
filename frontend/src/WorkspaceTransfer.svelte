<script lang="ts">
  import { onDestroy, untrack } from 'svelte';
  import { exportWorkspace, exportWorkspaceBundle, importWorkspace, importWorkspaceBundle, type WorkspaceBundleReview, type Workspace, type WorkspaceImportReview, type WorkspaceTransferDocument } from './api';
  import { refreshWorkbench } from './changes';
  import { i18n } from './i18n';
  import { feedback, renderFeedback, type Feedback } from './ui-text';
  import GitLabTransfer from './GitLabTransfer.svelte';

  let { workspaces, onrestoreBundle, rehearsalImport = $bindable(), catalogMappings = false }: {
    workspaces: Workspace[];
    onrestoreBundle: (workspaceId: string, source: File) => void;
    catalogMappings?: boolean;
    rehearsalImport?: { source: File };
  } = $props();
  let visible = $state(false);
  let chosen = $state('');
  let selected = $derived(workspaces.find(item => item.id === chosen) ?? workspaces[0]);
  let scope = $state('');
  let document = $state<WorkspaceTransferDocument | null>(null);
  let files = $state<FileList>();
  const file = $derived(files?.[0]);
  let review = $state<WorkspaceImportReview | null>(null);
  let bundleFile = $state<File>();
  let bundleReview = $state<WorkspaceBundleReview | null>(null);
  let pinTransport = $state<'https' | 'ssh'>('https');
  let pins = $state<string[]>([]);
  let mappings = $state<string[]>([]);
  const repositoryList = $derived.by(() => {
    const workspace = document?.catalog.workspaces[0];
    if (!workspace?.placements) return workspace?.repositories ?? [];
    const sources = new Map(document?.catalog.sources?.map(source => [source.id, source.origin]));
    return workspace.placements.map(placement => {
      const origin = sources.get(placement.sourceId);
      return { ...placement, github: origin?.provider === 'github' ? origin : null };
    });
  });
  const bundleRepositories = $derived.by(() => {
    if (!scope || !document) return repositoryList;
    const paths = new Map(categoryOptions(document).map(category => [category.id, category.path]));
    const category = paths.get(scope);
    return repositoryList.filter(repo => {
      const path = repo.categoryId ? paths.get(repo.categoryId) : undefined;
      return !!path && !!category && (path === category || path.startsWith(category + '/'));
    });
  });
  let busy = $state(false);
  let error = $state<Feedback>('');
  const controller = new AbortController();
  onDestroy(() => controller.abort());
  const conflictLabels = {
    id: 'ui:transfer.idConflict', path: 'ui:transfer.pathConflict', 'workspace-name': 'ui:transfer.nameConflict',
  } as const;

  $effect(() => {
    const workspace = selected?.id;
    if (!visible || !workspace) return;
    const request = new AbortController();
    if (untrack(() => document?.catalog.workspaces[0]?.id) !== workspace) {
      scope = '';
      pins = [];
      mappings = [];
      document = null;
    }
    void exportWorkspace(workspace, '', request.signal).then(value => {
      if (!request.signal.aborted) document = value;
    }).catch(cause => {
      if (!request.signal.aborted) error = feedback('ui:transfer.error', cause);
    });
    return () => request.abort();
  });

  $effect(() => {
    const incoming = rehearsalImport;
    if (!incoming || busy) return;
    rehearsalImport = undefined;
    visible = true;
    const transfer = new DataTransfer();
    transfer.items.add(incoming.source);
    files = transfer.files;
    review = null;
    bundleReview = null;
    untrack(() => { void inspect(); });
  });

  function categoryOptions(value: WorkspaceTransferDocument) {
    const categories = value.catalog.workspaces[0]?.categories ?? [];
    const byID = new Map(categories.map(item => [item.id, item]));
    const paths = new Map<string, string>();
    function label(id: string): string {
      const known = paths.get(id);
      if (known !== undefined) return known;
      const item = byID.get(id);
      if (!item) return '';
      const full = item.parentId ? label(item.parentId) + '/' + item.name : item.name;
      paths.set(id, full);
      return full;
    }
    return categories.map(item => ({ id: item.id, path: label(item.id) })).sort((a, b) => a.path.localeCompare(b.path));
  }

  async function perform(work: () => Promise<void>) {
    if (busy) return;
    busy = true;
    error = '';
    try { await work(); }
    catch (cause) {
      if (!controller.signal.aborted) error = feedback('ui:transfer.error', cause);
    } finally { busy = false; }
  }

  function download(bundle = false) {
    if (!selected || !document) return;
    const workspace = selected;
    return perform(async () => {
      const transfer = bundle
        ? await exportWorkspaceBundle({ workspaceId: workspace.id, categoryId: scope || undefined,
          repositoryIds: pins, gitLabRepositoryIds: mappings, transport: pins.length ? pinTransport : undefined }, controller.signal)
        : await exportWorkspace(workspace.id, scope, controller.signal);
      const url = URL.createObjectURL(new Blob([JSON.stringify(transfer, null, 2) + '\n'], { type: 'application/json' }));
      const link = window.document.createElement('a');
      link.href = url;
      link.download = (bundle ? 'warigari-bundle-' : 'warigari-') + workspace.id + '.json';
      link.click();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
    });
  }

  function inspect(apply = false) {
    const source = file;
    const expected = apply ? review?.review : undefined;
    if (!source || (apply && !expected)) return;
    return perform(async () => {
      if (source.size > 8 * 1024 * 1024) {
        error = feedback('ui:transfer.tooLarge');
        return;
      }
      // Select the adapter by the document's versioned format. Both adapters
      // validate the whole file again before they can apply it.
      if (!apply) {
        const value = JSON.parse(await source.text());
        bundleFile = value?.format === 'warigari.workspace-bundle' ? source : undefined;
      }
      if (bundleFile === source) {
        bundleReview = await importWorkspaceBundle<WorkspaceBundleReview>(source, 'structure', expected, [], controller.signal);
        review = bundleReview;
      } else {
        bundleReview = null;
        review = await importWorkspace(source, expected, controller.signal);
      }
      const next = review;
      if (next.applied) refreshWorkbench();
    });
  }
</script>

<details bind:open={visible} class="transfer">
  <summary>{$i18n.t('ui:transfer.title')}</summary>
  <div class="transfer-controls">
    {#if workspaces.length}
      <label class="form-field">
        <span>{$i18n.t('ui:restore.workspace')}</span>
        <select value={selected?.id} onchange={event => chosen = event.currentTarget.value} disabled={busy}>
          {#each workspaces as item (item.id)}<option value={item.id}>{item.name}</option>{/each}
        </select>
      </label>
      <label class="form-field">
        <span>{$i18n.t('ui:transfer.scope')}</span>
        <select bind:value={scope} onchange={() => { pins = []; mappings = []; }} disabled={busy || !document}>
          <option value="">{$i18n.t('ui:transfer.all')}</option>
          {#if document}
            {#each categoryOptions(document) as item (item.id)}<option value={item.id}>{item.path}</option>{/each}
          {/if}
        </select>
      </label>
      <button type="button" onclick={() => download()} disabled={busy || !document}>{$i18n.t('ui:transfer.export')}</button>
    {/if}
  </div>
  {#if selected && document}
    <details>
      <summary>{$i18n.t('ui:bundle.export')}</summary>
      <div class="transfer-controls">
        <label class="form-field">
          <span>{$i18n.t('ui:bundle.pins')}</span>
          <select multiple bind:value={pins} disabled={busy} size={Math.min(5, bundleRepositories.length + 1)}>
            {#each bundleRepositories as repo (repo.id)}
              <option value={repo.id}>{repo.directoryName}</option>
            {/each}
          </select>
        </label>
        {#if pins.length}
          <label class="form-field">
            <span>{$i18n.t('ui:capture.transport')}</span>
            <select bind:value={pinTransport} disabled={busy}>
              <option value="https">HTTPS</option>
              <option value="ssh">SSH</option>
            </select>
          </label>
        {/if}
        {#if bundleRepositories.some(repo => !repo.github)}
          <label class="form-field">
            <span>{$i18n.t('ui:gitlabTransfer.exportSelection')}</span>
            <select multiple bind:value={mappings} disabled={busy} size={Math.min(5, bundleRepositories.length + 1)}>
              {#each bundleRepositories.filter(repo => !repo.github) as repo (repo.id)}
                <option value={repo.id}>{repo.directoryName}</option>
              {/each}
            </select>
          </label>
        {/if}
        <button type="button" onclick={() => download(true)} disabled={busy || pins.length > 128 || mappings.length > 128}>
          {$i18n.t('ui:bundle.export')}
        </button>
      </div>
    </details>
  {/if}
  <div class="transfer-controls">
    <label class="form-field">
      <span>{$i18n.t('ui:transfer.file')}</span>
      <input type="file" accept=".json,application/json" disabled={busy} bind:files onchange={() => { review = null; bundleFile = undefined; bundleReview = null; error = ''; }} />
    </label>
    <button type="button" onclick={() => inspect()} disabled={busy || !file}>{$i18n.t('ui:transfer.preview')}</button>
  </div>
  {#if error}<p role="alert" class="error">{renderFeedback($i18n, error)}</p>{/if}
  {#if review}
    <section class="transfer-review" aria-label={$i18n.t('ui:transfer.preview')}>
      <strong>{review.workspaceName}</strong>
      {#if bundleReview}
        <p>{$i18n.t('ui:bundle.counts', { pins: bundleReview.pins, mappings: bundleReview.mappings })}</p>
        <p>{$i18n.t('ui:bundle.steps')}</p>
      {/if}
      {#if review.applied}
        <p role="status">{$i18n.t('ui:transfer.imported')}</p>
        {#if bundleFile && bundleReview?.mappings}
          {#key bundleFile}
            <GitLabTransfer workspaceId={review.workspaceId} repositories={[]} source={bundleFile} />
          {/key}
        {/if}
        <a href={'#/catalog-sync?' + new URLSearchParams({ restore: '', offline: '', workspace: review.workspaceId })}
          onclick={() => { if (bundleFile && bundleReview?.pins && review) onrestoreBundle(review.workspaceId, bundleFile); }}>{$i18n.t('ui:transfer.reviewProjects')}</a>
      {:else}
        <p>{$i18n.t('ui:transfer.counts', { categories: review.categories, repositories: review.repositories })}</p>
        {#if review.conflicts.length}
          <ul>
            {#each review.conflicts as conflict}
              <li><strong>{conflict.path}</strong> · {$i18n.t(conflictLabels[conflict.code])} <code>{conflict.existingId}</code></li>
            {/each}
          </ul>
        {:else}
          <p>{$i18n.t('ui:transfer.scopeHint')}</p>
          <button type="button" onclick={() => inspect(true)} disabled={busy}>{$i18n.t('ui:transfer.apply')}</button>
        {/if}
      {/if}
    </section>
  {/if}
  {#if selected && catalogMappings}
    {#key selected.id}
      <GitLabTransfer workspaceId={selected.id} repositories={[]} catalog />
    {/key}
  {/if}
  {#if selected && document?.catalog.workspaces[0]?.id === selected.id}
    {#key selected.id}
      <GitLabTransfer workspaceId={selected.id} repositories={repositoryList} />
    {/key}
  {/if}
</details>

<style>
  .transfer { margin-block: .75rem; }
  .transfer-controls { display: flex; flex-wrap: wrap; align-items: end; gap: .65rem; margin-block: .65rem; }
  .transfer-review { padding: .75rem; border: 1px solid var(--line); overflow-wrap: anywhere; }
</style>
