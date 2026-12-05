<script lang="ts">
  import MetadataBackups from './MetadataBackups.svelte';
  import WorkspaceReadiness from './WorkspaceReadiness.svelte';
  import { onMount, tick } from 'svelte';
  import Folder from '@lucide/svelte/icons/folder';
  import FolderDown from '@lucide/svelte/icons/folder-down';
  import Plus from '@lucide/svelte/icons/plus';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import { command, type Workspace, type WorkspaceListing } from './api';
  import WorkspaceFolderField from './WorkspaceFolderField.svelte';
  import { watchChanges } from './changes';
  import { i18n } from './i18n';
  import { feedback, renderFeedback, type Feedback } from './ui-text';
  import { useToasts } from './toasts';

  type Action = 'workspace.create' | 'workspace.select' | 'workspace.set-root' | 'workspace.remove';
  type Editor = { kind: 'create' } | { kind: 'root'; workspaceId: string } | { kind: 'remove'; workspaceId: string };
  interface Preview {
    name?: string;
    root?: string;
    willChangeProjectFiles?: boolean;
    plan: { id: string; state: string; workspaceId: string };
  }
  interface Review { action: Action; data: Preview }

  const toasts = useToasts();
  let { listing = $bindable(null), active = false }: { listing: WorkspaceListing | null; active?: boolean } = $props();
  const primary = $derived(listing?.workspaces.find(workspace => workspace.id === listing?.activeWorkspaceId));
  const others = $derived(listing?.workspaces.filter(workspace => workspace.id !== primary?.id) ?? []);
  let busy = $state(false);
  let readError = $state<Feedback>('');
  let actionError = $state<Feedback>('');
  let actionTarget = $state<string | undefined>();
  let message = $state<Feedback>('');
  let editor = $state<Editor | null>(null);
  let name = $state('Default');
  let root = $state('');
  let reconcileRoot = $state(false);
  let removePolicy = $state<'keep-files' | 'quarantine'>('keep-files');
  let removeRisk = $state(false);
  let nameInput = $state<HTMLInputElement>();
  let rootInput = $state<HTMLInputElement>();
  let trigger: HTMLButtonElement | undefined;
  let review = $state<Review | null>(null);
  let refreshRequest = 0;
  const describe = (cause: unknown) => feedback('ui:workspaces.error', cause);

  async function readListing() {
    const request = ++refreshRequest;
    try {
      const next = await command<WorkspaceListing>('workspace.list');
      if (request !== refreshRequest) return;
      const editedId = editor?.kind === 'root' ? editor.workspaceId : null;
      if (editedId && !next.workspaces.some(workspace => workspace.id === editedId && workspace.root)) {
        editor = null;
        root = '';
        name = 'Default';
        invalidate();
      }
      listing = next;
      readError = '';
    } catch (cause) {
      if (request !== refreshRequest) return;
      listing = null;
      readError = describe(cause);
    }
  }

  export async function refresh(resetPlans = true) {
    if (!resetPlans) return readListing();
    if (busy) return;
    busy = true;
    actionError = '';
    review = null;
    try {
      await readListing();
    } finally {
      busy = false;
    }
  }

  function invalidate() {
    review = null;
    actionError = '';
  }

  async function edit(workspace: Workspace, button: HTMLButtonElement) {
    editor = { kind: 'root', workspaceId: workspace.id };
    reconcileRoot = false;
    root = workspace.root;
    trigger = button;
    invalidate();
    message = '';
    await tick();
    rootInput?.focus();
  }

  async function create(button: HTMLButtonElement) {
    editor = { kind: 'create' };
    name = listing?.workspaces.length ? '' : 'Default';
    root = '';
    trigger = button;
    invalidate();
    message = '';
    await tick();
    nameInput?.focus();
  }

  async function startRemove(workspace: Workspace, button: HTMLButtonElement) {
    editor = { kind: 'remove', workspaceId: workspace.id };
    removePolicy = 'keep-files';
    removeRisk = false;
    trigger = button;
    invalidate();
    message = '';
    await tick();
    document.getElementById('workspace-remove-title')?.focus();
  }

  async function copyRootPath(path: string) {
    try {
      await navigator.clipboard.writeText(path);
      toasts.completed('path.copy');
    } catch {
      actionError = feedback('ui:workspaces.error');
    }
  }

  async function closeEditor() {
    editor = null;
    invalidate();
    await tick();
    if (trigger?.isConnected) trigger.focus();
  }

  async function prepare(action: Action, args: Record<string, unknown>, workspaceId?: string) {
    if (busy) return;
    busy = true;
    invalidate();
    message = '';
    actionTarget = workspaceId;
    try {
      review = { action, data: await command<Preview>(action, args, workspaceId, 'plan') };
    } catch (cause) {
      actionError = describe(cause);
    } finally {
      busy = false;
    }
  }

  async function makeDefault(workspace: Workspace, button: HTMLButtonElement) {
    if (busy) return;
    editor = null;
    trigger = button;
    busy = true;
    invalidate();
    message = '';
    actionTarget = workspace.id;
    let applied = false;
    try {
      await command('workspace.select', {}, workspace.id, 'execute');
      await readListing();
      toasts.completed('workspace.default');
      applied = true;
    } catch (cause) {
      actionError = describe(cause);
    } finally {
      busy = false;
    }
    if (applied) {
      await tick();
      document.getElementById('default-workspace-title')?.focus();
    }
  }

  async function apply() {
    if (!review || review.data.plan.state !== 'ready' || busy) return;
    const { action, data } = review;
    busy = true;
    actionError = '';
    let applied = false;
    try {
      await command('plan.apply', { planId: data.plan.id }, data.plan.workspaceId);
      review = null;
      editor = null;
      name = listing?.workspaces.length ? '' : 'Default';
      root = '';
      await readListing();
      if (action === 'workspace.remove') {
        toasts.completed('workspace.remove');
      } else {
        message = feedback('ui:workspaces.saved');
      }
      applied = true;
    } catch (cause) {
      review = null;
      actionError = describe(cause);
    } finally {
      busy = false;
    }
    if (applied) {
      await tick();
      if (action === 'workspace.select' || !trigger?.isConnected) {
        document.getElementById('default-workspace-title')?.focus();
      } else {
        trigger.focus();
      }
    }
  }

  async function cancel() {
    if (!review || busy) return;
    const { action, data } = review;
    busy = true;
    actionError = '';
    try {
      await command('plan.cancel', { planId: data.plan.id });
      review = null;
    } catch (cause) {
      actionError = describe(cause);
    } finally {
      busy = false;
    }
    await tick();
    if (!review) {
      if (action === 'workspace.select') trigger?.focus();
      else rootInput?.focus();
    }
  }

  async function metadataRestored() {
    message = feedback('ui:workspaces.restored');
    await readListing();
  }

  onMount(() => { void refresh(); });
  onMount(() => watchChanges(() => refresh(false), () => busy, undefined, ['state']));
