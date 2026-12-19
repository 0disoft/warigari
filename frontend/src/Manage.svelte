<script lang="ts">
  import GitLabMapping from './GitLabMapping.svelte';
  import { onMount, tick, type Snippet } from 'svelte';
  import Folder from '@lucide/svelte/icons/folder';
  import GitBranch from '@lucide/svelte/icons/git-branch';
  import Plus from '@lucide/svelte/icons/plus';
  import { command, type Workspace } from './api';
  import { watchChanges } from './changes';
  import Discovery from './Discovery.svelte';
  import Git from './Git.svelte';
  import ProjectTree, { type Category, type Repository, type GitStatus, type ProjectTreePage } from './ProjectTree.svelte';
  import { i18n } from './i18n';
  import { feedback, label, renderFeedback, type Feedback } from './ui-text';
  import { useToasts } from './toasts';

  interface Catalog { categories: Category[]; repositories: Repository[] }
  interface Conflict { id: string; message: string; choices: string[] }
  interface Preview {
    willChangeProjectFiles: boolean;
    plan: {
      id: string;
      state: string;
      actions: { kind: string; from?: string; to?: string; path?: string }[];
      conflicts: Conflict[];
    };
  }

  let { workspace, workspacePicker, requestedRepository, onchanged }: {
    workspace: Workspace;
    requestedRepository: string | null;
    workspacePicker: Snippet<[boolean]>;
    onchanged: () => Promise<void>;
  } = $props();

  const toasts = useToasts();
  let catalog = $state<Catalog | null>(null);
  let treePage = $state<ProjectTreePage | null>(null);
  let selectedIds = $state<string[]>([]);
  let statuses = $state<GitStatus[]>([]);
  const visibleGitIds = $derived(treePage?.rows.flatMap(row =>
    row.kind === 'repo' && row.repository.identityVerified ? [row.repository.id] : []) ?? []);
  let fileBusy = $state(false);
  let scanBusy = $state(false);
  let gitBusy = $state(false);
  const busy = $derived(fileBusy || scanBusy || gitBusy);
  let panel = $state<'scan' | 'clone' | 'gitlab' | 'file' | null>(null);
  let lastRequestedRepo = $state<string | null>(null);
  $effect(() => {
    if (requestedRepository && requestedRepository !== lastRequestedRepo) {
      lastRequestedRepo = requestedRepository;
      panel = null;
      preview = null;
      error = '';
    } else if (!requestedRepository) {
      lastRequestedRepo = null;
    }
  });
  let trigger: HTMLButtonElement | undefined;
  let error = $state<Feedback>('');
  let catalogError = $state<Feedback>('');
  let message = $state<Feedback>('');
  let mode = $state('category.add');
  let selected = $state<Category | Repository | null>(null);
  let name = $state('');
  let parent = $state('root');
  let tagsInput = $state('');
  let description = $state('');
  let relative = $state('');
  let policy = $state('keep-files');
  let risk = $state(false);
  let checkoutDeletion = $state<'recoverable' | 'permanent'>('recoverable');
  let preview = $state<Preview | null>(null);
  let resolutionValue = $state('');
  let resolutionChoice = $state('choose-placement');
  let treeRevision = $state(0);
  let archiveRefresh = $state(0);
  let pathsObservedAt = $state('');
  const pathsObservationTime = $derived(new Intl.DateTimeFormat($i18n.locale, { dateStyle: 'short', timeStyle: 'medium' }));
  const editingRepository = $derived(selected && 'directoryName' in selected ? selected : null);
  const tags = $derived([...new Set(tagsInput.split(',').map(tag => tag.trim()).filter(Boolean))]);
  const tagsChanged = $derived(tags.length !== (editingRepository?.tags?.length ?? 0) ||
    tags.some(tag => !editingRepository?.tags?.includes(tag)));
  const descriptionChanged = $derived(description.trim() !== (editingRepository?.description ?? '').trim());
  const repositoryPlacementChanged = $derived(editingRepository !== null &&
    (name !== editingRepository.directoryName || parent !== (editingRepository.categoryId ?? 'root')));
  const canEditRepository = $derived(repositoryPlacementChanged || tagsChanged || descriptionChanged);
  const metadataOnlyEdit = $derived(mode === 'repo.edit' && !repositoryPlacementChanged);
  const editingStatus = $derived(statuses.find(item => item.repositoryId === editingRepository?.id));
  const selectableParents = $derived.by(() => {
    const categories = catalog?.categories ?? [];
    if (mode !== 'category.edit' || !selected || 'directoryName' in selected) return categories;
    const excluded = new Set<string>([selected.id]);
    let grew = true;
    while (grew) {
      grew = false;
      for (const item of categories) {
        if (item.parentId && excluded.has(item.parentId) && !excluded.has(item.id)) {
          excluded.add(item.id);
          grew = true;
        }
      }
    }
    return categories.filter(item => !excluded.has(item.id));
  });
  const conflict = $derived(preview?.plan.conflicts[0]);
  const describe = (cause: unknown) => feedback('ui:manage.error', cause);
  function formatObserved(value: string | null | undefined, fallbackKey: 'ui:git.notRecorded' | 'ui:git.notFetched') {
    if (!value) return $i18n.t(fallbackKey);
    const parsed = new Date(value);
    return Number.isNaN(parsed.getTime()) ? value : pathsObservationTime.format(parsed);
  }

  function refresh(silent = false) {
    treeRevision++;
    if (!silent) {
      preview = null;
      archiveRefresh++;
    }
  }

  function updateTree(next: ProjectTreePage) {
    treePage = next;
    pathsObservedAt = new Date().toISOString();
    if (next.selected.length !== selectedIds.length) selectedIds = next.selected;
  }

  async function open(next: 'scan' | 'clone' | 'gitlab' | 'file', button: HTMLButtonElement) {
    trigger = button;
    preview = null;
    message = '';
    error = '';
    if (next !== 'scan') {
      fileBusy = true;
      try {
        catalog = await command<Catalog>('workspace.project-tree', { view: next === 'clone' ? 'clone' : 'categories' }, workspace.id);
        catalogError = '';
      } catch (cause) {
        catalogError = describe(cause);
        return;
      } finally {
        fileBusy = false;
      }
    }
    panel = next;
    await tick();
    document.getElementById(`project-${next === "gitlab" ? "clone" : next}-title`)?.focus();
  }

  async function close() {
    panel = null;
    preview = null;
    error = '';
    await tick();
    if (trigger?.isConnected) trigger.focus();
    else document.getElementById('discovery-workspace')?.focus();
  }

  function configure(next: string) {
    mode = next;
    preview = null;
    error = '';
    policy = 'keep-files';
    risk = false;
    checkoutDeletion = 'recoverable';
    const item = selected;
    const repository = next === 'repo.edit' && item && 'directoryName' in item ? item : null;
    tagsInput = repository?.tags?.join(', ') ?? '';
    description = repository?.description ?? '';
    if (item && !next.endsWith('.add') && next !== 'workspace.remove') {
      name = 'name' in item ? item.name : item.directoryName;
      parent = ('parentId' in item ? item.parentId : item.categoryId) ?? 'root';
      relative = item.actualPath ?? (next === 'repo.bind' ? item.desiredPath : '');
    } else {
      name = '';
      parent = 'root';
      relative = '';
    }
  }

  function edit(kind: 'category' | 'repo', item: Category | Repository, button: HTMLButtonElement) {
    selected = item;
    configure(`${kind}.edit`);
    void open('file', button);
  }

  function removeCheckout(repository: Repository, button: HTMLButtonElement) {
    selected = repository;
    configure('repo.remove-checkout');
    void open('file', button);
  }

  function linkExisting(repository: Repository, button: HTMLButtonElement) {
    if (repository.actualPath !== null) return;
    selected = repository;
    configure('repo.bind');
    void open('file', button);
  }

  function add(button: HTMLButtonElement) {
    selected = null;
    configure('category.add');
    void open('file', button);
  }

  function showPlan(next: Preview) {
    preview = next;
    const choices = next.plan.conflicts[0]?.choices ?? [];
    resolutionChoice = choices.includes('choose-placement') ? 'choose-placement' : choices[0] ?? '';
  }

  async function prepare(event: SubmitEvent) {
    event.preventDefault();
    if (busy || (mode === 'repo.edit' && !canEditRepository)) return;
    fileBusy = true;
    error = '';
    message = '';
    preview = null;
    const args: Record<string, unknown> = {};
    if (mode.startsWith('category.') && mode !== 'category.add') args.categoryId = selected?.id;
    if (mode.startsWith('repo.') && mode !== 'repo.add') args.repositoryId = selected?.id;
    if (mode.endsWith('.remove')) {
      args.removalPolicy = policy;
      args.acknowledgeRisk = risk;
    } else if (mode === 'repo.remove-checkout') {
      args.acknowledgeRisk = risk;
      args.permanent = checkoutDeletion === 'permanent';
    } else if (mode === 'repo.bind') {
      args.relativePath = relative;
    } else {
      if (mode !== 'repo.edit' || repositoryPlacementChanged) {
        args[mode.startsWith('category.') ? 'name' : 'directoryName'] = name;
        args[mode.startsWith('category.') ? 'parentId' : 'categoryId'] = parent === 'root' ? null : parent;
      }
      if (mode === 'repo.edit' || mode === 'repo.add') {
        if (mode === 'repo.edit' ? tagsChanged : tags.length > 0) args.tags = tags;
        if (mode === 'repo.edit' ? descriptionChanged : description.trim() !== '') {
          args.description = description.trim();
        }
      }
      if (mode === 'repo.add') {
        args.relativePath = relative;
        if (!name) delete args.directoryName;
      }
    }
    try {
      if (metadataOnlyEdit) {
        await command('repo.edit', args, workspace.id, 'execute');
        refresh(true);
        await onchanged();
        toasts.completed('project.details');
        fileBusy = false;
        await close();
        return;
      }
      showPlan(await command<Preview>(mode, args, workspace.id, 'plan'));
      resolutionValue = mode === 'repo.bind' ? relative : name;
    } catch (cause) {
      error = describe(cause);
    } finally {
      fileBusy = false;
    }
  }

  async function resolve() {
    if (!preview || !conflict || !resolutionChoice || busy) return;
    fileBusy = true;
    error = '';
    const decision: Record<string, unknown> = { conflictId: conflict.id, choice: resolutionChoice };
    if (resolutionChoice === 'choose-placement') {
      if (mode === 'repo.bind') {
        decision.relativePath = resolutionValue;
      } else {
        if (resolutionValue) decision.name = resolutionValue;
        decision.parentId = parent === 'root' ? null : parent;
      }
    }
    try {
      showPlan(await command<Preview>('plan.resolve', { planId: preview.plan.id, resolutions: [decision] }));
      if (typeof decision.relativePath === 'string') relative = decision.relativePath;
    } catch (cause) {
      error = describe(cause);
    } finally {
      fileBusy = false;
    }
  }

  async function apply() {
    if (!preview || busy) return;
    fileBusy = true;
    error = '';
    try {
      await command('plan.apply', { planId: preview.plan.id }, workspace.id);
      refresh(true);
      await onchanged();
      message = feedback(mode === 'repo.remove-checkout' ?
        (checkoutDeletion === 'permanent' ? 'ui:manage.checkoutPermanentlyDeleted' : 'ui:manage.checkoutRemoved') :
        metadataOnlyEdit ? 'ui:manage.detailsApplied' : 'ui:manage.applied');
      fileBusy = false;
      await close();
    } catch (cause) {
      error = snapshot => `${renderFeedback(snapshot, describe(cause))} ${snapshot.t('ui:manage.interruptedHint')}`;
    } finally {
      preview = null;
      fileBusy = false;
    }
  }

  async function cancel() {
    if (!preview || busy) return;
    fileBusy = true;
    try {
      await command('plan.cancel', { planId: preview.plan.id });
      preview = null;
    } catch (cause) {
      error = describe(cause);
    } finally {
      fileBusy = false;
    }
  }

  onMount(() => watchChanges(scopes => {
    if (!scopes || scopes.includes('catalog') || scopes.includes('profile')) archiveRefresh++;
    if (!scopes || scopes.includes('catalog') || scopes.includes('placements')) refresh(true);
  }, () => busy, undefined, ['catalog', 'placements', 'profile']));
