<script module lang="ts">
  type SavedSortBy = '' | 'name' | 'branch' | 'incoming' | 'outgoing' | 'status';
  type SavedGitFilter = '' | 'outgoing' | 'incoming' | 'dirty';
  interface WorkspaceTreeState {
    query: string;
    attention: boolean;
    tag: string;
    gitFilter: SavedGitFilter;
    hideArchived: boolean;
    collapsed: string[];
    sortBy: SavedSortBy;
    sortDir: 'asc' | 'desc';
  }
  const workspaceTreeStates = new Map<string, WorkspaceTreeState>();
</script>

<script lang="ts">
  import { tick, untrack } from 'svelte';
  import ArrowUpDown from '@lucide/svelte/icons/arrow-up-down';
  import ChevronDown from '@lucide/svelte/icons/chevron-down';
  import ChevronRight from '@lucide/svelte/icons/chevron-right';
  import Download from '@lucide/svelte/icons/download';
  import Folder from '@lucide/svelte/icons/folder';
  import Ellipsis from '@lucide/svelte/icons/ellipsis';
  import FolderOpen from '@lucide/svelte/icons/folder-open';
  import GitBranch from '@lucide/svelte/icons/git-branch';
  import Search from '@lucide/svelte/icons/search';
  import Pagination from './Pagination.svelte';
  import ProjectMetadata, { type RepositoryMetadata } from './ProjectMetadata.svelte';
  import { i18n } from './i18n';
  import { feedback, label, renderFeedback, type Feedback } from './ui-text';
  import { accessRepositoryFolder, readRepositoryArchives } from './api';
  import { useToasts } from './toasts';

  interface Placement {
    id: string;
    desiredPath: string;
    actualPath: string | null;
    identityVerified: boolean;
    unapplied: boolean;
  }
  export interface Category extends Placement { name: string; parentId: string | null }
  export interface Repository extends Placement, RepositoryMetadata {
    directoryName: string;
    categoryId: string | null;
    github: { host: string; owner: string; name: string } | null;
  }
  export interface GitStatus {
    repositoryId: string;
    branch: string | null;
    upstream: string | null;
    incoming: number | null;
    outgoing: number | null;
    state: string;
    fetchedAt: string | null;
    observedAt?: string;
    dirty: boolean;
    error: { code?: string; message: string } | null;
  }
  type Row =
    | { kind: 'category'; item: Category; depth: number; hasChildren: boolean }
    | { kind: 'repo'; item: Repository; depth: number };
  type GitFilter = '' | 'outgoing' | 'incoming' | 'dirty';

  let {
    workspaceId, archiveRefresh, categories, repositories, statuses, selected, busy, requestedRepository, onedit, onremovecheckout, onselection, onclone, onquickfetch, onvisible
  }: {
    workspaceId: string;
    archiveRefresh: number;
    categories: Category[];
    repositories: Repository[];
    statuses: GitStatus[];
    selected: string[];
    busy: boolean;
    requestedRepository: string | null;
    onedit: (kind: Row['kind'], item: Category | Repository, trigger: HTMLButtonElement) => void;
    onremovecheckout: (repo: Repository, trigger: HTMLButtonElement) => void;
    onselection: (ids: string[]) => void;
    onclone: (id: string, trigger: HTMLButtonElement) => void;
    onquickfetch?: (id: string) => void;
    onvisible: (ids: string[]) => void;
  } = $props();

  let tree: HTMLTableElement;
  let focusedRepository: string | null = null;
  const savedState = workspaceTreeStates.get(untrack(() => workspaceId));
  let query = $state(savedState?.query ?? '');
  let attention = $state(savedState?.attention ?? false);
  let tag = $state(savedState?.tag ?? '');
  let gitFilter = $state<GitFilter>(savedState?.gitFilter ?? '');
  let hideArchived = $state(savedState?.hideArchived ?? false);
  let sortBy = $state<SavedSortBy>(savedState?.sortBy ?? '');
  let sortDir = $state<'asc' | 'desc'>(savedState?.sortDir ?? 'asc');
  let archiveState = $state<'loading' | 'ready' | 'partial' | 'failed'>('ready');
  let archivedIds = $state(new Set<string>());
  let archiveRetry = $state(0);
  let openingFolder = $state<string | null>(null);
  let folderError = $state<{ repositoryId: string; message: Feedback } | null>(null);
  let folderNotice = $state<{ repositoryId: string; path?: string } | null>(null);
  const hasActiveFilters = $derived(Boolean(query.trim() || tag || gitFilter || attention || hideArchived || sortBy));
  const archiveTargets = $derived(repositories.flatMap(repo =>
    repo.github?.host.toLowerCase() === 'github.com' ? [`${repo.id}/${repo.github.owner}/${repo.github.name}`] : []
  ).sort().join('\n'));
  const visibleRepositories = $derived(hideArchived
    ? repositories.filter(repo => !archivedIds.has(repo.id))
    : repositories);
  $effect(() => {
    if (!hideArchived || !archiveTargets) return;
    void archiveRefresh;
    void archiveRetry;
    const controller = new AbortController();
    archivedIds = new Set();
    archiveState = 'loading';
    void readRepositoryArchives(workspaceId, controller.signal).then(
      result => {
        if (controller.signal.aborted) return;
        archivedIds = new Set(result.archivedIds);
        archiveState = result.partial ? 'partial' : 'ready';
      },
      () => {
        if (!controller.signal.aborted) archiveState = 'failed';
      }
    );
    return () => controller.abort();
  });
  let collapsed = $state(new Set<string>(savedState?.collapsed ?? []));
  let filteredCollapsed = $state(new Set<string>());
  $effect(() => {
    workspaceTreeStates.set(workspaceId, {
      query,
      attention,
      tag,
      gitFilter,
      hideArchived,
      collapsed: [...collapsed],
      sortBy,
      sortDir
    });
  });
  const search = $derived(query.trim().toLocaleLowerCase());
  const filtering = $derived(Boolean(search || tag || attention || gitFilter));
  const closed = $derived(filtering ? filteredCollapsed : collapsed);
  const tagCounts = $derived.by(() => {
    const counts = new Map<string, number>();
    for (const repo of visibleRepositories) {
      for (const value of repo.tags ?? []) counts.set(value, (counts.get(value) ?? 0) + 1);
    }
    return counts;
  });
  const tagOptions = $derived([...tagCounts]
    .map(([value, count]) => {
      const name = value.toLocaleLowerCase();
      return { value, count, match: search && name.includes(search) ? (name === search ? 2 : 1) : 0 };
    })
    .filter(option => option.count > 1 || option.match > 0)
    .sort((a, b) => b.match - a.match || b.count - a.count || a.value.localeCompare(b.value))
    .slice(0, 12));
  const extraSelectedTag = $derived(tag && !tagOptions.some(option => option.value === tag)
    ? tagCounts.get(tag) : undefined);
  $effect(() => {
    if (tag && !tagCounts.has(tag)) {
      tag = '';
      filteredCollapsed = new Set();
    }
  });
  const statusById = $derived(new Map(statuses.map(status => [status.repositoryId, status])));
  const matchingRows = $derived.by(() => {
    const groups = new Map<string | null, { categories: Category[]; repositories: Repository[] }>();
    function children(id: string | null) {
      let group = groups.get(id);
      if (!group) {
        group = { categories: [], repositories: [] };
        groups.set(id, group);
      }
      return group;
    }
    for (const category of categories) children(category.parentId).categories.push(category);
    for (const repo of visibleRepositories) children(repo.categoryId).repositories.push(repo);

    const matchesAttention = (item: Placement) => !attention || item.unapplied;
    const matchesPath = (item: Placement) =>
      item.desiredPath.toLocaleLowerCase().includes(search) ||
      (item.actualPath?.toLocaleLowerCase().includes(search) ?? false);
    function matchesGitFilter(repo: Repository) {
      if (!gitFilter) return true;
      const status = statusById.get(repo.id);
      if (!status) return false;
      if (gitFilter === 'dirty') return status.dirty;
      const count = status[gitFilter];
      return count !== null && count > 0;
    }
    function compareRepos(a: Repository, b: Repository): number {
      if (!sortBy) return 0;
      const dir = sortDir === 'asc' ? 1 : -1;
      const statusA = statusById.get(a.id);
      const statusB = statusById.get(b.id);
      switch (sortBy) {
        case 'name':
          return dir * a.directoryName.localeCompare(b.directoryName);
        case 'branch':
          return dir * (statusA?.branch ?? '').localeCompare(statusB?.branch ?? '');
        case 'incoming':
          return dir * ((statusA?.incoming ?? -1) - (statusB?.incoming ?? -1));
        case 'outgoing':
          return dir * ((statusA?.outgoing ?? -1) - (statusB?.outgoing ?? -1));
        case 'status': {
          const rank = (repo: Repository, status?: GitStatus) =>
            repo.actualPath === null ? 0 : repo.unapplied ? 1 : status?.dirty ? 2 : ((status?.incoming ?? 0) + (status?.outgoing ?? 0)) > 0 ? 3 : 4;
          return dir * (rank(a, statusA) - rank(b, statusB));
        }
        default:
          return 0;
      }
    }
    function collectRepositories(repos: Repository[], depth: number, rows: Row[]) {
      const ordered = sortBy ? [...repos].sort(compareRepos) : repos;
      for (const repo of ordered) {
        const status = statusById.get(repo.id);
        const githubSlug = repo.github ? `${repo.github.owner}/${repo.github.name}`.toLocaleLowerCase() : '';
        const matchesSearch = !search ||
          matchesPath(repo) ||
          (repo.description?.toLocaleLowerCase().includes(search) ?? false) ||
          (status?.branch?.toLocaleLowerCase().includes(search) ?? false) ||
          githubSlug.includes(search) ||
          (repo.tags?.some(value => value.toLocaleLowerCase().includes(search)) ?? false);
        if ((!tag || repo.tags?.includes(tag)) && matchesAttention(repo) && matchesSearch && matchesGitFilter(repo)) {
          rows.push({ kind: 'repo', item: repo, depth });
        }
      }
    }
    function collect(parent: string | null, depth: number, rows: Row[]) {
      const group = groups.get(parent);
      if (!group) return;
      if (parent !== null) collectRepositories(group.repositories, depth, rows);
      for (const category of group.categories) {
        const index = rows.length;
        const row: Row = { kind: 'category', item: category, depth, hasChildren: false };
        rows.push(row);
        collect(category.id, depth + 1, rows);
        row.hasChildren = rows.length > index + 1;
        if (!row.hasChildren && (gitFilter || tag || !matchesAttention(category) || !matchesPath(category))) rows.pop();
      }
      if (parent === null) collectRepositories(group.repositories, depth, rows);
    }
    const result: Row[] = [];
    collect(null, 0, result);
    return result;
  });
  const rows = $derived.by(() => {
    const visible: Row[] = [];
    let collapsedDepth = Infinity;
    for (const row of matchingRows) {
      if (row.depth > collapsedDepth) continue;
      visible.push(row);
      collapsedDepth = row.kind === 'category' && row.hasChildren && closed.has(row.item.id)
        ? row.depth : Infinity;
    }
    return visible;
  });
  const folderIds = $derived(matchingRows.flatMap(row =>
    row.kind === 'category' && row.hasChildren ? [row.item.id] : []));
  const hasExpandedFolders = $derived(folderIds.some(id => !closed.has(id)));
  const hasCollapsedFolders = $derived(folderIds.some(id => closed.has(id)));
  const pageSize = 40;
  let page = $state(1);
  const pageCount = $derived(Math.max(1, Math.ceil(rows.length / pageSize)));
  const pageRows = $derived(rows.slice((page - 1) * pageSize, page * pageSize));
  const visibleIds = $derived(pageRows.flatMap(row => row.kind === 'repo' ? [row.item.id] : []));
  $effect(() => {
    if (page > pageCount) page = pageCount;
  });
  $effect(() => {
    const visible = visibleIds;
    untrack(() => onvisible(visible));
  });
  const hasFolderActions = $derived(repositories.some(repo => repo.github || canOpenFolder(repo)));
  const selectedIds = $derived(new Set(selected));
  const allVisibleSelected = $derived(visibleIds.length > 0 && visibleIds.every(id => selectedIds.has(id)));
  const someVisibleSelected = $derived(visibleIds.some(id => selectedIds.has(id)));

  const selectedVisibleCount = $derived(visibleIds.filter(id => selectedIds.has(id)).length);
  const selectedHiddenCount = $derived(selected.length - selectedVisibleCount);

  $effect(() => {
    const requested = requestedRepository;
    if (!requested) {
      focusedRepository = null;
      return;
    }
    if (focusedRepository === requested) return;
    const repository = repositories.find(repo => repo.id === requested);
    if (!repository) return;
    const parents = new Map(categories.map(category => [category.id, category.parentId]));
    focusedRepository = requested;
    query = '';
    attention = false;
    tag = '';
    gitFilter = '';
    hideArchived = false;
    const next = new Set(untrack(() => collapsed));
    for (let parent = repository.categoryId; parent; parent = parents.get(parent) ?? null) next.delete(parent);
    collapsed = next;
    void tick().then(() => {
      if (requested !== requestedRepository) return;
      const index = rows.findIndex(row => row.item.id === requested);
      if (index >= 0) page = Math.floor(index / pageSize) + 1;
      return tick();
    }).then(() => {
      if (requested === requestedRepository) tree?.querySelector<HTMLElement>('[data-entity="' + CSS.escape(requested) + '"]')?.focus();
    });
  });

  function selectVisible(checked: boolean) {
    const visible = new Set(visibleIds);
    onselection(checked ? [...new Set([...selected, ...visibleIds])] : selected.filter(id => !visible.has(id)));
  }

  function toggleFolder(id: string) {
    const next = new Set(closed);
    if (!next.delete(id)) next.add(id);
    setClosedFolders(next);
  }

  function setClosedFolders(next: Set<string>) {
    if (filtering) filteredCollapsed = next;
    else collapsed = next;
  }

  function resetFiltersView() {
    page = 1;
    filteredCollapsed = new Set();
  }

  function clearAllFilters() {
    page = 1;
    query = '';
    tag = '';
    gitFilter = '';
    attention = false;
    hideArchived = false;
    sortBy = '';
    sortDir = 'asc';
    filteredCollapsed = new Set();
  }

  function toggleSort(column: Exclude<SavedSortBy, ''>) {
    page = 1;
    const firstDirection = column === 'incoming' || column === 'outgoing' ? 'desc' : 'asc';
    if (sortBy !== column) {
      sortBy = column;
      sortDir = firstDirection;
    } else if (sortDir === firstDirection) {
      sortDir = firstDirection === 'asc' ? 'desc' : 'asc';
    } else {
      sortBy = '';
      sortDir = 'asc';
    }
  }

  function choose(id: string, checked: boolean) {
    onselection(checked ? [...selected, id] : selected.filter(value => value !== id));
  }

  const toasts = useToasts();
  let openMenuId = $state<string | null>(null);

  $effect(() => {
    if (!openMenuId) return;
    const onPointerDown = (event: PointerEvent) => {
      const target = event.target as HTMLElement | null;
      if (!target?.closest('.row-menu')) openMenuId = null;
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') openMenuId = null;
    };
    window.addEventListener('pointerdown', onPointerDown);
    window.addEventListener('keydown', onKeyDown);
    return () => {
      window.removeEventListener('pointerdown', onPointerDown);
      window.removeEventListener('keydown', onKeyDown);
    };
  });

  function canOpenFolder(repo: Repository) {
    return repo.actualPath !== null && repo.identityVerified;
  }

  async function openFolder(repo: Repository, action?: 'terminal' | 'editor' | 'path') {
    if (busy || openingFolder || !canOpenFolder(repo)) return;
    openMenuId = null;
    openingFolder = repo.id;
    folderError = null;
    folderNotice = null;
    try {
      const result = await accessRepositoryFolder(workspaceId, repo.id, action);
      if (action === 'path' && result.path) {
        try {
          await navigator.clipboard.writeText(result.path);
          toasts.completed('path.copy');
        } catch {
          folderNotice = { repositoryId: repo.id, path: result.path };
        }
      }
    } catch (cause) {
      folderError = { repositoryId: repo.id, message: feedback('ui:projectTree.openFolderError', cause) };
    } finally {
      openingFolder = null;
    }
  }