</script>

{#snippet restoreLink()}
  <a class="restore-link" href="#/catalog-sync?restore">
    <FolderDown size={18} strokeWidth={1.7} aria-hidden="true" />
    {$i18n.t('ui:workspaces.restoreLayout')}
  </a>
{/snippet}

{#snippet actionAlert()}
  {#if actionError}<p class="error" role="alert">{renderFeedback($i18n, actionError)}</p>{/if}
{/snippet}

{#snippet reviewPlan(chosen: Review, previous?: Workspace)}
  <section class="workspace-review" aria-labelledby="workspace-review-title">
    <h3 id="workspace-review-title" tabindex="-1">{$i18n.t('ui:workspaces.review')}</h3>
    {#if chosen.data.name ?? previous?.name}
      <p><strong>{chosen.data.name ?? previous?.name}</strong></p>
    {/if}
    {#if chosen.action === 'workspace.set-root' && previous}
      <dl class="review-paths">
        <div><dt>{$i18n.t('ui:workspaces.currentRoot')}</dt><dd>{previous.root}</dd></div>
        <div><dt>{$i18n.t('ui:workspaces.newRoot')}</dt><dd>{chosen.data.root}</dd></div>
      </dl>
    {:else if chosen.data.root}
      <p class="root-path">{chosen.data.root}</p>
    {/if}
    <p class="directory-note">{$i18n.t(
      chosen.action === 'workspace.select'
        ? 'ui:workspaces.reviewDefault'
        : chosen.action === 'workspace.remove'
          ? (chosen.data.willChangeProjectFiles ? 'ui:manage.changesFolders' : 'ui:manage.removeWorkspaceHint')
          : 'ui:workspaces.saveHint'
    )}</p>
    <div class="workspace-actions">
      <button class="primary-button" onclick={apply} disabled={busy || chosen.data.plan.state !== 'ready'}>
        {$i18n.t('ui:workspaces.apply')}
      </button>
      <button onclick={cancel} disabled={busy}>{$i18n.t('ui:workspaces.cancel')}</button>
    </div>
  </section>
{/snippet}

{#snippet workspaceForm(workspace?: Workspace)}
  <form class="workspace-form" onsubmit={event => {
    event.preventDefault();
    if (workspace) void prepare('workspace.set-root', { root, reconcileBindings: reconcileRoot }, workspace.id);
    else void prepare('workspace.create', { name, root });
  }}>
    {#if workspace}
      <div class="current-root">
        <strong>{$i18n.t('ui:workspaces.currentRoot')}</strong>
        <span class="path-value">{workspace.root}</span>
      </div>
    {:else}
      <div class="form-field">
        <label for="workspace-name">{$i18n.t('ui:workspaces.name')}</label>
        <input id="workspace-name" bind:this={nameInput} bind:value={name} oninput={invalidate}
          placeholder={$i18n.t('ui:workspaces.namePlaceholder')} required maxlength="160" disabled={busy} />
      </div>
    {/if}
    <WorkspaceFolderField id="workspace-root" bind:element={rootInput} bind:value={root} onedit={invalidate}
      label={$i18n.t(workspace ? 'ui:workspaces.newRoot' : 'ui:workspaces.root')}
      placeholder={$i18n.t('ui:workspaces.rootPlaceholder')} workspaceId={workspace?.id} disabled={busy} />
    {#if workspace}
      <label class="risk-option">
        <input type="checkbox" bind:checked={reconcileRoot} onchange={invalidate} disabled={busy} />
        {$i18n.t('ui:workspaces.retainBindings')}
      </label>
      <p class="directory-note">{$i18n.t('ui:workspaces.changeHint')}</p>
    {/if}
    {@render actionAlert()}
    <div class="workspace-actions">
      <button type="submit" class="primary-button" disabled={busy}>{$i18n.t('ui:workspaces.preview')}</button>
      {#if editor && !review}
        <button type="button" onclick={closeEditor} disabled={busy}>{$i18n.t('ui:workspaces.closeEditor')}</button>
      {/if}
    </div>
  </form>
  {#if review && review.action === (workspace ? 'workspace.set-root' : 'workspace.create')}
    {@render reviewPlan(review, workspace)}
  {/if}
{/snippet}

{#snippet row(workspace: Workspace)}
  <li>
    <div class="workspace-row">
      <div class="workspace-name">
        <Folder size={20} strokeWidth={1.7} aria-hidden="true" />
        {#if workspace.root}
          <a href={`#/projects?workspace=${encodeURIComponent(workspace.id)}`}
            aria-label={$i18n.t('ui:workspaces.openProjects', { name: workspace.name })}>{workspace.name}</a>
        {:else}
          <strong>{workspace.name}</strong>
        {/if}
      </div>
      <p class="root-path" class:unassigned={!workspace.root}>{workspace.root || $i18n.t('ui:workspaces.rootUnassigned')}</p>
      {#if !workspace.root}
        <WorkspaceReadiness workspaceId={workspace.id} disabled={busy} />
      {/if}
      <p class="workspace-counts">
        {$i18n.t('ui:workspaces.counts', {
          categoryCount: workspace.categoryCount,
          repositoryCount: workspace.repositoryCount,
          bindingCount: workspace.bindingCount,
          value: workspace.hasUnapplied ? $i18n.t('ui:workspaces.pending') : ''
        })}
      </p>
      <div class="row-actions">
        {#if workspace.root}
          {#if primary?.id !== workspace.id}
            <button onclick={event => makeDefault(workspace, event.currentTarget)} disabled={busy}>
              {$i18n.t('ui:workspaces.use')}
            </button>
          {/if}
          <button onclick={event => edit(workspace, event.currentTarget)} disabled={busy}>
            {$i18n.t('ui:workspaces.changeRoot')}
          </button>
          <button type="button" onclick={() => copyRootPath(workspace.root)} disabled={busy}>
            {$i18n.t('ui:workspaces.copyPath')}
          </button>
        {:else}
          <a class="button-link" href={`#/catalog-sync?workspace=${encodeURIComponent(workspace.id)}&task=root`}>{$i18n.t('ui:workspaces.assign')}</a>
        {/if}
        <button type="button" onclick={event => startRemove(workspace, event.currentTarget)} disabled={busy}>
          {$i18n.t('ui:workspaces.remove')}
        </button>
      </div>
    </div>
    {#if editor?.kind === 'root' && editor.workspaceId === workspace.id}
      <section class="workspace-editor" aria-label={$i18n.t('ui:workspaces.changeHeading')}>
        <h3>{$i18n.t('ui:workspaces.changeHeading')}</h3>
        {@render workspaceForm(workspace)}
      </section>
    {:else if editor?.kind === 'remove' && editor.workspaceId === workspace.id}
      <section class="workspace-editor" aria-labelledby="workspace-remove-title">
        <h3 id="workspace-remove-title" tabindex="-1">{$i18n.t('ui:workspaces.removeHeading')}</h3>
        <form class="workspace-form" onsubmit={event => {
          event.preventDefault();
          void prepare('workspace.remove', {
            removalPolicy: workspace.root ? removePolicy : 'keep-files',
            acknowledgeRisk: workspace.root && removePolicy === 'quarantine' ? removeRisk : false
          }, workspace.id);
        }}>
          <p class="directory-note">{$i18n.t('ui:manage.removeWorkspaceHint')}</p>
          {#if workspace.root}
            <label class="form-field">
              <span>{$i18n.t('ui:manage.folderPolicy')}</span>
              <select bind:value={removePolicy} onchange={() => { removeRisk = false; invalidate(); }} disabled={busy}>
                <option value="keep-files">{$i18n.t('ui:manage.keepFolders')}</option>
                <option value="quarantine">{$i18n.t('ui:manage.quarantine')}</option>
              </select>
            </label>
            {#if removePolicy === 'quarantine'}
              <label class="risk-option">
                <input type="checkbox" bind:checked={removeRisk} onchange={invalidate} disabled={busy} />
                {$i18n.t('ui:manage.risk')}
              </label>
            {/if}
          {/if}
          {@render actionAlert()}
          <div class="workspace-actions">
            <button type="submit" class="primary-button" disabled={busy}>{$i18n.t('ui:manage.preview')}</button>
            {#if !review}
              <button type="button" onclick={closeEditor} disabled={busy}>{$i18n.t('ui:workspaces.closeEditor')}</button>
            {/if}
          </div>
        </form>
        {#if review?.action === 'workspace.remove'}
          {@render reviewPlan(review, workspace)}
        {/if}
      </section>
    {:else if !editor && actionTarget === workspace.id}
      {@render actionAlert()}
      {#if review?.action === 'workspace.select' && review.data.plan.workspaceId === workspace.id}
        <div class="workspace-editor">{@render reviewPlan(review)}</div>
      {/if}
    {/if}
  </li>
{/snippet}

<section class="workspace-section workspace-page" aria-label={$i18n.t('ui:app.workspaces')}>
  {#if !listing || listing.workspaces.length}
    <div class="workspace-toolbar">
      <button onclick={() => refresh()} disabled={busy}>
        <RefreshCw size={17} strokeWidth={1.8} aria-hidden="true" />
        {$i18n.t('ui:workspaces.refresh')}
      </button>
      {#if listing}
        <button class="primary-button" onclick={event => create(event.currentTarget)} disabled={busy}>
          <Plus size={18} strokeWidth={1.8} aria-hidden="true" />
          {$i18n.t('ui:workspaces.add')}
        </button>
      {/if}
    </div>
  {/if}

  {#if readError}<p class="error" role="alert">{renderFeedback($i18n, readError)}</p>{/if}
  {#if message}<p class="success-message" role="status">{renderFeedback($i18n, message)}</p>{/if}

  {#if listing}
    {#if listing.workspaces.length}
      {#if editor?.kind === 'create'}
        <section class="workspace-editor workspace-create" aria-labelledby="workspace-create-title">
          <h2 id="workspace-create-title">{$i18n.t('ui:workspaces.create')}</h2>
          {@render workspaceForm()}
        </section>
      {/if}
      {#if primary}
        <section class="workspace-group" aria-labelledby="default-workspace-title">
          <h2 id="default-workspace-title" tabindex="-1">{$i18n.t('ui:workspaces.defaultHeading')}</h2>
          <ul class="workspace-list">{@render row(primary)}</ul>
        </section>
      {/if}
      {#if others.length}
        <section class="workspace-group" aria-labelledby="other-workspaces-title">
          <h2 id="other-workspaces-title">{$i18n.t(primary ? 'ui:workspaces.otherHeading' : 'ui:workspaces.registeredHeading')}</h2>
          <ul class="workspace-list">{#each others as workspace (workspace.id)}{@render row(workspace)}{/each}</ul>
        </section>
      {/if}
      <div class="restore-footer">{@render restoreLink()}</div>
    {:else}
      <section class="environment" aria-labelledby="first-workspace-title">
        <h2 id="first-workspace-title" class="first-workspace-title">{$i18n.t('ui:workspaces.firstSetup')}</h2>
        <p class="section-copy">{$i18n.t('ui:workspaces.rootHint')}</p>
        <div class="workspace-setup first-workspace">{@render workspaceForm()}</div>
        <div class="workspace-restore">{@render restoreLink()}</div>
      </section>
    {/if}
  {:else if busy && !readError}
    <p role="status">{$i18n.t('ui:workspaces.reading')}</p>
  {:else}
    <section aria-labelledby="workspace-recovery-title">
      <h2 id="workspace-recovery-title">{$i18n.t('ui:workspaces.settings')}</h2>
      <p class="section-copy">{$i18n.t('ui:workspaces.readFailed')}</p>
      {@render actionAlert()}
      {#if active}<MetadataBackups onrestored={metadataRestored} />{/if}
    </section>
  {/if}
</section>

<style>
  .workspace-page { font-size: 1rem; }
  .workspace-page h2 { font-size: 1.5rem; }
  .workspace-toolbar, .row-actions {
    display: flex;
    justify-content: flex-end;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.625rem 0.75rem;
  }
  .workspace-toolbar { padding-block-start: 0.375rem; margin-block-end: 1.5rem; }
  .workspace-toolbar button, .row-actions > :is(button, a) {
    min-height: 2.75rem;
    font-size: 1rem;
  }
  .workspace-group + .workspace-group { margin-block-start: 3.125rem; }
  .workspace-list { margin: 1rem 0 0; padding: 0; list-style: none; }
  .workspace-list li { border-block-start: 1px solid var(--line); }
  .workspace-list li:last-child { border-block-end: 1px solid var(--line); }
  .workspace-row {
    display: grid;
    grid-template-columns: minmax(0, 17fr) minmax(0, 26fr) minmax(0, 26fr) minmax(12.75rem, 22fr);
    align-items: center;
    gap: 0.75rem 1rem;
    padding: 0.9375rem 0.1875rem 0.9375rem 1rem;
  }
  .workspace-name { display: flex; align-items: center; gap: 1rem; min-width: 0; }
  .workspace-name :global(svg) { flex: none; }
  .workspace-name :is(strong, a) { font-size: 1.125rem; font-weight: 650; overflow-wrap: anywhere; }
  .workspace-row .root-path, .workspace-counts {
    margin: 0;
    color: var(--text-muted);
    font: inherit;
    line-height: 1.5;
  }
  .workspace-row .unassigned { color: var(--warning); font-weight: 600; }
  .restore-footer { margin-block-start: 2rem; }
  .restore-link { display: inline-flex; align-items: center; gap: 0.625rem; }
  .restore-link :global(svg) { flex: none; }
  .workspace-editor { border-block-start: 1px solid var(--line); padding: 1.25rem 1rem; }
  .workspace-create { border-block-end: 1px solid var(--line); margin-block-end: 1.5rem; }
  .workspace-editor > .workspace-form { margin-block-start: 1rem; }
  .workspace-editor .workspace-form .directory-note { margin: 0; }
  .current-root { display: grid; gap: 0.375rem; }
  .path-value, .review-paths dd { overflow-wrap: anywhere; color: var(--text-muted); }
  .workspace-review {
    margin-block-start: 1.125rem;
    padding: 1rem;
    background: var(--subtle);
    border: 1px solid var(--line);
    border-radius: var(--radius);
  }
  .workspace-review p { margin-block: 0.5rem; }
  .review-paths { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .review-paths dd { font-size: var(--text-secondary); }
  .workspace-list li > .error { padding-inline: 1rem; }

  @media (max-width: 72rem) {
    .workspace-row { grid-template-columns: minmax(0, 1fr) minmax(0, 1.5fr) auto; }
    .workspace-counts { grid-column: 2; grid-row: 2; }
    .row-actions { grid-column: 3; grid-row: 1 / 3; }
  }
  @media (max-width: 39rem) {
    .workspace-toolbar, .row-actions { justify-content: flex-start; }
    .workspace-toolbar { padding-block-start: 0; }
    .workspace-group + .workspace-group { margin-block-start: 1.875rem; }
    .workspace-row { grid-template-columns: minmax(0, 1fr); gap: 0.375rem; padding: 0.875rem 0; }
    .workspace-counts, .row-actions { grid-column: 1; grid-row: auto; }
    .row-actions { margin-block-start: 0.375rem; }
    .workspace-editor { padding-inline: 0; }
    .review-paths { grid-template-columns: minmax(0, 1fr); }
  }
</style>