</script>

<div class="project-workbench">
  <div class="project-toolbar">
    {@render workspacePicker(busy)}
    <div class="project-tools">
      <button onclick={event => open('scan', event.currentTarget)} disabled={busy}>
        <Folder size={18} strokeWidth={1.7} aria-hidden="true" />
        {$i18n.t('ui:discovery.scanFolders')}
      </button>
      <button onclick={event => open('clone', event.currentTarget)} disabled={busy || !treePage}>
        <GitBranch size={18} strokeWidth={1.7} aria-hidden="true" />
        {$i18n.t('ui:git.cloneGitHub')}
      </button>
      <button onclick={event => open('gitlab', event.currentTarget)} disabled={busy || !treePage}>
        <GitBranch size={18} strokeWidth={1.7} aria-hidden="true" />
        {$i18n.t('ui:gitlab.clone')}
      </button>
    </div>
  </div>

  {#if catalogError}<p class="error" role="alert">{renderFeedback($i18n, catalogError)}</p>{/if}
  {#if message}<p class="success-message" role="status">{renderFeedback($i18n, message)}</p>{/if}
  {#if panel === 'scan'}
    <div id="discovery">
      <Discovery workspaceId={workspace.id} workspaceName={workspace.name} workspaceRoot={workspace.root} onregistered={onchanged}
        onclose={close} bind:busy={scanBusy} />
    </div>
  {:else if panel === 'file' && catalog}
    <section class="project-tool-panel" aria-labelledby="project-file-title">
      <div class="section-heading">
        <h2 id="project-file-title" tabindex="-1">{$i18n.t(mode === 'repo.remove-checkout' ? 'ui:projectTree.removeCheckout' : 'ui:projects.fileChange')}</h2>
        <button onclick={close} disabled={busy}>{$i18n.t('ui:projects.closePanel')}</button>
      </div>
      {#if selected}
        <dl class="project-paths">
          <div><dt>{$i18n.t('ui:projects.catalogPath')}</dt><dd>{selected.desiredPath}</dd></div>
          <div>
            <dt>{$i18n.t('ui:projects.localPath')}</dt>
            <dd>{selected.actualPath ?? $i18n.t(editingRepository?.github
              ? 'ui:projectTree.notCloned' : 'ui:projectTree.notBound')}</dd>
          </div>
        </dl>
        {#if selected.actualPath !== null && editingStatus}
          <p class="directory-note">{$i18n.t('ui:git.statusDates', {
            value: formatObserved(editingStatus.observedAt, 'ui:git.notRecorded'),
            value_2: formatObserved(editingStatus.fetchedAt, 'ui:git.notFetched')
          })} · {label($i18n.t, editingStatus.state)}</p>
          <p class="directory-note">{$i18n.t('ui:projects.upstream', {
            upstream: editingStatus.upstream ?? $i18n.t('ui:git.noUpstream')
          })}</p>
          {#if editingStatus.error}<p class="error">{editingStatus.error.message}</p>{/if}
        {/if}
      {/if}
      {#if error}<p class="error" role="alert">{renderFeedback($i18n, error)}</p>{/if}
      {#if editingRepository && !editingRepository.github && mode !== 'repo.remove-checkout'}
        {#key workspace.id + '/' + editingRepository.id}
          <GitLabMapping workspaceId={workspace.id} repositoryId={editingRepository.id} disabled={busy} onchange={() => {
            configure(mode);
            void onchanged();
          }} />
        {/key}
      {/if}
      <form class="project-file-form" onsubmit={prepare}>
        {#if mode !== 'repo.remove-checkout'}
          <label class="form-field">
            <span>{$i18n.t('ui:manage.chooseChange')}</span>
            <select value={mode} onchange={event => configure(event.currentTarget.value)} disabled={busy}>
              <option value="category.add">{$i18n.t('ui:manage.addCategory')}</option>
              <option value="repo.add">{$i18n.t('ui:manage.addRepository')}</option>
              {#if editingRepository}
                <option value="repo.edit">{$i18n.t('ui:manage.editRepo')}</option>
                <option value="repo.bind">{$i18n.t('ui:manage.verifyBinding')}</option>
                <option value="repo.remove">{$i18n.t('ui:manage.removeRepo')}</option>
              {:else if selected}
                <option value="category.edit">{$i18n.t('ui:manage.editCategory')}</option>
                <option value="category.remove">{$i18n.t('ui:manage.removeCategory')}</option>
              {/if}
              <option value="workspace.remove">{$i18n.t('ui:manage.removeWorkspace')}</option>
            </select>
          </label>
        {/if}
        {#if mode === 'repo.remove-checkout'}
          <label class="form-field">
            <span>{$i18n.t('ui:manage.checkoutDeletionMethod')}</span>
            <select bind:value={checkoutDeletion} onchange={() => { risk = false; preview = null; error = ''; }} disabled={busy}>
              <option value="recoverable">{$i18n.t('ui:manage.quarantine')}</option>
              <option value="permanent">{$i18n.t('ui:manage.permanentlyDeleteCheckout')}</option>
            </select>
          </label>
          <p>{$i18n.t(checkoutDeletion === 'permanent' ? 'ui:manage.permanentCheckoutHint' : 'ui:manage.removeCheckoutHint')}</p>
          <label class="risk-option">
            <input type="checkbox" bind:checked={risk} onchange={() => preview = null} disabled={busy} />
            {$i18n.t(checkoutDeletion === 'permanent' ? 'ui:manage.permanentCheckoutRisk' : 'ui:manage.removeCheckoutRisk')}
          </label>
        {:else if mode.endsWith('.remove')}
          <p>{mode === 'workspace.remove' ? $i18n.t('ui:manage.removeWorkspaceHint') : $i18n.t('ui:manage.removeTree', { name })}</p>
          <label class="form-field">
            <span>{$i18n.t('ui:manage.folderPolicy')}</span>
            <select bind:value={policy} onchange={() => { risk = false; preview = null; }} disabled={busy}>
              <option value="keep-files">{$i18n.t('ui:manage.keepFolders')}</option>
              <option value="quarantine">{$i18n.t('ui:manage.quarantine')}</option>
            </select>
          </label>
          {#if policy === 'quarantine'}
            <label class="risk-option">
              <input type="checkbox" bind:checked={risk} onchange={() => preview = null} disabled={busy} />
              {$i18n.t('ui:manage.risk')}
            </label>
          {/if}
        {:else}
          {#if mode !== 'repo.bind'}
            <label class="form-field">
              <span>{$i18n.t('ui:manage.directoryName')}</span>
              <input bind:value={name} oninput={() => preview = null} required={mode !== 'repo.add'} disabled={busy} />
            </label>
            <label class="form-field">
              <span>{$i18n.t('ui:manage.parent')}</span>
              <select bind:value={parent} onchange={() => preview = null} disabled={busy}>
                <option value="root">{$i18n.t('ui:manage.root')}</option>
                {#each selectableParents as item (item.id)}
                  <option value={item.id}>{item.desiredPath}</option>
                {/each}
              </select>
            </label>
          {/if}
          {#if mode === 'repo.add' || mode === 'repo.bind'}
            <label class="form-field">
              <span>{$i18n.t('ui:manage.existingPath')}</span>
              <input bind:value={relative} oninput={() => preview = null} required disabled={busy} />
            </label>
          {/if}
          {#if mode === 'repo.add' || mode === 'repo.edit'}
            <div class="form-field">
              <label for="project-tags"><span>{$i18n.t('ui:manage.tags')}</span></label>
              <input id="project-tags" bind:value={tagsInput} oninput={() => preview = null} aria-describedby="project-tag-hint" disabled={busy} />
              <small id="project-tag-hint">{$i18n.t('ui:manage.tagsHint')}</small>
            </div>
            <div class="form-field">
              <label for="project-description"><span>{$i18n.t('ui:manage.description')}</span></label>
              <input id="project-description" bind:value={description} maxlength="160" oninput={() => preview = null} aria-describedby="project-description-hint" disabled={busy} />
              <small id="project-description-hint">{$i18n.t('ui:manage.descriptionHint')} ({description.length}/160)</small>
            </div>
          {/if}
          {#if mode.endsWith('.edit') && !metadataOnlyEdit}<p class="directory-note">{$i18n.t('ui:manage.moveHint')}</p>{/if}
        {/if}
        <button type="submit" disabled={busy || (mode === 'repo.edit' && !canEditRepository) || (mode === 'repo.remove-checkout' && !risk)}>
          {$i18n.t(metadataOnlyEdit ? 'ui:manage.saveDetails' : 'ui:manage.preview')}
        </button>
      </form>
      {#if preview}
        <div class="plan-preview">
          <h3>{$i18n.t(metadataOnlyEdit ? 'ui:manage.reviewDetails' : 'ui:manage.review')}</h3>
          {#if preview.plan.state === 'blocked'}
            <p>{$i18n.t('ui:manage.blocked')}</p>
            {#each preview.plan.conflicts as item}<p class="error">{item.message}</p>{/each}
            {#if mode !== 'repo.remove-checkout' && conflict?.choices?.length}
              <div class="project-file-form">
                <label class="form-field">
                  <span>{$i18n.t('ui:manage.conflict')}</span>
                  <select bind:value={resolutionChoice} disabled={busy}>
                    {#each conflict.choices as choice}
                      <option value={choice}>{choice === 'skip' ? $i18n.t('ui:manage.skip') : choice === 'bind-existing' ? $i18n.t('ui:manage.adopt') : $i18n.t('ui:manage.differentPlacement')}</option>
                    {/each}
                  </select>
                </label>
                {#if resolutionChoice === 'choose-placement'}
                  <label class="form-field">
                    <span>{$i18n.t(mode === 'repo.bind' ? 'ui:manage.existingPath' : 'ui:manage.newName')}</span>
                    <input bind:value={resolutionValue} disabled={busy} />
                  </label>
                {/if}
                <button onclick={resolve} disabled={busy || (mode === 'repo.bind' && resolutionChoice === 'choose-placement' && !resolutionValue)}>{$i18n.t('ui:manage.resolve')}</button>
              </div>
            {/if}
          {:else}
            <p>{$i18n.t(metadataOnlyEdit ? 'ui:manage.changesDetails' :
              preview.willChangeProjectFiles ? 'ui:manage.changesFolders' : 'ui:manage.changesList')}</p>
            <ul>{#each preview.plan.actions as action}
              <li class="root-path">{label($i18n.t, action.kind)}{action.from ? `: ${action.from}` : ''}{action.to ? ` → ${action.to}` : ''}{action.path ? `: ${action.path}` : ''}</li>
            {/each}</ul>
            <div class="workspace-actions">
              <button class="primary-button" onclick={apply} disabled={busy}>
                {$i18n.t(mode === 'repo.remove-checkout' ?
                  (checkoutDeletion === 'permanent' ? 'ui:manage.permanentlyDeleteCheckout' : 'ui:projectTree.removeCheckout') :
                  metadataOnlyEdit ? 'ui:manage.applyDetails' : 'ui:manage.apply')}
              </button>
              <button onclick={cancel} disabled={busy}>{$i18n.t('ui:manage.cancel')}</button>
            </div>
          {/if}
        </div>
      {/if}
    </section>
  {/if}

  <Git workspaceId={workspace.id} workspaceRoot={workspace.root} onlink={linkExisting} repositories={catalog?.repositories ?? []}
    categories={catalog?.categories ?? []} cloning={panel === 'clone' || panel === 'gitlab'} gitLab={panel === 'gitlab'} paused={panel !== null}
    repositoryCount={treePage?.repositoryCount ?? 0} linkedCount={treePage?.linkedCount ?? 0}
    selectedLinked={treePage?.selectedLinked ?? []} bind:selected={selectedIds}
    onclose={close} bind:busy={gitBusy} bind:statuses {visibleGitIds}>
    {#snippet actions()}
      <button onclick={event => add(event.currentTarget)} disabled={busy || !treePage}>
        <Plus size={18} strokeWidth={1.7} aria-hidden="true" />
        {$i18n.t('ui:manage.addCategory')}
      </button>
    {/snippet}
    {#snippet refreshPaths()}
      <button onclick={() => refresh()} disabled={busy} title={$i18n.t('ui:manage.refreshHint')}>{$i18n.t('ui:manage.refresh')}</button>
      {#if pathsObservedAt}
        <span class="directory-note">{$i18n.t('ui:manage.pathsObserved')}
          <time datetime={pathsObservedAt}>{pathsObservationTime.format(new Date(pathsObservedAt))}</time></span>
      {/if}
    {/snippet}
    {#snippet children(selection, onselection, onclone, onquickfetch)}
      <ProjectTree workspaceId={workspace.id} {archiveRefresh} revision={treeRevision} {statuses}
        selected={selection} {busy} {requestedRepository} onedit={edit} onremovecheckout={removeCheckout}
        {onselection} {onclone} {onquickfetch} onread={updateTree} />
    {/snippet}
  </Git>
</div>

<style>
  .project-workbench { font-size: 1rem; }
  .project-toolbar button, .project-workbench :global(.project-action-row button) { font-size: var(--text-body); }
  .project-toolbar, .project-tools {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 0.75rem 1rem;
  }
  .project-toolbar { justify-content: space-between; padding-block-end: 0.75rem; }
  .project-workbench :global(.project-tool-panel) {
    padding: clamp(1rem, 2vw, 1.5rem);
    margin-block: 0.75rem 1rem;
    border: 1px solid var(--line);
    border-radius: var(--radius);
    background: var(--surface);
  }
  .project-tool-panel h2 { font-size: 1.375rem; }
  .project-file-form {
    display: grid;
    gap: 0.75rem;
    max-width: 46rem;
    margin-block-start: 1rem;
  }
  .project-file-form label { display: grid; gap: 0.375rem; }
  .project-file-form label.risk-option { display: flex; }
  .project-file-form p { margin: 0; }
  .project-file-form button { justify-self: start; }
  .project-paths { grid-template-columns: repeat(2, minmax(0, 1fr)); border-block-end: 1px solid var(--line); padding-block-end: 0.875rem; }
  .project-paths dd { font-size: var(--text-secondary); margin-block-start: 0.25rem; }
  @media (max-width: 42rem) {
    .project-paths { grid-template-columns: minmax(0, 1fr); }
  }
</style>