</script>

{#snippet projectLabel(row: Row)}
  <span class="project-icon" class:row-leading={row.kind === 'repo'}>
    {#if row.kind === 'category'}<Folder size={20} strokeWidth={1.7} aria-hidden="true" />
    {:else}<GitBranch size={18} strokeWidth={1.7} aria-hidden="true" />{/if}
  </span>
  <span class="project-info">
    <strong class="project-title">{row.kind === 'category' ? row.item.name : row.item.directoryName}</strong>
    {#if row.item.actualPath && row.item.actualPath !== row.item.desiredPath}
      <span class="actual-path">{$i18n.t('ui:git.actual', { value: row.item.actualPath })}</span>
    {/if}
    {#if row.kind === 'repo'}
      <ProjectMetadata tags={row.item.tags} description={row.item.description} activeTag={tag}
        onselecttag={next => { tag = next; resetFiltersView(); }} />
    {/if}
  </span>
{/snippet}

<div class="project-filters">
  <label class="project-search">
    <Search size={18} strokeWidth={1.8} aria-hidden="true" />
    <input type="search" aria-label={$i18n.t('ui:projectTree.find')} bind:value={query}
      placeholder={$i18n.t('ui:projectTree.searchPlaceholder')} oninput={resetFiltersView} disabled={busy} />
  </label>
  {#if tagCounts.size}
    <select class="tag-filter" aria-label={$i18n.t('ui:projectTree.filterByTag')} bind:value={tag}
      onchange={resetFiltersView} disabled={busy || (!tagOptions.length && extraSelectedTag === undefined)}>
      <option value="">{$i18n.t('ui:projectTree.allTags')}</option>
      {#if extraSelectedTag !== undefined}
        <option value={tag}>{$i18n.t('ui:projectTree.tagCount', { value: tag, count: extraSelectedTag })}</option>
      {/if}
      {#each tagOptions as option (option.value)}
        <option value={option.value}>{$i18n.t('ui:projectTree.tagCount', { value: option.value, count: option.count })}</option>
      {/each}
    </select>
  {/if}
  {#if repositories.length}
    <select class="git-status-filter" aria-label={$i18n.t('ui:projectTree.filterByGitStatus')} bind:value={gitFilter}
      onchange={resetFiltersView} disabled={busy}>
      <option value="">{$i18n.t('ui:projectTree.allGitStatuses')}</option>
      <option value="outgoing">{$i18n.t('ui:projectTree.outgoingOnly')}</option>
      <option value="incoming">{$i18n.t('ui:projectTree.incomingOnly')}</option>
      <option value="dirty">{$i18n.t('ui:projectTree.uncommittedOnly')}</option>
    </select>
  {/if}
  <label class="project-checkbox">
    <input type="checkbox" bind:checked={attention} onchange={resetFiltersView} disabled={busy} />
    <span>{$i18n.t('ui:projectTree.attentionOnly')}</span>
  </label>
  {#if archiveTargets}
    <label class="project-checkbox">
      <input type="checkbox" bind:checked={hideArchived} onchange={resetFiltersView} disabled={busy} />
      <span>{$i18n.t('ui:projectTree.hideArchived')}</span>
    </label>
  {/if}
  {#if hasActiveFilters}
    <button type="button" class="tree-toggle" onclick={clearAllFilters} disabled={busy}>
      {$i18n.t('ui:projectTree.clearFilters')}
    </button>
  {/if}
  {#if folderIds.length}
    <div class="tree-actions">
      <button class="tree-toggle" type="button" onclick={() => setClosedFolders(new Set())}
        disabled={busy || !hasCollapsedFolders}>
        {$i18n.t('ui:projectTree.expandAll')}
      </button>
      <button class="tree-toggle" type="button" onclick={() => setClosedFolders(new Set(folderIds))}
        disabled={busy || !hasExpandedFolders}>
        {$i18n.t('ui:projectTree.collapseAll')}
      </button>
    </div>
  {/if}
</div>
{#if selectedHiddenCount}
  <p class="hidden-selection" role="status">
    {$i18n.t('ui:projects.hiddenSelection', { visible: selectedVisibleCount, hidden: selectedHiddenCount })}
  </p>
{/if}
{#if hideArchived && archiveTargets}
  <div class="archive-feedback">
    <p role="status">{archiveState === 'ready'
      ? $i18n.t('ui:projectTree.archiveHidden', { count: archivedIds.size })
      : $i18n.t(archiveState === 'loading' ? 'ui:projectTree.archiveLoading'
        : archiveState === 'partial' ? 'ui:projectTree.archivePartial' : 'ui:projectTree.archiveFailed')}</p>
    {#if archiveState === 'partial' || archiveState === 'failed'}
      <button type="button" onclick={() => archiveRetry++} disabled={busy}>{$i18n.t('ui:projectTree.archiveRetry')}</button>
    {/if}
  </div>
{/if}

<!-- svelte-ignore a11y_no_redundant_roles (Preserve table semantics when the rows stack on narrow screens.) -->
<Pagination {page} {pageCount} label={$i18n.t('ui:projectTree.pages')} onpage={value => page = value} disabled={busy} />
<table role="table" bind:this={tree} aria-label={$i18n.t('ui:projectTree.hierarchy')}>
  <colgroup>
    <col class="select-column" />
    <col />
    <col class="branch-column" />
    <col class="count-column" />
    <col class="count-column" />
    <col class="status-column" />
    <col class="action-column" class:has-folder-actions={hasFolderActions} />
  </colgroup>
  <!-- svelte-ignore a11y_no_redundant_roles -->
  <thead role="rowgroup">
    <!-- svelte-ignore a11y_no_redundant_roles -->
    <tr role="row">
      <th scope="col" role="columnheader" class="row-select">
        <span class="row-leading">
          <input type="checkbox" aria-label={$i18n.t('ui:projects.selectVisible')} checked={allVisibleSelected}
            indeterminate={someVisibleSelected && !allVisibleSelected}
            onchange={event => selectVisible(event.currentTarget.checked)}
            disabled={busy || !visibleIds.length} />
        </span>
      </th>
      <th scope="col" role="columnheader" aria-sort={sortBy === 'name' ? (sortDir === 'asc' ? 'ascending' : 'descending') : 'none'}>
        <button type="button" class="sort-header" onclick={() => toggleSort('name')} aria-label={$i18n.t('ui:projectTree.sortBy', { column: $i18n.t('ui:app.projects') })}>
          <span class="project-title">{$i18n.t('ui:app.projects')}</span>
          <ArrowUpDown size={13} aria-hidden="true" />
        </button>
      </th>
      <th scope="col" role="columnheader" aria-sort={sortBy === 'branch' ? (sortDir === 'asc' ? 'ascending' : 'descending') : 'none'}>
        <button type="button" class="sort-header" onclick={() => toggleSort('branch')} aria-label={$i18n.t('ui:projectTree.sortBy', { column: $i18n.t('ui:projects.branch') })}>
          <span>{$i18n.t('ui:projects.branch')}</span>
          <ArrowUpDown size={13} aria-hidden="true" />
        </button>
      </th>
      <th scope="col" role="columnheader" aria-sort={sortBy === 'incoming' ? (sortDir === 'asc' ? 'ascending' : 'descending') : 'none'}>
        <button type="button" class="sort-header" onclick={() => toggleSort('incoming')} aria-label={$i18n.t('ui:projectTree.sortBy', { column: $i18n.t('ui:projects.incoming') })}>
          <span>{$i18n.t('ui:projects.incoming')}</span>
          <ArrowUpDown size={13} aria-hidden="true" />
        </button>
      </th>
      <th scope="col" role="columnheader" aria-sort={sortBy === 'outgoing' ? (sortDir === 'asc' ? 'ascending' : 'descending') : 'none'}>
        <button type="button" class="sort-header" onclick={() => toggleSort('outgoing')} aria-label={$i18n.t('ui:projectTree.sortBy', { column: $i18n.t('ui:projects.outgoing') })}>
          <span>{$i18n.t('ui:projects.outgoing')}</span>
          <ArrowUpDown size={13} aria-hidden="true" />
        </button>
      </th>
      <th scope="col" role="columnheader" aria-sort={sortBy === 'status' ? (sortDir === 'asc' ? 'ascending' : 'descending') : 'none'}>
        <button type="button" class="sort-header" onclick={() => toggleSort('status')} aria-label={$i18n.t('ui:projectTree.sortBy', { column: $i18n.t('ui:projects.status') })}>
          <span>{$i18n.t('ui:projects.status')}</span>
          <ArrowUpDown size={13} aria-hidden="true" />
        </button>
      </th>
      <th scope="col" role="columnheader" aria-label={$i18n.t('ui:projects.rowActions')}></th>
    </tr>
  </thead>
  <!-- svelte-ignore a11y_no_redundant_roles -->
  <tbody role="rowgroup">
    {#each pageRows as row (row.item.id)}
      {@const item = row.item}
      {@const branch = row.kind === 'repo' ? statusById.get(item.id) : undefined}
      {@const checked = selectedIds.has(item.id)}
      {@const diverged = (branch?.incoming ?? 0) > 0 && (branch?.outgoing ?? 0) > 0}
      {@const statusText = branch?.error?.code === 'GIT_DETACHED_HEAD'
        ? $i18n.t('ui:projects.detached')
        : branch?.error?.code === 'GIT_UPSTREAM_MISSING'
          ? $i18n.t('ui:git.noUpstream')
          : branch && branch.state !== 'fresh'
            ? label($i18n.t, branch.state)
            : ''}
      <!-- svelte-ignore a11y_no_redundant_roles -->
      <tr role="row" class="project-entry" class:category-row={row.kind === 'category'}
        class:git-repository={row.kind === 'repo'} class:checked
        data-entity={item.id} data-path={item.desiredPath} tabindex={row.kind === 'repo' ? -1 : undefined}>
        <td role="cell" class="row-select">
          {#if row.kind === 'repo'}
            <span class="row-leading">
              <input type="checkbox" aria-label={$i18n.t('ui:projects.selectRepository', { path: item.desiredPath })} {checked}
                disabled={busy} onchange={event => choose(item.id, event.currentTarget.checked)} />
            </span>
          {/if}
        </td>
        <th scope="row" role="rowheader" class="row-name">
          {#if row.kind === 'category' && row.hasChildren}
            {@const expanded = !closed.has(item.id)}
            <button type="button" class="project-name folder-toggle" style:--depth={Math.min(row.depth, 5)}
              aria-expanded={expanded} aria-label={$i18n.t(expanded ? 'ui:projectTree.collapse' : 'ui:projectTree.expand', { name: row.item.name })}
              onclick={() => toggleFolder(item.id)} disabled={busy}>
              <span class="project-disclosure">
                {#if expanded}<ChevronDown size={16} aria-hidden="true" />
                {:else}<ChevronRight size={16} aria-hidden="true" />{/if}
              </span>
              {@render projectLabel(row)}
            </button>
          {:else}
            <span class="project-name" style:--depth={Math.min(row.depth, 5)}>
              {@render projectLabel(row)}
            </span>
          {/if}
        </th>
        {#if row.kind === 'category'}
          <td role="cell" class="row-status category-status" colspan="4">
            {#if item.unapplied}<span class="needs-review">{$i18n.t('ui:projectTree.needsReview')}</span>{/if}
          </td>
        {:else}
          <td role="cell" class="row-branch"><span class="mobile-label">{$i18n.t('ui:projects.branch')}</span>{branch?.branch ?? '—'}</td>
          <td role="cell" class="row-incoming"><span class="mobile-label">{$i18n.t('ui:projects.incoming')}</span>{branch?.incoming ?? '—'}</td>
          <td role="cell" class="row-outgoing"><span class="mobile-label">{$i18n.t('ui:projects.outgoing')}</span>{branch?.outgoing ?? '—'}</td>
          <td role="cell" class="row-status">
            {#if row.item.actualPath === null}
              <span>{$i18n.t(row.item.github ? 'ui:projectTree.notCloned' : 'ui:projectTree.notBound')}</span>
            {:else}
              {#if item.unapplied}<span class="needs-review">{$i18n.t('ui:projectTree.needsReview')}</span>{/if}
              {#if statusText && (!item.unapplied || branch?.state !== 'unavailable')}<span>{statusText}</span>{/if}
              {#if branch?.state === 'stale' && (branch.error?.code === 'GIT_DETACHED_HEAD' || branch.error?.code === 'GIT_UPSTREAM_MISSING')}
                <span>{label($i18n.t, 'stale')}</span>
              {/if}
              {#if branch?.dirty}<span>{$i18n.t('ui:git.localChanges')}</span>{/if}
              {#if diverged}
                <span>{$i18n.t('ui:projects.diverged')}</span>
              {/if}
              {#if !item.unapplied && !statusText && !branch?.dirty && !diverged}
                <span>{$i18n.t(branch ? 'ui:projects.clean' : 'ui:git.unknown')}</span>
              {/if}
            {/if}
            {#if folderNotice?.repositoryId === item.id}
              <p role="status">{#if folderNotice.path}<code class="root-path">{folderNotice.path}</code>
                {:else}{$i18n.t('ui:projectTree.pathCopied')}{/if}</p>
            {/if}
            {#if folderError?.repositoryId === item.id}
              <p class="error folder-error" role="alert">{renderFeedback($i18n, folderError.message)}</p>
            {/if}
          </td>
        {/if}
        <td role="cell" class="row-action">
          <div class="row-buttons">
            {#if row.kind === 'repo' && canOpenFolder(row.item)}
              <button type="button" class="open-folder" title={$i18n.t('ui:projectTree.openFolder')}
                aria-label={$i18n.t('ui:projectTree.openRepositoryFolder', { name: row.item.directoryName })}
                disabled={busy || openingFolder !== null} onclick={() => openFolder(row.item)}>
                <FolderOpen size={16} aria-hidden="true" />
                <span>{$i18n.t('ui:projectTree.openFolder')}</span>
              </button>
            {/if}
            {#if row.kind === 'repo' && row.item.actualPath === null && row.item.github}
              <button type="button" class="open-folder" title={$i18n.t('ui:projectTree.rowClone')}
                aria-label={$i18n.t('ui:projectTree.previewCloneFor', { name: row.item.directoryName })}
                disabled={busy} onclick={event => onclone(item.id, event.currentTarget)}>
                <Download size={16} aria-hidden="true" />
                <span>{$i18n.t('ui:projectTree.rowClone')}</span>
              </button>
            {/if}
            <button type="button" aria-label={$i18n.t(row.kind === 'category' ? 'ui:projectTree.editCategory' : 'ui:projectTree.editRepo')}
              disabled={busy} onclick={event => onedit(row.kind, item, event.currentTarget)}>
              {$i18n.t('ui:projects.edit')}
            </button>
            {#if row.kind === 'repo' && (row.item.github || canOpenFolder(row.item))}
              {@const repo = row.item}
              {@const menuOpen = openMenuId === repo.id}
              <div class="row-menu">
                <button type="button" class="row-menu-trigger" aria-expanded={menuOpen} aria-haspopup="menu"
                  aria-label={$i18n.t('ui:projectTree.moreActions', { name: repo.directoryName })}
                  onclick={() => { openMenuId = menuOpen ? null : repo.id; }}>
                  <Ellipsis size={17} aria-hidden="true" />
                </button>
                {#if menuOpen}
                  <div class="row-menu-items" role="menu">
                    {#if repo.github?.host.toLowerCase() === 'github.com'}
                      <a role="menuitem" href={'https://github.com/' + encodeURIComponent(repo.github.owner) + '/' + encodeURIComponent(repo.github.name)}
                        target="_blank" rel="noopener noreferrer" onclick={() => { openMenuId = null; }}>{$i18n.t('ui:projectTree.viewGitHub')}</a>
                    {/if}
                    {#if canOpenFolder(repo)}
                      {#if onquickfetch}
                        <button type="button" role="menuitem" onclick={() => { openMenuId = null; onquickfetch(repo.id); }} disabled={busy}>{$i18n.t('ui:projectTree.quickFetch')}</button>
                      {/if}
                      <button type="button" role="menuitem" onclick={() => openFolder(repo, 'terminal')} disabled={busy || !!openingFolder}>{$i18n.t('ui:projectTree.openTerminal')}</button>
                      <button type="button" role="menuitem" onclick={() => openFolder(repo, 'editor')} disabled={busy || !!openingFolder}>{$i18n.t('ui:projectTree.openEditor')}</button>
                      <button type="button" role="menuitem" onclick={() => openFolder(repo, 'path')} disabled={busy || !!openingFolder}>{$i18n.t('ui:projectTree.copyPath')}</button>
                      {#if repo.github}
                        <button type="button" role="menuitem" onclick={event => {
                          const menuButton = event.currentTarget.closest('.row-menu')?.querySelector<HTMLButtonElement>('.row-menu-trigger');
                          openMenuId = null;
                          onremovecheckout(repo, menuButton ?? event.currentTarget);
                        }} disabled={busy}>{$i18n.t('ui:projectTree.removeCheckout')}</button>
                      {/if}
                    {/if}
                  </div>
                {/if}
              </div>
            {/if}
          </div>
        </td>
      </tr>
    {/each}
  </tbody>
</table>
<Pagination {page} {pageCount} label={$i18n.t('ui:projectTree.pages')} onpage={value => page = value} disabled={busy} />
{#if !rows.length}
  <p class="empty-projects">{categories.length || repositories.length
    ? $i18n.t('ui:projectTree.noMatches')
    : $i18n.t('ui:projectTree.noProjects')}</p>
{/if}
{#if categories.some(item => item.unapplied) || repositories.some(item => item.unapplied)}
  <p class="directory-note"><a href="#/catalog-sync">{$i18n.t('ui:projectTree.reviewPlacement')}</a></p>
{/if}

<style>
  .project-filters {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.75rem 1.875rem;
    padding-block: 1rem 1.25rem;
    border-block-start: 1px solid var(--line);
  }
  .project-search {
    position: relative;
    display: flex;
    align-items: center;
    width: min(100%, 21.5rem);
    color: var(--text-muted);
  }
  .project-search :global(svg) { position: absolute; inset-inline-start: 0.75rem; pointer-events: none; }
  .project-search input[type='search'] { padding-inline-start: 2.75rem; }
  .project-filters .tag-filter { width: min(100%, 14rem); }
  .hidden-selection { margin: 0.5rem 0; color: var(--text-muted); }
  .project-filters .git-status-filter { width: min(100%, 15rem); }
  .project-checkbox { display: flex; align-items: center; gap: 0.5rem; }
  .archive-feedback { display: flex; flex-wrap: wrap; align-items: center; gap: 0.5rem 0.75rem; margin-block-end: 0.75rem; color: var(--text-muted); }
  .archive-feedback p { margin: 0; }
  .tree-actions { display: flex; flex-wrap: wrap; align-items: center; gap: 0.5rem; margin-inline-start: auto; }
  .project-checkbox input[type='checkbox'], .row-leading input[type='checkbox'] {
    width: 1.125rem;
    height: 1.125rem;
    flex: none;
    margin: 0;
    accent-color: var(--accent);
  }
  table { width: 100%; border-collapse: collapse; table-layout: fixed; }
  th, td { padding: 0.5rem 0.5rem; text-align: start; border-block: 1px solid var(--line); overflow-wrap: anywhere; }
  thead th { padding-block: 0.625rem; font-weight: 650; }
  tbody .row-select, .git-repository .row-name { vertical-align: top; }
  .row-leading { display: flex; flex: none; align-items: center; min-block-size: 1lh; }
  .project-title { display: block; }
  .select-column { width: 2.875rem; }
  .branch-column { width: 12%; }
  .count-column { width: 6.25rem; }
  .status-column { width: 16%; }
  .action-column { width: 5rem; }
  .action-column.has-folder-actions { width: 12.5rem; }
  .sort-header {
    display: inline-flex;
    align-items: center;
    gap: 0.25rem;
    min-height: 0;
    padding: 0;
    border: 0;
    background: transparent;
    font: inherit;
    color: inherit;
    cursor: pointer;
  }
  .sort-header :global(svg) { opacity: 0.55; flex: none; }
  th[aria-sort='ascending'] .sort-header :global(svg),
  th[aria-sort='descending'] .sort-header :global(svg) { opacity: 1; color: var(--accent-edge); }
  .project-name {
    display: grid;
    grid-template-columns: 1rem 1.25rem minmax(0, 1fr);
    align-items: center;
    gap: 0.5rem;
    padding-inline-start: calc(var(--depth) * 1.5rem);
  }
  .project-disclosure, .project-icon, .project-info { grid-row: 1; }
  .project-disclosure { grid-column: 1; display: flex; color: var(--text-muted); }
  .project-icon { grid-column: 2; display: flex; justify-content: center; }
  .project-info { grid-column: 3; }
  .project-name :global(svg) { flex-shrink: 0; }
  .project-name strong { font-weight: 650; }
  .git-repository .project-name { align-items: flex-start; }
  .folder-toggle {
    width: 100%;
    min-height: 2.75rem;
    padding-block: 0;
    padding-inline-end: 0.25rem;
    border: 0;
    background: transparent;
    color: inherit;
    font: inherit;
    text-align: start;
    overflow-wrap: anywhere;
  }
  .folder-toggle:not(:disabled):hover { background: transparent; }
  .category-row th { padding-block: 0.75rem; }
  .category-row th:has(.folder-toggle) { padding-block: 0.25rem; }
  .category-row strong { font-size: 1.125rem; }
  .row-branch, .row-status, .actual-path { color: var(--text-muted); }
  .row-status span { display: block; }
  .row-incoming, .row-outgoing { font-variant-numeric: tabular-nums; }
  .actual-path { display: block; margin-block-start: 0.1875rem; font-size: var(--text-secondary); font-weight: 400; }
  .row-action { text-align: end; }
  .row-menu { position: relative; }
  .row-menu-trigger { box-sizing: border-box; display: grid; place-items: center; width: 2rem; min-height: 2rem; padding: 0; border: 1px solid var(--line); border-radius: .4rem; cursor: pointer; }
  .row-menu-items { position: absolute; z-index: 12; inset-inline-end: 0; inset-block-start: calc(100% + 0.25rem); display: grid; min-width: 11rem; gap: .25rem; padding: .45rem; border: 1px solid var(--line); border-radius: .5rem; background: var(--bg); text-align: start; }
  .row-menu-items :is(a, button) { justify-content: flex-start; padding: .35rem .55rem; white-space: nowrap; }
  .row-menu-items button { border: 0; }
  .row-menu-items a { display: block; }
  .row-buttons { display: flex; justify-content: flex-end; gap: 0.375rem; }
  .row-action button { min-height: 2rem; padding: 0.25rem 0.625rem; }
  .open-folder { gap: 0.375rem; white-space: nowrap; }
  .open-folder :global(svg) { flex: none; }
  .folder-error { margin: 0.375rem 0 0; font-size: var(--text-small); }
  .checked { background: color-mix(in srgb, var(--accent-soft), var(--bg) 35%); }
  .project-entry:hover:not(.checked) { background: var(--subtle); }
  .needs-review { color: var(--warning); }
  .empty-projects { padding-block: 0.75rem; color: var(--text-muted); }
  .mobile-label { display: none; }

  @media (max-width: 68rem) {
    thead { position: relative; }
    .select-column { width: 2.25rem; }
    .action-column.has-folder-actions { width: 8rem; }
    .open-folder span { display: none; }
    .project-name { padding-inline-start: calc(var(--depth) * 0.65rem); }
  }
  @media (max-width: 48rem) {
    .tree-actions { margin-inline-start: 0; }
    colgroup { display: none; }
    table, tbody { display: block; }
    thead, .project-entry {
      display: grid;
      grid-template-columns: 1.5rem repeat(2, minmax(0, 1fr)) auto;
      gap: 0.375rem 0.625rem;
      align-items: start;
      padding: 0.625rem 0.375rem;
      border-block-start: 1px solid var(--line);
    }
    thead tr { display: contents; }
    thead th:nth-child(n + 3) { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
    th, td, thead th, .category-row th { border: 0; padding: 0; }
    .row-select { grid-column: 1; grid-row: 1; }
    .row-name { grid-column: 2 / 4; grid-row: 1; }
    .row-action { grid-column: 4; grid-row: 1; }
    .row-branch { grid-column: 2; grid-row: 2; }
    .row-incoming { grid-column: 3; grid-row: 2; }
    .row-outgoing { grid-column: 4; grid-row: 2; min-width: 4.625rem; }
    .row-status { grid-column: 2 / -1; }
    .row-status span { display: inline-block; margin-inline-end: 0.625rem; }
    .category-status:empty { display: none; }
    .mobile-label { display: block; font-size: var(--text-small); color: var(--text-muted); }
    .project-name { padding-inline-start: calc(var(--depth) * 0.375rem); }
  }
</style>
