<script lang="ts">
  import EnvironmentPanel from './EnvironmentPanel.svelte';
  import { onMount, tick, untrack } from 'svelte';
  import Folder from '@lucide/svelte/icons/folder';
  import GitBranch from '@lucide/svelte/icons/git-branch';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import Search from '@lucide/svelte/icons/search';
  import GitHub from './GitHub.svelte';
  import SyncRepositoryPicker from './SyncRepositoryPicker.svelte';
  import WorkspaceFolderField from './WorkspaceFolderField.svelte';
  import CatalogCheckHistory from './CatalogCheckHistory.svelte';
  import CloneCompletion from './CloneCompletion.svelte';
  import WorkspaceTransfer from './WorkspaceTransfer.svelte';
  import MigrationRehearsal from './MigrationRehearsal.svelte';
  import RestoreProfiles from './RestoreProfiles.svelte';
  import PinnedRestore from './PinnedRestore.svelte';
  import { createRestoreFlow, offlineStages, restoreStages, restoreStageLabels } from './restore-flow.svelte';
  import RestoreInventory, { type RestoreState } from './RestoreInventory.svelte';
  import SavedRestoreReview from './SavedRestoreReview.svelte';
  import RestoreProgressPanel from './RestoreProgress.svelte';
  import CommitReference from './CommitReference.svelte';
  import { localPath, type CloneResult } from './project-paths';
  import type { Category } from './ProjectTree.svelte';
  import ProjectMetadata, { type RepositoryMetadata } from './ProjectMetadata.svelte';
  import WorkspaceReadiness from './WorkspaceReadiness.svelte';
  import GitLabMapping from './GitLabMapping.svelte';
  import { command, commandOutcome, saveCatalogAutoUpload, readRestoreInventory, readRestoreSelection, readSyncTransferHistory, readRestoreNext, saveRestoreSelection, type SavedRestoreCheckout, type SavedRestoreReviewResult, type WorkspaceRestoreOverview, type RestoreNextAction, type SavedRestoreReviewRow, type RestoreInventoryPage, type RestoreProject, type RestoreProgress, type RestoreSelection, type AutoSyncActivity, type PendingPlacement, type PlacementPage, type SyncPlacements, type SyncStatus, type Workspace, type WorkspaceListing } from './api';
  import type { CatalogAutomationIssue, CatalogTransferRecovery, RestoreOutcome } from './api';
  import { watchChanges } from './changes';
  import Pagination from './Pagination.svelte';
  import { i18n } from './i18n';
  import { feedback, label, renderFeedback, type Feedback } from './ui-text';
  import { useToasts } from './toasts';

  interface Problem { code?: string; entityId?: string; message: string }
  type Configuration = NonNullable<SyncStatus['configuration']>;
  interface Conflict {
    id?: string;
    code: string;
    message?: string;
    field?: string;
    local?: unknown;
    remote?: unknown;
    choices?: string[];
  }
  interface CatalogCategory { id: string; parentId: string | null; name: string }
  interface CatalogRepository extends RepositoryMetadata {
    id: string;
    categoryId: string | null;
    directoryName: string;
    github: { host: string; owner: string; name: string } | null;
  }
  interface CatalogWorkspace extends Pick<Workspace, 'id' | 'name'> {
    categories: CatalogCategory[];
    repositories: CatalogRepository[];
  }
  interface CatalogGroup {
    id: string | null;
    path: string;
    repositories: CatalogRepository[];
  }
  interface Preview {
    command: string;
    arguments?: { repositoryId?: string; alternateName?: string };
    plan?: { id: string; state: string; catalogRevision?: string; localStateRevision?: string; conflicts: Conflict[]; actions?: { kind: string; path?: string; from?: string; to?: string; target?: string }[] };
    configuration?: Configuration;
    root?: string;
    targets?: CloneTarget[];
    workspaces?: CatalogWorkspace[];
    gitLabMappings?: { workspaceId: string; repositoryId: string; project: string }[];
    catalogChanges?: { added: number; changed: number; removed: number };
    physicalPlacementIsSeparate?: boolean;
  }
  interface CloneTarget {
    gitlab?: string;
    path: string;
    createParents?: string[];
    repository: { id: string; directoryName: string; categoryId: string | null };
    error: Problem | null;
  }
  interface ClonePlacement {
    repositoryIds: string[];
    path: string;
    kind: 'verify' | 'alternate';
  }
  interface AlternatePlacement {
    repositoryId: string;
    name: string;
    category: string;
    categories: Category[];
  }
  interface Operation {
    id: string;
    command: string;
    state: string;
    metadataAccepted: boolean;
    commit: string;
    startedAt: string;
    finishedAt: string | null;
    trigger: 'automatic' | 'manual';
    repository: { owner: string; name: string };
    error: Problem | null;
    recovery: CatalogTransferRecovery;
  }
  interface Review {
    slot: string;
    preview: Preview;
    workspaceId?: string;
    clonePlacement?: ClonePlacement;
    relatedPlacements?: PendingPlacement[];
    restoreRevision?: string;
    createArgs?: { owner: string; name: string; branch: string; transport: string };
  }

  const commandLabels = {
    'sync.create': 'ui:sync.createPrivate',
    'sync.connect': 'ui:sync.connection',
    'sync.upload': 'ui:sync.catalogUpload',
    'sync.download': 'ui:sync.catalogDownload',
    'workspace.attach': 'ui:sync.assignRoots',
    'category.place': 'ui:sync.folderPlacement',
    'repo.place': 'ui:sync.repositoryPlacement',
    'repo.bind': 'ui:label.repo.bind',
    'repo.edit': 'ui:sync.alternateClonePlacement',
    'repo.clone': 'ui:sync.clone',
    'orphan.remove': 'ui:sync.orphanPolicy'
  } as const;
  const applyLabels = {
    'sync.create': 'ui:sync.applyCreate',
    'sync.connect': 'ui:sync.applyConnection',
    'sync.upload': 'ui:sync.applyUpload',
    'sync.download': 'ui:sync.applyDownload',
    'workspace.attach': 'ui:sync.applyRoot',
    'category.place': 'ui:sync.applyFolder',
    'repo.place': 'ui:sync.applyRepository',
    'repo.bind': 'ui:restore.bind',
    'repo.edit': 'ui:sync.saveClonePlacement',
    'orphan.remove': 'ui:sync.applyOrphan'
  } as const;
  const transfers = [
    { command: 'sync.upload', title: 'ui:sync.upload', direction: 'ui:sync.uploadDirection', button: 'ui:sync.previewUpload' },
    { command: 'sync.download', title: 'ui:sync.download', direction: 'ui:sync.downloadDirection', button: 'ui:sync.previewDownload' }
  ] as const;
  const placementTypes = {
    'repo.clone': { label: commandLabels['repo.clone'], preview: 'ui:sync.previewClone' },
    'category.place': { label: commandLabels['category.place'], preview: 'ui:sync.previewPlacement' },
    'repo.place': { label: commandLabels['repo.place'], preview: 'ui:sync.previewRepositoryPlacement' },
    'local-binding': { label: 'ui:sync.localBindingNeeded', preview: null }
  } as const;
  type PlacementType = keyof typeof placementTypes;
  const toasts = useToasts();
  let { status = $bindable(null), listing = null, autoSync, targetWorkspaceId, targetTask, restoring, offlineRestore, active }: {
    status: SyncStatus | null;
    listing?: WorkspaceListing | null;
    autoSync: AutoSyncActivity | null;
    targetWorkspaceId: string | null;
    targetTask: 'root' | 'placement' | null;
    restoring: boolean;
    offlineRestore: boolean;
    active: boolean;
  } = $props();
  let connected = $derived(status?.connected ? status.configuration : null);
  let hasLocalWork = $derived(status && (
    status.pending || status.recorded || status.unconfiguredWorkspaces.length || status.orphanBindings.length
  ));
  let pinnedReviewGeneration = $state(0);
  let rehearsalGeneration = $state(0);
  let rehearsalImport = $state<{ source: File }>();
  let bundleRestore = $state<{ workspaceId: string; source: File }>();
  function openBundleRestore(workspaceId: string, source: File) {
    bundleRestore = { workspaceId, source };
  }
  const flow = createRestoreFlow({
    restoring: () => restoring, offlineRestore: () => offlineRestore,
    status: () => status, connected: () => connected, targetWorkspaceId: () => targetWorkspaceId
  });
  const restoreStage = $derived(flow.stage);
  const restoreStageIndex = $derived(flow.index);

  let busy = $state(false);
  let cloneAttempt = $state<{ workspaceId: string; planId: string } | null>(null);
  let restoreOutcome = $state<RestoreOutcome | null>(null);
  let autoUploadSaving = $state(false);
  let autoUploadError = $state<Feedback>('');
  let autoUploadSaved = $state<{ connection: string; enabled: boolean } | null>(null);
  const autoUpload = $derived(autoSync?.upload);
  const autoUploadEnabled = $derived(autoUploadSaved && autoUploadSaved.connection === autoUpload?.connection
    ? autoUploadSaved.enabled : autoUpload?.enabled === true);
  $effect(() => {
    if (autoUploadSaved && (autoUploadSaved.connection !== autoUpload?.connection || autoUploadSaved.enabled === autoUpload?.enabled)) {
      autoUploadSaved = null;
    }
  });

  async function changeAutomaticUpload() {
    if (!autoUpload?.connection || autoUploadSaving) return;
    autoUploadSaving = true;
    autoUploadError = '';
    try {
      autoUploadSaved = await saveCatalogAutoUpload(autoUpload.connection, !autoUploadEnabled);
    } catch (cause) {
      autoUploadError = feedback('ui:sync.autoUploadSaveFailed', cause);
    } finally {
      autoUploadSaving = false;
    }
  }

  let restoreOutcomeError = $state<Feedback>('');
  let error = $state<Feedback>('');
  let errorPanel = $state<HTMLElement>();
  let transferHistoryHeading = $state<HTMLElement>();
  let message = $state<Feedback>('');
  let editing = $state(false);
  let owner = $state('');
  let repository = $state('');
  let branch = $state('main');
  let transport = $state('https');
  let creating = $state(false);
  let review = $state<Review | null>(null);
  let reviewPanel = $state<HTMLElement>();
  let reviewOrigin: HTMLElement | null = null;
  let alternate = $state<AlternatePlacement | null>(null);
  let decisions = $state<Record<string, string>>({});
  let roots = $state<Record<string, string>>({});
  let orphanPolicies = $state<Record<string, string>>({});
  let orphanRisk = $state<Record<string, boolean>>({});
  let history = $state<Operation[] | null>(null);
  const transferTime = $derived(new Intl.DateTimeFormat($i18n.locale, { dateStyle: 'medium', timeStyle: 'short' }));
  let abort = $state<AbortController | null>(null);
  let refreshRequest = 0;
  let placementInput = $state('');
  let placementQuery = $state('');
  let placementFilter = $state<PlacementType | ''>('');
  let placementWorkspace = $state('');
  let placementPage = $state(1);
  let placementRecorded = $state(false);
  let placementData = $state<{ page: PlacementPage; workspace: string } | null>(null);
  let placementLoading = $state(false);
  let placementError = $state<Feedback>('');
  let placementRefresh = $state(0);
  const placementBatchSlot = 'placement-batch';
  const placementBatchLimit = 128;
  let selectedItems = $state<PendingPlacement[]>([]);
  const selectedPlacements = $derived(selectedItems.map(item => item.entityId));
  const workspaceNames = $derived(new Map((listing?.workspaces ?? []).map(ws => [ws.id, ws.name])));
  const placementWorkspaces = $derived(status?.workspaces.filter(ws => ws.pending || ws.recorded) ?? []);
  type RestoreEvidence = Pick<SavedRestoreReviewResult, 'catalogRevision' | 'localStateRevision'>;
  let checkoutSearch = $state<{
    action: RestoreNextAction;
    row: SavedRestoreReviewRow;
    matches: SavedRestoreCheckout[];
    evidence: RestoreEvidence;
    preferredOnly: boolean;
  } | null>(null);
  let boundProject = $state<{ workspace: string; repository: string } | null>(null);
  let restoreOpen = $state(false);
  let restoreWorkspaceChoice = $state('');
  let restoreProjectId = $state('');
  let restoreInventory = $state<RestoreInventoryPage | null>(null);
  let restoreSearch = $state('');
  let restorePage = $state(1);
  let restoreInventoryError = $state<Feedback>('');
  let savedSelection = $state<RestoreSelection | null>(null);
  const restoreBatchSlot = 'restore-batch';
  let savedReview = $state<WorkspaceRestoreOverview | null>(null);
  let savedPreferredOnly = $state(false);
  let savedReviewError = $state<Feedback>('');
  let restoreProgress = $state<RestoreProgress | null>(null);
  let restoreProgressError = $state<Feedback>('');
  let selectedRestoreIDs = $state<string[]>([]);
  let savedOnly = $state(false);
  let restoreSelectionError = $state<Feedback>('');
  let restoreSelectionSaved = $state(false);
  let selectionReload = $state(0);
  let progressReload = $state(0);
  let selectionRequest = 0;
  let lastSelectionWorkspace = '';
  const selectionChanged = $derived(savedSelection !== null &&
    (selectedRestoreIDs.length !== savedSelection.entries.length ||
      savedSelection.entries.some(item => !selectedRestoreIDs.includes(item.id))));
  const canSaveSelection = $derived(selectionChanged || savedSelection?.entries.some(
    item => item.desiredPath !== undefined && item.desiredPath !== item.previousPath
  ));
  const restoreWorkspaces = $derived((listing?.workspaces ?? []).filter(ws => ws.root && (!offlineRestore || ws.id === targetWorkspaceId)));
  const restoreWorkspace = $derived(restoreWorkspaces.find(ws => ws.id === restoreWorkspaceChoice) ??
    restoreWorkspaces.find(ws => ws.id === listing?.activeWorkspaceId) ?? restoreWorkspaces[0]);
  const restoreProjects = $derived(restoreWorkspace && restoreInventory?.workspaceId === restoreWorkspace.id
    ? restoreInventory.repositories : []);
  const restoreProject = $derived(restoreProjects.find(item => item.id === restoreProjectId));
  const restoreVisible = $derived(active && !!status &&
    (restoring ? restoreStage === 'roots' || restoreStage === 'done' : restoreOpen));

  const observedClone = $derived(restoreOutcome?.workspaceId === restoreWorkspace?.id &&
    (!cloneAttempt || restoreOutcome?.clone?.planId === cloneAttempt.planId) ? restoreOutcome?.clone : null);
  const cloneCompletion = $derived.by(() => {
    const attempt = cloneAttempt;
    const outcome = restoreOutcome;
    if (!attempt || !outcome || outcome.workspaceId !== attempt.workspaceId || outcome.clone?.planId !== attempt.planId) return null;
    const visible = restoreVisible && restoreWorkspace?.id === attempt.workspaceId ? restoreProjects : [];
    const items = outcome.clone.items.filter(item => {
      if (item.state !== 'connected') return false;
      const row = visible.find(row => row.id === item.repositoryId);
      return !row || (row.identityVerified && row.actualPath === item.path);
    }).map(item => ({ id: item.repositoryId, path: item.path }));
    return { workspaceId: outcome.workspaceId, root: outcome.root, items };
  });

  $effect(() => {
    if (!active) return;
    const attempt = cloneAttempt;
    const workspaceId = attempt?.workspaceId ?? (restoreVisible ? restoreWorkspace?.id : undefined);
    if (!workspaceId) return;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    let polls = 0;
    restoreOutcomeError = '';
    const read = async () => {
      try {
        const next = await command<RestoreOutcome>('workspace.restore-outcome', attempt ? { planId: attempt.planId } : {},
          workspaceId, 'execute', controller.signal);
        if (controller.signal.aborted) return;
        restoreOutcome = next;
        if (attempt && next.clone?.state === 'running' && ++polls < 10) timer = setTimeout(read, 1000);
      } catch (cause) {
        if (!controller.signal.aborted) restoreOutcomeError = feedback('ui:sync.statusError', cause);
      }
    };
    void read();
    return () => { controller.abort(); clearTimeout(timer); };
  });

  $effect(() => {
    const workspaceId = restoreWorkspace?.id;
    // A sync or placement refresh can change paths even when the query stays the same.
    if (!status || !restoreVisible || !workspaceId) return;
    const search = restoreSearch;
    const page = restorePage;
    const onlySelected = savedOnly;
    const ids = onlySelected ? [...selectedRestoreIDs] : [];
    const controller = new AbortController();
    restoreInventoryError = '';
    void readRestoreInventory(workspaceId, search, page, onlySelected, ids, controller.signal).then(next => {
      if (!controller.signal.aborted) restoreInventory = next;
    }).catch(cause => {
      if (!controller.signal.aborted) restoreInventoryError = feedback('ui:sync.statusError', cause);
    });
    return () => controller.abort();
  });

  $effect(() => {
    const workspaceId = restoreWorkspace?.id;
    const reload = selectionReload;
    if (!status || !restoreVisible || !workspaceId) return;
    if (workspaceId !== lastSelectionWorkspace) {
      savedSelection = null;
      selectedRestoreIDs = [];
      restoreSelectionSaved = false;
      savedOnly = false;
      restoreSearch = '';
      restorePage = 1;
      lastSelectionWorkspace = workspaceId;
    }
    const controller = new AbortController();
    const request = ++selectionRequest;
    restoreSelectionError = '';
    void readRestoreSelection(workspaceId, controller.signal).then(next => {
      if (controller.signal.aborted || request !== selectionRequest || reload !== selectionReload) return;
      const keepDraft = selectionChanged && savedSelection?.workspaceId === workspaceId;
      if (keepDraft && savedSelection?.revision !== next.revision) {
        restoreSelectionError = feedback('ui:restoreSelection.stale');
        return;
      }
      savedSelection = next;
      if (!keepDraft) selectedRestoreIDs = next.entries.map(item => item.id);
    }).catch(cause => {
      if (!controller.signal.aborted && request === selectionRequest) {
        restoreSelectionError = feedback('ui:restoreSelection.error', cause);
      }
    });
    return () => controller.abort();
  });

  $effect(() => {
    void progressReload;
    const selection = savedSelection;
    if (!status || !restoreVisible || !selection?.revision) return;
    const controller = new AbortController();
    restoreProgressError = '';
    void command<RestoreProgress>('workspace.restore-progress', { selectionRevision: selection.revision },
      selection.workspaceId, 'execute', controller.signal).then(progress => {
        if (!controller.signal.aborted) restoreProgress = progress;
      }).catch(cause => {
        if (!controller.signal.aborted) restoreProgressError = feedback('ui:restoreProgress.error', cause);
      });
    return () => controller.abort();
  });

  function pickRestoreProject(id: string, selected: boolean) {
    clearSavedReview();
    restoreSelectionSaved = false;
    if (!selected) selectedRestoreIDs = selectedRestoreIDs.filter(item => item !== id);
    else if (savedSelection && selectedRestoreIDs.length < savedSelection.limit && !selectedRestoreIDs.includes(id)) {
      selectedRestoreIDs = [...selectedRestoreIDs, id];
    }
  }

  async function saveSelectedProjects() {
    if (!savedSelection || busy || !canSaveSelection) return;
    const current = savedSelection;
    const request = ++selectionRequest;
    busy = true;
    restoreSelectionError = '';
    try {
      const next = await saveRestoreSelection(current.workspaceId, current.revision, selectedRestoreIDs);
      if (request !== selectionRequest) return;
      savedSelection = next;
      selectedRestoreIDs = next.entries.map(item => item.id);
      restoreSelectionSaved = true;
    } catch (cause) {
      if (request === selectionRequest) restoreSelectionError = feedback('ui:restoreSelection.error', cause);
    } finally { busy = false; }
  }

  function reloadSelection() {
    clearSavedReview();
    savedSelection = null;
    selectedRestoreIDs = [];
    restoreSelectionSaved = false;
    selectionReload++;
  }

  function clearSavedReview() {
    savedReview = null;
    savedPreferredOnly = false;
    savedReviewError = '';
    clearReview(restoreBatchSlot);
  }

  async function previewSavedProjects(preferredOnly = false) {
    if (busy || !savedSelection || selectionChanged || !savedSelection.entries.length) return;
    const { workspaceId, revision } = savedSelection;
    const controller = new AbortController();
    clearSavedReview();
    busy = true;
    abort = controller;
    try {
      savedReview = await command<WorkspaceRestoreOverview>('workspace.restore-overview',
        { selectionRevision: revision, ...(preferredOnly ? { preferredOnly } : {}) }, workspaceId, 'execute', controller.signal);
      savedPreferredOnly = preferredOnly;
    } catch (cause) {
      if (!controller.signal.aborted) savedReviewError = feedback('ui:restoreBatch.error', cause);
    } finally {
      abort = null;
      busy = false;
    }
  }

  function selectRestoreProject(id: string) {
    if (restoreProjectId === id) return;
    restoreProjectId = id;
    clearReview('restore-project');
    checkoutSearch = null;
    boundProject = null;
  }

  function restoreState(item: RestoreProject): RestoreState {
    if (item.identityVerified) return 'connected';
    const outcome = observedClone?.items.find(row => row.repositoryId === item.id);
    if (item.state === 'conflict' || item.state === 'unconfirmed' || item.state === 'local-only') return item.state;
    if (review?.slot === 'restore-project' && restoreProjectId === item.id) {
      if (review.preview.plan?.state === 'blocked' || review.preview.targets?.some(target => target.error)) return 'conflict';
      if (review.preview.command === 'repo.clone') return 'clone';
    }
    if (checkoutSearch?.action.repositoryId === item.id && checkoutSearch.action.kind === 'choose-checkout') return 'existing';
    if (outcome?.state === 'failed' || outcome?.state === 'cancelled') return 'failed';
    if (outcome?.state === 'unconfirmed') return 'unconfirmed';
    return 'review';
  }

  function previewFreshClone(item: RestoreProject, workspaceId: string, evidence: RestoreEvidence) {
    return plan('repo.clone', { repositoryIds: [item.id] }, 'restore-project', workspaceId, undefined, evidence);
  }

  async function findCheckout(item: RestoreProject, workspaceId: string, preferredOnly = false) {
    busy = true;
    error = '';
    boundProject = null;
    checkoutSearch = null;
    clearReview('restore-project');
    const controller = new AbortController();
    abort = controller;
    try {
      const result = await readRestoreNext(workspaceId, { repositoryIds: [item.id], ...(preferredOnly ? { preferredOnly } : {}) }, controller.signal);
      if (restoreProjectId !== item.id || restoreWorkspace?.id !== workspaceId) return;
      const row = result.review.projects[0];
      const action = result.actions[0];
      if (!row || !action) return;
      if (action.kind === 'connected') {
        await refresh(true);
      } else if (action.kind === 'preview-clone' || (action.kind === 'review-placement' && action.alternativeClone)) {
        await previewFreshClone(item, workspaceId, result.review);
      } else {
        const matches = row.checkoutGroup ? result.review.checkouts[row.checkoutGroup] ?? [] : [];
        checkoutSearch = { action, row, matches, evidence: result.review, preferredOnly };
      }
    } catch (cause) {
      if (!controller.signal.aborted) error = feedback('ui:sync.planError', cause);
    } finally {
      if (abort === controller) abort = null;
      busy = false;
    }
  }

  const batchWorkspace = $derived(selectedItems[0]?.workspaceId);
  const selectedCategories = $derived(selectedItems.filter(item => batchPlacementType(item) === 'category.place'));
  const selectedClones = $derived(selectedItems.filter(item => batchPlacementType(item) === 'repo.clone'));

  const placementPageCount = $derived(placementData?.page.pageCount ?? 1);
  const placementStart = $derived(placementData ? (placementData.page.page - 1) * placementData.page.pageSize : 0);
  const visiblePlacements = $derived(placementData?.page.rows ?? []);
  const matchingPlacementCount = $derived(placementData?.page.total ?? 0);
  const selectableVisiblePlacements = $derived.by(() => {
    const targetWs = batchWorkspace ?? visiblePlacements.find(item => batchPlacementType(item))?.workspaceId;
    if (!targetWs) return [];
    return visiblePlacements.filter(item => item.workspaceId === targetWs && batchPlacementType(item));
  });

  function selectVisiblePlacements() {
    if (!selectableVisiblePlacements.length) return;
    const next = [...selectedItems];
    for (const item of selectableVisiblePlacements) {
      if (next.length >= placementBatchLimit) break;
      if (!next.some(value => value.entityId === item.entityId)) next.push(item);
    }
    selectedItems = next;
    clearReview(placementBatchSlot);
  }

  function applyBulkConflictChoice(conflicts: Conflict[], choice: 'keep-local' | 'use-remote') {
    const next = { ...decisions };
    for (const conflict of conflicts) {
      if (conflict.id && conflict.choices?.includes(choice)) next[conflict.id] = choice;
    }
    decisions = next;
  }

  function handleOwnerInput(value: string) {
    clearReview('connection');
    const trimmed = value.trim().replace(/^https?:\/\/github\.com\//i, '').replace(/^git@github\.com:/i, '').replace(/\.git$/i, '').replace(/^\/+|\/+$/g, '');
    const parts = trimmed.split('/');
    if (parts.length === 2 && parts[0] && parts[1]) {
      owner = parts[0];
      repository = parts[1];
    }
  }

  $effect(() => {
    const args = {
      search: placementQuery, page: placementPage, recorded: placementRecorded,
      ...(placementWorkspace ? { filterWorkspaceId: placementWorkspace } : {}),
      ...(placementFilter ? { kind: placementFilter } : {})
    };
    const workspace = placementWorkspace;
    if (!active || !placementRefresh) return;
    const controller = new AbortController();
    placementLoading = true;
    placementError = '';
    const timer = setTimeout(async () => {
      try {
        const result = await command<SyncPlacements>('sync.placements', args, undefined, 'execute', controller.signal);
        if (controller.signal.aborted || !result.page) return;
        placementData = { page: result.page, workspace };
      } catch (cause) {
        if (!controller.signal.aborted) {
          placementData = null;
          placementError = feedback('ui:sync.statusError', cause);
        }
      } finally {
        if (!controller.signal.aborted) placementLoading = false;
      }
    }, 120);
    return () => { clearTimeout(timer); controller.abort(); };
  });

  function commandTitle(name: string) {
    const key = commandLabels[name as keyof typeof commandLabels];
    return key ? $i18n.t(key) : name;
  }

  function catalogGroups(workspace: CatalogWorkspace) {
    const groups = new Map<string | null, CatalogGroup>();
    const children = new Map<string | null, CatalogCategory[]>();
    const root: CatalogGroup = { id: null, path: '', repositories: [] };
    groups.set(null, root);
    for (const category of workspace.categories) {
      const siblings = children.get(category.parentId) ?? [];
      siblings.push(category);
      children.set(category.parentId, siblings);
    }
    // The core has validated the tree. Visit parents before forming child paths.
    const pending = [root];
    while (pending.length) {
      const parent = pending.pop()!;
      for (const category of children.get(parent.id) ?? []) {
        const path = parent.path ? `${parent.path}/${category.name}` : category.name;
        const group = { id: category.id, path, repositories: [] };
        groups.set(category.id, group);
        pending.push(group);
      }
    }
    for (const repository of workspace.repositories) {
      const group = groups.get(repository.categoryId)!;
      group.repositories.push(repository);
    }
    const visible = [...groups.values()].filter(group => group.path || group.repositories.length);
    for (const group of visible) {
      group.repositories.sort((a, b) => a.directoryName.localeCompare(b.directoryName));
    }
    return visible.sort((a, b) => a.path.localeCompare(b.path));
  }

  let historyRequest = 0;
  async function refreshHistory() {
    const request = ++historyRequest;
    try {
      const operations = await readSyncTransferHistory<Operation[]>();
      if (request === historyRequest) history = operations;
    } catch (cause) {
      if (request === historyRequest && !error) error = feedback('ui:sync.statusError', cause);
    }
  }

  async function refresh(silent = false, includeHistory = true) {
    const request = ++refreshRequest;
    if (!silent) {
      busy = true;
      error = '';
    }
    let statusRead = false;
    try {
      const requested = new Set(selectedPlacements);
      const next = await command<SyncPlacements>('sync.placements', {
        summaryOnly: true, ...(requested.size ? { entityIds: [...requested] } : {})
      });
      statusRead = true;
      if (request !== refreshRequest) return;
      status = next.summary;
      if (requested.size) {
        const current = new Map(next.requested.filter(item => item.state === 'pending' && item.batchable)
          .map(item => [item.entityId, item]));
        selectedItems = selectedItems.flatMap(item => {
          if (!requested.has(item.entityId)) return [item];
          const pending = current.get(item.entityId);
          return pending ? [pending] : [];
        });
      }
      placementRefresh++;
      if (includeHistory) await refreshHistory();
    } catch (cause) {
      if (request === refreshRequest) {
        if (!statusRead) status = null;
        if (!error) error = feedback('ui:sync.statusError', cause);
      }
    } finally {
      if (!silent) busy = false;
    }
  }

  function clearReview(slot: string) {
    if (review?.slot === slot) {
      review = null;
      alternate = null;
      decisions = {};
    }
  }

  async function focusReview() {
    await tick();
    reviewPanel?.focus();
  }

  async function restoreReviewFocus(slot: string) {
    const origin = reviewOrigin;
    reviewOrigin = null;
    await tick();
    if (origin?.isConnected && !origin.closest('[hidden]') && !origin.matches(':disabled')) origin.focus();
    else document.getElementById(restoring ? 'restore-step-title'
      : slot === 'connection' || slot.startsWith('sync.') ? 'sync-title' : 'sync-local-title')?.focus();
  }

  function dismissReview(slot: string) {
    clearReview(slot);
    void restoreReviewFocus(slot);
  }

  const diagnosticKeys = {
    PATH_CONFLICT: 'ui:sync.diagnosticPath',
    BINDING_AMBIGUOUS: 'ui:sync.diagnosticBinding',
    PLAN_STALE: 'ui:sync.diagnosticStale',
    CATALOG_CONFLICT: 'ui:sync.diagnosticMerge',
    DELETE_MODIFY_CONFLICT: 'ui:sync.diagnosticMerge',
    GIT_FAILED: 'ui:sync.diagnosticGit',
    GIT_STRUCTURE_UNSUPPORTED: 'ui:sync.diagnosticUnsupported',
    AUTH_REQUIRED: 'ui:sync.diagnosticAuth',
    ACCESS_DENIED: 'ui:sync.diagnosticAccess'
  } as const;
  const actionKeys = {
    mkdir: 'ui:sync.actionMkdir', move: 'ui:sync.actionMove', bind: 'ui:sync.actionBind',
    unbind: 'ui:sync.actionUnbind', quarantine: 'ui:sync.actionQuarantine', restore: 'ui:sync.actionRestore',
    'catalog-write': 'ui:sync.actionCatalog', 'local-state-write': 'ui:sync.actionLocal'
  } as const;
  function explainProblem(problem: { code?: string; message?: string; field?: string }) {
    const key = diagnosticKeys[problem.code as keyof typeof diagnosticKeys];
    return ($i18n.locale !== 'en' && key ? $i18n.t(key) : problem.message) || problem.field || problem.code || '';
  }

  function editConnection() {
    if (!connected) return;
    owner = connected.repository.owner;
    repository = connected.repository.name;
    branch = connected.branch;
    transport = connected.transport;
    creating = false;
    clearReview('connection');
    editing = true;
  }

  async function plan(name: string, args: Record<string, unknown>, slot = name, workspaceId?: string, clonePlacement?: ClonePlacement, restoreEvidence?: RestoreEvidence) {
    const activeElement = document.activeElement;
    if (activeElement instanceof HTMLElement && !activeElement.closest('.sync-preview')) reviewOrigin = activeElement;
    busy = true;
    if (name === 'sync.upload') {
      selectedGitLab = Array.isArray(args.gitLabRepositoryIds) ? args.gitLabRepositoryIds : [];
    }
    error = '';
    message = '';
    review = null;
    alternate = null;
    decisions = {};
    const batchReview = slot === restoreBatchSlot ? savedReview : null;
    const expected = batchReview ?? restoreEvidence;
    try {
      const preview = await command<Preview>(name, args, workspaceId, 'plan');
      if (slot === restoreBatchSlot && (!batchReview || batchReview !== savedReview)) return;
      if (expected && (preview.plan || batchReview) && (preview.plan?.catalogRevision !== expected.catalogRevision ||
          preview.plan?.localStateRevision !== expected.localStateRevision)) {
        if (slot === restoreBatchSlot) {
          clearSavedReview();
          savedReviewError = feedback('ui:restoreBatch.stale');
        } else {
          checkoutSearch = null;
          error = feedback('ui:restore.staleReview');
        }
        return;
      }
      const relatedIds = [...new Set(preview.targets?.flatMap(target => target.error?.entityId ? [target.error.entityId] : []) ?? [])];
      const relatedPlacements = relatedIds.length && workspaceId
        ? (await command<SyncPlacements>('sync.placements', { summaryOnly: true, filterWorkspaceId: workspaceId, entityIds: relatedIds })).requested
        : undefined;
      if (batchReview && batchReview !== savedReview) return;
      review = { slot, preview, workspaceId, clonePlacement, relatedPlacements,
        restoreRevision: batchReview?.selectionRevision };
      void focusReview();
    } catch (cause) {
      error = feedback('ui:sync.planError', cause);
    } finally {
      busy = false;
    }
  }

  let selectedGitLab = $state<string[]>([]);

  async function connect(guided: boolean) {
    const args = { owner, name: repository, branch, transport };
    if (creating && !guided) {
      await plan('sync.create', args, 'connection');
      if (review?.slot === 'connection') review.createArgs = args;
    } else {
      await plan('sync.connect', {
        repository: { host: 'github.com', owner, name: repository },
        branch,
        transport
      }, 'connection');
    }
  }

  function placementType(item: PendingPlacement): PlacementType {
    return item.action;
  }

  function batchPlacementType(item: PendingPlacement) {
    return item.batchable && item.state === 'pending' ? item.action : null;
  }

  function selectPlacement(item: PendingPlacement, checked: boolean) {
    if (checked) selectedItems = [...selectedItems, item];
    else selectedItems = selectedItems.filter(value => value.entityId !== item.entityId);
    clearReview(placementBatchSlot);
  }

  function planBatch(kind: 'category.place' | 'repo.clone') {
    if (busy || !batchWorkspace) return;
    const args = kind === 'category.place'
      ? { categoryIds: selectedCategories.map(item => item.entityId) }
      : { repositoryIds: selectedClones.map(item => item.entityId) };
    void plan(kind, args, placementBatchSlot, batchWorkspace);
  }

  function planPlacement(item: PendingPlacement, slot: string) {
    switch (placementType(item)) {
      case 'category.place':
        return plan('category.place', { categoryId: item.entityId }, slot, item.workspaceId);
      case 'repo.place':
        return plan('repo.place', { repositoryId: item.entityId }, slot, item.workspaceId);
      case 'repo.clone':
        return plan('repo.clone', { repositoryIds: [item.entityId] }, slot, item.workspaceId);
    }
  }

  function searchPlacements(event: SubmitEvent) {
    event.preventDefault();
    placementQuery = placementInput.trim().replaceAll('\\', '/').toLocaleLowerCase();
    placementPage = 1;
  }

  function clearPlacementFilters() {
    placementInput = '';
    placementQuery = '';
    placementFilter = '';
    placementPage = 1;
  }

  function cloneBlockingCategory(current: Review, target: CloneTarget) {
    return current.relatedPlacements?.find(item => item.kind === 'category' && item.workspaceId === current.workspaceId &&
      item.entityId === target.error?.entityId);
  }

  function verifyCloneParent(current: Review, target: CloneTarget, parent: PendingPlacement) {
    if (busy || !current.workspaceId) return;
    void plan('category.place', { categoryId: parent.entityId, useExisting: true }, current.slot, current.workspaceId,
      { repositoryIds: current.preview.targets?.map(item => item.repository.id) ?? [target.repository.id],
        path: parent.desiredPath, kind: 'verify' });
  }

  async function chooseClonePlacement(current: Review, target: CloneTarget) {
    if (busy || !current.workspaceId) return;
    busy = true;
    error = '';
    try {
      const { categories } = await command<{ categories: Category[] }>('category.list', {}, current.workspaceId);
      if (review !== current) return;
      alternate = {
        repositoryId: target.repository.id, name: target.repository.directoryName,
        category: target.repository.categoryId ?? '', categories
      };
    } catch (cause) {
      error = feedback('ui:sync.planError', cause);
    } finally {
      busy = false;
    }
  }

  function previewClonePlacement(current: Review, placement: AlternatePlacement) {
    if (busy || !current.workspaceId || !placement.name.trim()) return;
    const category = placement.categories.find(item => item.id === placement.category);
    const name = placement.name.trim();
    const path = category ? category.desiredPath + '/' + name : name;
    void plan('repo.edit', { repositoryId: placement.repositoryId, directoryName: name,
      categoryId: category?.id ?? null, unplacedOnly: true }, current.slot, current.workspaceId,
      { repositoryIds: current.preview.targets?.map(item => item.repository.id) ?? [placement.repositoryId],
        path, kind: 'alternate' });
  }

  function cloneCanApply(preview: Preview) {
    return preview.command !== 'repo.clone' || !!preview.targets?.some(target => !target.error);
  }

  async function confirmClone(clone: { workspaceId: string; planId: string }, signal: AbortSignal) {
    const observed = await command<RestoreOutcome>('workspace.restore-outcome', { planId: clone.planId },
      clone.workspaceId, 'execute', signal).catch(() => null);
    if (!observed?.clone?.items.length) return false;
    restoreOutcome = observed;
    return observed.clone.items.every(item => item.state === 'connected');
  }

  async function apply(current: Review) {
    if (busy || current !== review || !cloneCanApply(current.preview)) return;
    busy = true;
    error = '';
    message = '';
    const action = current.preview.command;
    const clone = action === 'repo.clone' && current.workspaceId && current.preview.plan?.id &&
      !current.preview.arguments?.alternateName ? { workspaceId: current.workspaceId, planId: current.preview.plan.id } : null;
    const finish = action === 'sync.upload' || action === 'sync.download' || action === 'repo.clone' ||
      action === 'category.place' || action === 'repo.place' ? toasts.start(action) : undefined;
    const controller = new AbortController();
    abort = controller;
    let succeeded = false;
    try {
      const outcome = current.createArgs
        ? await commandOutcome<CloneResult>('sync.create', current.createArgs, undefined, 'execute', controller.signal)
        : await commandOutcome<CloneResult>(current.restoreRevision ? 'workspace.restore-apply' : 'plan.apply', {
          planId: current.preview.plan?.id,
          ...(current.restoreRevision ? { selectionRevision: current.restoreRevision } : {})
        }, current.workspaceId, 'execute', controller.signal);
      if (clone && outcome.ok) finish?.(await confirmClone(clone, controller.signal) ? 'completed' : 'unconfirmed');
      else finish?.(outcome);
      succeeded = outcome.ok;
      if (outcome.ok && action === 'repo.bind' && current.workspaceId && current.preview.arguments?.repositoryId) {
        boundProject = { workspace: current.workspaceId, repository: current.preview.arguments.repositoryId };
        checkoutSearch = null;
      }
      if (!outcome.ok) {
        error = feedback('ui:status.commandFailed', outcome.errors.map(explainProblem).join(' '));
      } else if (current.slot === 'connection') {
        message = feedback('ui:sync.connectionSaved');
        editing = false;
      } else if (current.preview.arguments?.alternateName) {
        const path = current.preview.targets?.[0]?.path ?? current.preview.arguments.alternateName;
        message = ({ t }) => t('ui:pin.alternateDone', { path });
      } else if (action !== 'sync.upload') {
        message = feedback(current.preview.physicalPlacementIsSeparate
          ? 'ui:sync.appliedMetadata'
          : 'ui:sync.appliedPlacement');
      }
    } catch (cause) {
      if (clone && !controller.signal.aborted && await confirmClone(clone, controller.signal)) {
        finish?.('completed');
        return;
      }
      error = feedback('ui:sync.applyError', cause);
      finish?.('unconfirmed');
    } finally {
      abort = null;
      clearReview(current.slot);
      if (current.slot === restoreBatchSlot) savedReview = null;
      await refresh(true);
      if (clone) cloneAttempt = clone;
      busy = false;
      if (current.slot === 'rehearsal') rehearsalGeneration++;
      if (current.slot === 'pinned-restore') pinnedReviewGeneration++;
    }
    if (succeeded && current.clonePlacement) {
      if (current.clonePlacement.kind === 'alternate' && current.slot !== placementBatchSlot) {
        placementInput = current.clonePlacement.path;
        placementQuery = placementInput.toLocaleLowerCase();
        placementFilter = 'repo.clone';
        placementPage = 1;
      }
      await plan('repo.clone', { repositoryIds: current.clonePlacement.repositoryIds }, current.slot, current.workspaceId);
    } else if (!succeeded && error) {
      reviewOrigin = null;
      await tick();
      errorPanel?.focus();
    } else {
      await restoreReviewFocus(current.slot);
    }
  }

  function resolvable(conflicts: Conflict[]) {
    return conflicts.length > 0 && conflicts.every(c => c.id && c.choices?.includes('keep-local'));
  }

  async function resolve(current: Review) {
    const pending = current.preview.plan;
    if (!pending || !resolvable(pending.conflicts)) return;
    busy = true;
    error = '';
    try {
      const preview = await command<Preview>('plan.resolve', {
        planId: pending.id,
        resolutions: pending.conflicts.map(c => ({ conflictId: c.id, choice: decisions[c.id!] }))
      });
      review = { ...current, preview };
      decisions = {};
      void focusReview();
    } catch (cause) {
      error = feedback('ui:sync.conflictError', cause);
    } finally {
      busy = false;
    }
  }

  async function operate(id: string, action: 'resume' | 'cancel') {
    busy = true;
    error = '';
    message = '';
    try {
      const result = await commandOutcome(`operation.${action}`, { operationId: id });
      if (!result.ok) error = feedback('ui:status.commandFailed', result.errors.map(e => e.message).join(' '));
    } catch (cause) {
      error = feedback('ui:sync.transferError', cause);
    } finally {
      await refresh(true);
      busy = false;
    }
  }

  let focusedTarget = '';
  let placementTarget = '';
  $effect(() => {
    if (!active || restoring || !targetWorkspaceId || !targetTask) {
      focusedTarget = '';
      placementTarget = '';
      return;
    }
    const key = `${targetTask}:${targetWorkspaceId}`;
    if (busy || !status || focusedTarget === key) return;

    if (targetTask === 'placement' && placementTarget !== key) {
      placementTarget = key;
      clearPlacementFilters();
      placementRecorded = false;
      placementWorkspace = targetWorkspaceId;
      placementData = null;
      untrack(() => placementRefresh++);
      return;
    }
    if (targetTask === 'placement' && (placementLoading || placementData?.workspace !== targetWorkspaceId)) return;
    const placement = targetTask === 'placement' ? visiblePlacements[0] : undefined;
    const id = targetTask === 'root'
      ? `sync-root-${targetWorkspaceId}`
      : placement && `sync-placement-${placement.workspaceId}-${placement.entityId}`;
    const frame = requestAnimationFrame(() => {
      const destination = (id ? document.getElementById(id) : null) ??
        document.getElementById('sync-local-title');
      destination?.focus({ preventScroll: true });
      destination?.scrollIntoView({ block: 'nearest' });
      focusedTarget = key;
    });
    return () => cancelAnimationFrame(frame);
  });

  onMount(() => {
    void refresh(false, active);
    return () => abort?.abort();
  });
  $effect(() => {
    if (active) untrack(() => { void refresh(true); });
  });
  onMount(() => watchChanges(scopes => {
    if (!scopes || scopes.includes('state') || scopes.includes('remotes')) {
      return refresh(true, active && (!scopes || scopes.includes('sync')));
    }
    if (scopes.includes('selection')) selectionReload++;
    if (scopes.includes('selection') || scopes.includes('git') || scopes.includes('files')) progressReload++;
    if (active && scopes.includes('sync')) return refreshHistory();
  }, () => busy, undefined, ['state', 'sync', 'remotes', 'selection', 'git', 'files']));
</script>

{#snippet reviewValue(data: unknown, title: string)}
  {#if data === null || data === undefined}
    {$i18n.t('ui:sync.noPlanValue')}
  {:else if typeof data === 'string' || typeof data === 'number'}
    <span class="root-path">{data}</span>
  {:else}
    <details>
      <summary>{$i18n.t('ui:sync.showPlanData')}</summary>
      {@render reviewData(data, title)}
    </details>
  {/if}
{/snippet}

{#snippet reviewData(data: unknown, title: string)}
  <!-- svelte-ignore a11y_no_noninteractive_tabindex (Allow keyboard scrolling in the bounded preview.) -->
  <pre class="sync-json" role="region" tabindex="0" aria-label={title}>{JSON.stringify(data, null, 2)}</pre>
{/snippet}

{#snippet transferCatalog(workspaces: CatalogWorkspace[], uploading: boolean)}
  {#each workspaces as workspace (workspace.id)}
    <div class="catalog-workspace">
      <h6>{$i18n.t('ui:sync.workspaceCounts', {
        name: workspace.name,
        categories_length: workspace.categories.length,
        repositories_length: workspace.repositories.length
      })}</h6>
      {#if !workspace.repositories.length}
        {@const categoriesOnly = workspace.categories.length > 0}
        <p class="catalog-note">{$i18n.t(uploading
          ? (categoriesOnly ? 'ui:sync.uploadCategoriesOnly' : 'ui:sync.uploadWorkspaceOnly')
          : (categoriesOnly ? 'ui:sync.downloadCategoriesOnly' : 'ui:sync.downloadWorkspaceOnly'))}</p>
      {/if}
      {#each catalogGroups(workspace) as group (group.id)}
        <div class="catalog-group">
          <div class="catalog-path">
            <Folder size={16} strokeWidth={1.8} aria-hidden="true" />
            <span>{group.path || $i18n.t('ui:sync.catalogWorkspaceRoot')}</span>
          </div>
          {#if group.repositories.length}
            <ul class="sync-list catalog-repositories" role="list">
              {#each group.repositories as repository (repository.id)}
                <li>
                  <strong>{repository.directoryName}</strong>
                  <span>{repository.github
                    ? `${repository.github.host}/${repository.github.owner}/${repository.github.name}`
                    : $i18n.t('ui:sync.catalogNoGitHubRemote')}</span>
                  {#if repository.description || repository.tags?.length}
                    <div class="catalog-repository-metadata">
                      <ProjectMetadata description={repository.description} tags={repository.tags} />
                    </div>
                  {/if}
                </li>
              {/each}
            </ul>
          {/if}
        </div>
      {/each}
    </div>
  {:else}
    <p>{$i18n.t(uploading ? 'ui:sync.uploadEmptyCatalog' : 'ui:sync.emptyCatalog')}</p>
  {/each}
{/snippet}

{#snippet restorePicker()}
  {#if boundProject}
    <p role="status">{$i18n.t('ui:restore.bound')}
      <a href={'#/projects?' + new URLSearchParams(boundProject)}>{$i18n.t('ui:overview.openProjects')}</a>
    </p>
  {/if}
  {#if restoreWorkspace}
    {@const workspaceId = restoreWorkspace.id}
    {#if restoreWorkspaces.length > 1}
      <label class="form-field">
        <span>{$i18n.t('ui:restore.workspace')}</span>
        <select value={workspaceId} disabled={busy} onchange={event => {
          restoreWorkspaceChoice = event.currentTarget.value;
          clearSavedReview();
          selectRestoreProject('');
        }}>
          {#each restoreWorkspaces as workspace (workspace.id)}
            <option value={workspace.id}>{workspace.name}</option>
          {/each}
        </select>
      </label>
    {/if}
    {#if restoreInventoryError}
      <p class="error" role="alert">{renderFeedback($i18n, restoreInventoryError)}</p>
      <button type="button" onclick={() => refresh()} disabled={busy}>{$i18n.t('ui:sync.refresh')}</button>
    {:else if restoreInventory?.workspaceId === workspaceId}
      <p class="root-path">{$i18n.t('ui:sync.localRoot', { root: restoreInventory.root })}</p>
      {#key workspaceId}
        <PinnedRestore {workspaceId} selected={selectedRestoreIDs} disabled={busy}
          bundle={offlineRestore && bundleRestore?.workspaceId === workspaceId ? bundleRestore?.source : undefined}
          generation={pinnedReviewGeneration}
          onplan={(name, args, evidence) => plan(name, args, 'pinned-restore', workspaceId, undefined, evidence)}
          onclear={() => clearReview('pinned-restore')} />
        {@render reviewAt('pinned-restore')}
      {/key}
      {#if restoreSelectionError}
        <p class="error" role="alert">{renderFeedback($i18n, restoreSelectionError)}</p>
        <button type="button" disabled={busy} onclick={reloadSelection}>{$i18n.t('ui:restoreSelection.reload')}</button>
      {/if}
      {#if savedSelection?.workspaceId === workspaceId}
        {#if restoreSelectionSaved}<p role="status">{$i18n.t('ui:restoreSelection.saved')}</p>{/if}
        <div class="sync-actions" role="group" aria-label={$i18n.t('ui:restoreSelection.title')}>
          <button type="button" disabled={busy || !canSaveSelection} onclick={saveSelectedProjects}>{$i18n.t('ui:restoreSelection.save')}</button>
          {#if savedSelection.entries.length}
            <button type="button" disabled={busy || selectionChanged} onclick={() => previewSavedProjects(true)}>{$i18n.t('ui:restoreBatch.checkExpected')}</button>
            <button type="button" disabled={busy || selectionChanged} onclick={() => previewSavedProjects()}>{$i18n.t('ui:restoreBatch.review')}</button>
          {/if}
          <label><input type="checkbox" bind:checked={savedOnly} onchange={() => { restorePage = 1; }} /> {$i18n.t('ui:restoreSelection.only')}</label>
          <span>{$i18n.t('ui:restoreSelection.count', { count: selectedRestoreIDs.length })}</span>
        </div>
        {#key workspaceId}
          {#key workspaceId}<EnvironmentPanel {workspaceId} disabled={busy || selectionChanged} />{/key}
          <WorkspaceReadiness {workspaceId} disabled={busy || selectionChanged} onreview={() => previewSavedProjects()} />
        {/key}
        {#if restoreProgress?.workspaceId === workspaceId && restoreProgress.selectionRevision === savedSelection.revision && restoreProgress.groups.length}
          <RestoreProgressPanel progress={restoreProgress} disabled={busy || selectionChanged} onreview={() => previewSavedProjects()} />
        {/if}
        {#if restoreProgressError}<p class="error" role="alert">{renderFeedback($i18n, restoreProgressError)}</p>{/if}
        {#each savedSelection.entries.filter(item => item.state === 'missing' && selectedRestoreIDs.includes(item.id)) as item (item.id)}
          <p>
            <label><input type="checkbox" checked disabled={busy} onchange={() => pickRestoreProject(item.id, false)} />
              <code>{item.previousPath}</code>
              {$i18n.t('ui:restoreSelection.missing')}
            </label>
          </p>
        {/each}
        {#if savedReviewError}<p class="error" role="alert">{renderFeedback($i18n, savedReviewError)}</p>{/if}
        {#if savedReview?.workspaceId === workspaceId && savedReview.selectionRevision === savedSelection.revision && !selectionChanged}
          <SavedRestoreReview result={savedReview} preferredOnly={savedPreferredOnly} disabled={busy}
            onbind={(repositoryId, candidate) => plan('repo.bind', {
              repositoryId, relativePath: candidate.relativePath, expectedDirectoryIdentity: candidate.directoryIdentity,
            }, restoreBatchSlot, workspaceId)}
            onclone={repositoryIds => plan('repo.clone', { repositoryIds }, restoreBatchSlot, workspaceId)} />
          {@render reviewAt(restoreBatchSlot)}
        {/if}
      {/if}
      {#key workspaceId}
        {@const savedRows = new Map(savedSelection?.entries.map(item => [item.id, item]))}
        <RestoreInventory rows={restoreProjects.map(item => {
          const saved = savedRows.get(item.id);
          return {
            ...item,
            state: restoreState(item),
            movedFrom: saved?.moved ? (saved.previousPath !== saved.desiredPath ? saved.previousPath : saved.actualPath) : undefined,
          };
        })}
          total={restoreInventory.total} search={restoreSearch} page={restoreInventory.page} pageCount={restoreInventory.pageCount}
          onsearch={next => { restoreSearch = next; restorePage = 1; }} onpage={next => { restorePage = next; }}
          selected={restoreProjectId} disabled={busy} onselect={selectRestoreProject}
          picks={selectedRestoreIDs} allowMore={selectedRestoreIDs.length < (savedSelection?.limit ?? 0)}
          onpick={savedSelection?.workspaceId === workspaceId ? pickRestoreProject : undefined} />
      {/key}
      {#if restoreProject}
        {@const item = restoreProject}
        <section class="restore-selection" aria-labelledby="restore-selected-title">
          <h4 class="root-path" id="restore-selected-title">{item.desiredPath}</h4>
          {#if item.actualPath && item.identityVerified}
            <p class="root-path">{$i18n.t('ui:restore.connectedAt', { path: item.actualPath })}</p>
            <a href={'#/projects?' + new URLSearchParams({ workspace: workspaceId, repository: item.id })}>{$i18n.t('ui:overview.openProjects')}</a>
            {#if item.actualPath !== item.desiredPath}
              <button type="button" disabled={busy} onclick={() => plan('repo.place', { repositoryId: item.id }, 'restore-project', workspaceId)}>
                {$i18n.t('ui:sync.previewRepositoryPlacement')}
              </button>
            {/if}
          {:else if item.clonable}
            {#if item.actualPath}
              <p class="error">{$i18n.t('ui:restore.unverifiedAt', { path: item.actualPath })}</p>
              <a href={'#/projects?' + new URLSearchParams({ workspace: workspaceId, repository: item.id })}>{$i18n.t('ui:overview.openProjects')}</a>
            {/if}
            <button type="button" disabled={busy} onclick={() => findCheckout(item, workspaceId, true)}>
              {$i18n.t('ui:restore.checkExpected')}
            </button>
            <button type="button" disabled={busy} onclick={() => findCheckout(item, workspaceId)}>
              {$i18n.t('ui:restore.reviewProject')}
            </button>
            {#if checkoutSearch?.action.repositoryId === item.id}
              {@const { action, row, matches, evidence, preferredOnly } = checkoutSearch}
              {#if preferredOnly}
                <p role="status">{$i18n.t('ui:restore.expectedOnly')}</p>
              {:else if row.reason === 'incomplete'}
                <p role="status">{$i18n.t(row.actualPath ? 'ui:restore.partialBound' : 'ui:restore.partial')}</p>
              {/if}
              {#if action.kind === 'choose-checkout'}
                <h5>{$i18n.t('ui:restore.checkouts')}</h5>
                <ul class="preview-list">
                  {#each matches as candidate (candidate.relativePath)}
                    <li>
                      <strong class="root-path">{candidate.relativePath}</strong>
                      <p>{candidate.dirty == null ? $i18n.t('ui:restore.unknown') :
                        (candidate.branch ?? $i18n.t('ui:projects.detached')) + ' · ' +
                        $i18n.t(candidate.dirty ? 'ui:git.localChanges' : 'ui:restore.clean')}</p>
                      <button type="button" disabled={busy} onclick={() => plan('repo.bind', {
                        repositoryId: item.id, relativePath: candidate.relativePath,
                        expectedDirectoryIdentity: candidate.directoryIdentity
                      }, 'restore-project', workspaceId, undefined, evidence)}>{$i18n.t('ui:restore.reviewBind')}</button>
                    </li>
                  {/each}
                </ul>
              {:else if row.problem}
                <p role="status">{explainProblem(row.problem)}</p>
              {:else if action.kind === 'attention' && row.actualPath}
                <p role="status">{$i18n.t('ui:restore.noLocalMatch')}</p>
              {/if}
              {#if action.alternativeClone}
                <button type="button" disabled={busy} onclick={() => previewFreshClone(item, workspaceId, evidence)}>{$i18n.t('ui:restore.newClone')}</button>
              {/if}
            {/if}
          {:else}
            <p>{$i18n.t('ui:restore.localOnlyHint')}</p>
          {/if}
          {#if item.canSetGitLab}
            {#key workspaceId + '/' + item.id}
              <GitLabMapping {workspaceId} repositoryId={item.id} disabled={busy} onchange={() => {
                clearSavedReview();
                clearReview('restore-project');
                checkoutSearch = null;
                void refresh(true);
              }} />
            {/key}
          {/if}
          {@render reviewAt('restore-project')}
        </section>
      {/if}
    {:else}
      <p role="status">{$i18n.t('ui:app.checking')}</p>
    {/if}
  {/if}
{/snippet}

{#snippet migrationRehearsal()}
  <MigrationRehearsal workspaces={listing?.workspaces ?? []} onimport={source => rehearsalImport = { source }}
    disabled={busy} generation={rehearsalGeneration}
    onclear={() => clearReview('rehearsal')}
    onplan={(name, args, evidence) => plan(name, args, 'rehearsal', evidence.workspaceId, undefined, evidence)}>
    {@render reviewAt('rehearsal')}
  </MigrationRehearsal>
{/snippet}

{#snippet reviewAt(slot: string)}
  {#if review?.slot === slot}
    {@const current = review}
    {@const preview = current.preview}
    {@const conflicts = preview.plan?.conflicts ?? []}
    {@const batchParents = slot === placementBatchSlot
      ? [...new Set(preview.targets?.flatMap(target => target.createParents ?? []) ?? [])]
      : []}
    <section class="plan-preview sync-preview" aria-label={$i18n.t('ui:sync.reviewPlan')} bind:this={reviewPanel} tabindex="-1">
      <h4>{current.clonePlacement?.kind === 'verify'
        ? $i18n.t('ui:sync.verifyCloneParent')
        : commandTitle(preview.command)}</h4>
      {#if current.clonePlacement && preview.root}
        <p class="root-path">{localPath(preview.root, current.clonePlacement.path)}</p>
        <p>{$i18n.t(current.clonePlacement.kind === 'verify'
          ? 'ui:sync.confirmCloneParent'
          : 'ui:sync.confirmClonePlacement')}</p>
      {/if}
      {#if preview.configuration || current.createArgs}
        {@const configuration = preview.configuration}
        <p>
          <strong>{configuration
            ? `${configuration.repository.owner}/${configuration.repository.name}`
            : `${current.createArgs?.owner}/${current.createArgs?.name}`}</strong>
          · {configuration?.branch ?? current.createArgs?.branch}
        </p>
      {/if}
      {#if preview.catalogChanges}
        {@const changes = preview.catalogChanges}
        <dl class="catalog-changes" aria-label={$i18n.t('ui:sync.catalogChanges')}>
          <div><dt>{$i18n.t('ui:sync.added')}</dt><dd>{changes.added}</dd></div>
          <div><dt>{$i18n.t('ui:sync.changed')}</dt><dd>{changes.changed}</dd></div>
          <div><dt>{$i18n.t('ui:sync.removed')}</dt><dd>{changes.removed}</dd></div>
          <div><dt>{$i18n.t('ui:sync.conflicts')}</dt><dd>{conflicts.length}</dd></div>
        </dl>
        {#if conflicts.length}<p class="directory-note">{$i18n.t('ui:sync.provisionalChanges')}</p>{/if}
      {/if}
      {#if preview.root && preview.command !== 'repo.clone' && !current.clonePlacement}
        <p class="root-path">{$i18n.t('ui:sync.localRoot', { root: preview.root })}</p>
      {/if}
      {#if (slot === 'restore-project' || slot === 'rehearsal' || slot === restoreBatchSlot) && preview.command === 'repo.bind'}
        <p>{$i18n.t('ui:restore.bindHint')}</p>
      {/if}
      {#if (slot === 'restore-project' || slot === 'rehearsal' || slot === restoreBatchSlot) && preview.targets && current.workspaceId}
        {@const ready = preview.targets.filter(target => !target.error)}
        {@const folders = new Set(ready.flatMap(target => target.createParents ?? []))}
        <p>{$i18n.t('ui:restore.counts', {
          catalog: listing?.workspaces.find(ws => ws.id === current.workspaceId)?.repositoryCount ?? 0,
          clones: ready.length, folders: folders.size
        })}</p>
      {/if}
      {#if preview.targets?.length}
        <ul class="preview-list">
          {#each preview.targets as target}
            {@const blockingCategory = cloneBlockingCategory(current, target)}
            <li>
              <strong>{target.repository.directoryName}</strong>
              {#if target.gitlab}<p class="root-path">gitlab.com/{target.gitlab}</p>{/if}
              <div class="root-path">{preview.root && (target.error || slot === 'restore-project' || slot === 'rehearsal' || slot === restoreBatchSlot) ? localPath(preview.root, target.path) : target.path}</div>
              {#if target.error}
                <p class="error">
                  {blockingCategory
                    ? $i18n.t('ui:sync.cloneParentBlocked', {
                        path: preview.root ? localPath(preview.root, blockingCategory.desiredPath) : blockingCategory.desiredPath
                      })
                    : target.error.code === 'PATH_CONFLICT' ? $i18n.t('ui:sync.clonePathBlocked') : explainProblem(target.error)}
                </p>
                {#if current.workspaceId && ['PATH_CONFLICT', 'BINDING_AMBIGUOUS'].includes(target.error.code ?? '')}
                  <div class="sync-actions">
                    {#if blockingCategory}
                      <button onclick={() => verifyCloneParent(current, target, blockingCategory)} disabled={busy}>
                        {$i18n.t('ui:sync.verifyCloneParent')}
                      </button>
                    {/if}
                    <button onclick={() => chooseClonePlacement(current, target)} disabled={busy}>
                      {$i18n.t('ui:sync.chooseClonePlacement')}
                    </button>
                  </div>
                  {#if alternate?.repositoryId === target.repository.id}
                    {@const placement = alternate}
                    <form class="clone-placement-form" onsubmit={event => { event.preventDefault(); previewClonePlacement(current, placement); }}>
                      <label class="form-field">
                        <span>{$i18n.t('ui:manage.parent')}</span>
                        <select bind:value={placement.category} disabled={busy}>
                          <option value="">{$i18n.t('ui:manage.root')}</option>
                          {#each placement.categories as category (category.id)}<option value={category.id}>{category.desiredPath}</option>{/each}
                        </select>
                      </label>
                      <label class="form-field">
                        <span>{$i18n.t('ui:manage.newName')}</span>
                        <input bind:value={placement.name} required disabled={busy} />
                      </label>
                      <div class="sync-actions">
                        <button type="submit" disabled={busy}>{$i18n.t('ui:sync.previewClonePlacement')}</button>
                        <button type="button" onclick={() => alternate = null} disabled={busy}>{$i18n.t('ui:sync.cancelEdit')}</button>
                      </div>
                    </form>
                  {/if}
                {/if}
              {:else if slot !== placementBatchSlot && target.createParents?.length}
                <p>{$i18n.t('ui:git.createParents')}</p>
                <ul>
                  {#each target.createParents as folder (folder)}<li class="root-path">{folder}</li>{/each}
                </ul>
              {/if}
            </li>
          {/each}
        </ul>
      {/if}
      {#if batchParents.length}
        <h5>{$i18n.t('ui:git.createParents')}</h5>
        <ul class="preview-list">
          {#each batchParents as folder (folder)}<li class="root-path">{folder}</li>{/each}
        </ul>
      {/if}
      {#if preview.plan?.state === 'blocked'}
        {#if resolvable(conflicts) && conflicts.length > 1}
          <div class="sync-actions">
            <button type="button" onclick={() => applyBulkConflictChoice(conflicts, 'keep-local')} disabled={busy}>
              {$i18n.t('ui:sync.keepAllLocal')}
            </button>
            <button type="button" onclick={() => applyBulkConflictChoice(conflicts, 'use-remote')} disabled={busy}>
              {$i18n.t('ui:sync.useAllRemote')}
            </button>
          </div>
        {/if}
        {#each conflicts as conflict}
          <div class="sync-conflict">
            <p class="error">{explainProblem(conflict)}</p>
            {#if conflict.local !== undefined || conflict.remote !== undefined}
              <dl class="sync-values">
                <div>
                  <dt>{$i18n.t('ui:sync.thisComputer')}</dt>
                  <dd>{@render reviewValue(conflict.local, $i18n.t('ui:sync.thisComputer'))}</dd>
                </div>
                <div>
                  <dt>GitHub</dt>
                  <dd>{@render reviewValue(conflict.remote, 'GitHub')}</dd>
                </div>
              </dl>
            {/if}
            {#if conflict.id && conflict.choices?.includes('keep-local')}
              {@const conflictId = conflict.id}
              <label class="form-field">
                <span>{$i18n.t('ui:sync.conflict')}</span>
                <select bind:value={decisions[conflictId]} disabled={busy}>
                  <option value="">{$i18n.t('ui:sync.choose')}</option>
                  {#each conflict.choices as choice}
                    <option value={choice}>{choice === 'keep-local' ? $i18n.t('ui:sync.keepLocal') : $i18n.t('ui:sync.useRemote')}</option>
                  {/each}
                </select>
              </label>
            {/if}
          </div>
        {/each}
        {#if resolvable(conflicts)}
          <button onclick={() => resolve(current)} disabled={busy || conflicts.some(c => !decisions[c.id!])}>
            {$i18n.t('ui:sync.resolve')}
          </button>
        {:else}
          <p>{$i18n.t('ui:sync.blocked')}</p>
        {/if}
      {:else}
        {#if preview.command === 'category.place' && slot === placementBatchSlot && !current.clonePlacement}
          <h5>{$i18n.t('ui:sync.batchFoldersToCreate')}</h5>
          <ul class="preview-list">
            {#each preview.plan?.actions?.filter(action => action.kind === 'mkdir') ?? [] as action (action.path)}
              <li class="root-path">{action.path}</li>
            {/each}
          </ul>
        {:else if preview.plan?.actions?.length && slot !== placementBatchSlot}
          <h5>{$i18n.t('ui:sync.reviewActions')}</h5>
          <ul class="preview-list">
            {#each preview.plan.actions as action}
              {@const key = actionKeys[action.kind as keyof typeof actionKeys]}
              <li>
                <strong>{key ? $i18n.t(key) : $i18n.t('ui:sync.actionOther')}</strong>
                {#if action.from}<span class="root-path">{action.from} → {action.to ?? action.path}</span>
                {:else if action.path ?? action.to ?? action.target}<span class="root-path">{action.path ?? action.to ?? action.target}</span>{/if}
              </li>
            {/each}
          </ul>
          <details>
            <summary>{$i18n.t('ui:sync.showPlanData')}</summary>
            {@render reviewData(preview.plan.actions, $i18n.t('ui:sync.reviewActions'))}
          </details>
        {/if}
        {#if !current.clonePlacement && preview.command !== 'repo.bind'}
          <p>{slot === 'connection'
            ? $i18n.t(current.createArgs ? 'ui:sync.confirmCreate' : 'ui:sync.confirmConnection')
            : $i18n.t(preview.gitLabMappings?.length ? 'ui:gitlabTransfer.catalogIncluded' :
              preview.physicalPlacementIsSeparate ? 'ui:sync.catalogOnly' : 'ui:sync.changesPlacement')}</p>
        {/if}
        {#if slot === 'sync.upload' && preview.workspaces?.some(ws => ws.repositories.some(repo => !repo.github))}
          <section aria-label={$i18n.t('ui:gitlabTransfer.catalogUpload')}>
            <label class="form-field">
              <span>{$i18n.t('ui:gitlabTransfer.catalogSelection')}</span>
              <select multiple bind:value={selectedGitLab} disabled={busy} size="5">
                {#each preview.workspaces as ws (ws.id)}
                  {#each ws.repositories.filter(repo => !repo.github) as repo (repo.id)}
                    <option value={repo.id}>{ws.name} / {repo.directoryName}</option>
                  {/each}
                {/each}
              </select>
            </label>
            <button type="button" onclick={() => plan('sync.upload', selectedGitLab.length ? { gitLabRepositoryIds: [...selectedGitLab] } : {})}
              disabled={busy || selectedGitLab.length > 48}>{$i18n.t('ui:gitlabTransfer.catalogPreview')}</button>
            {#if preview.gitLabMappings?.length}
              <ul>
                {#each preview.gitLabMappings as mapping (mapping.repositoryId)}
                  <li><code>{mapping.project}</code></li>
                {/each}
              </ul>
            {/if}
          </section>
        {/if}
        <div class="workspace-actions">
          {#if slot !== 'restore-project' || preview.command !== 'repo.clone' || cloneCanApply(preview)}
            <button class="primary-button" onclick={() => apply(current)}
              disabled={busy || !cloneCanApply(preview) || (!preview.plan?.id && !current.createArgs) ||
                (slot === 'sync.upload' && (selectedGitLab.length !== (preview.gitLabMappings?.length ?? 0) ||
                  selectedGitLab.some(id => !preview.gitLabMappings?.some(mapping => mapping.repositoryId === id))))}>
              {preview.command === 'repo.clone'
                ? $i18n.t('ui:sync.applyClone', { count: preview.targets?.length ?? 1 })
                : current.clonePlacement?.kind === 'verify'
                  ? $i18n.t('ui:sync.applyVerifiedFolder')
                  : $i18n.t(applyLabels[preview.command as keyof typeof applyLabels] ?? 'ui:sync.apply')}
            </button>
          {/if}
          <button type="button" onclick={() => dismissReview(slot)} disabled={busy}>{$i18n.t('ui:projects.closePreview')}</button>
        </div>
        {#if preview.workspaces && slot !== 'connection'}
          {#if preview.command === 'sync.download'}
            <details class="catalog-details">
              <summary>{$i18n.t('ui:sync.showFullCatalog')}</summary>
              {@render transferCatalog(preview.workspaces, false)}
            </details>
          {:else}
            <h5>{$i18n.t('ui:sync.reviewCatalog')}</h5>
            {@render transferCatalog(preview.workspaces, slot === 'sync.upload')}
          {/if}
        {/if}
      {/if}
      {#if conflicts.length}
        <button type="button" onclick={() => dismissReview(slot)} disabled={busy}>{$i18n.t('ui:projects.closePreview')}</button>
      {/if}
    </section>
  {/if}
{/snippet}

{#snippet connectionForm(guided: boolean)}
  <form class="sync-connection-form" aria-label={$i18n.t('ui:sync.connection')} onsubmit={e => { e.preventDefault(); void connect(guided); }}>
    {#if !guided}
      <label class="sync-choice">
        <input type="checkbox" bind:checked={creating} onchange={() => clearReview('connection')} disabled={busy} />
        {$i18n.t('ui:sync.createPrivate')}
      </label>
    {/if}
    {#if active && (guided || !creating)}
      <SyncRepositoryPicker {owner} {repository} disabled={busy}
        onrepository={(nextOwner, nextRepository) => {
          if (owner !== nextOwner || repository !== nextRepository) branch = 'main';
          owner = nextOwner;
          repository = nextRepository;
          clearReview('connection');
        }} />
    {/if}
    <label class="form-field">
      <span>{$i18n.t('ui:sync.owner')}</span>
      <input bind:value={owner} oninput={event => handleOwnerInput(event.currentTarget.value)} required disabled={busy} />
    </label>
    <label class="form-field">
      <span>{$i18n.t('ui:sync.name')}</span>
      <input bind:value={repository} oninput={() => clearReview('connection')} required disabled={busy} />
    </label>
    <div class="sync-fields">
      <label class="form-field">
        <span>{$i18n.t('ui:sync.branch')}</span>
        <input bind:value={branch} list={active && (guided || !creating) ? 'catalog-branch-options' : undefined}
          oninput={() => clearReview('connection')} required disabled={busy} />
      </label>
      <label class="form-field">
        <span>{$i18n.t('ui:sync.transport')}</span>
        <select bind:value={transport} onchange={() => clearReview('connection')} disabled={busy}>
          <option value="https">HTTPS</option>
          <option value="ssh">{$i18n.t('ui:sync.sshAgent')}</option>
        </select>
      </label>
    </div>
    <div class="sync-actions">
      <button disabled={busy}>{$i18n.t('ui:sync.previewConnection')}</button>
      {#if connected}
        <button type="button" onclick={() => { clearReview('connection'); editing = false; }} disabled={busy}>
          {$i18n.t('ui:sync.cancelEdit')}
        </button>
      {/if}
    </div>
  </form>
  {@render reviewAt('connection')}
{/snippet}

{#snippet rootAssignments(workspaces: SyncStatus['unconfiguredWorkspaces'])}
  <div class="sync-group">
    <h3>{$i18n.t('ui:sync.assignRoots')}</h3>
    <p class="sync-copy">{$i18n.t('ui:sync.assignHint')}</p>
    <ul class="sync-list">
      {#each workspaces as workspace (workspace.id)}
        {@const slot = `root:${workspace.id}`}
        <li class="sync-row">
          <WorkspaceFolderField id={`sync-root-${workspace.id}`} bind:value={roots[workspace.id]} onedit={() => clearReview(slot)}
            label={$i18n.t('ui:sync.rootFor', { name: workspace.name })} placeholder={$i18n.t('ui:sync.rootPlaceholder')}
            workspaceId={workspace.id} disabled={busy} />
          <div class="sync-actions">
            <button onclick={() => plan('workspace.attach', { root: roots[workspace.id] }, slot, workspace.id)} disabled={busy || !roots[workspace.id]}>
              {$i18n.t('ui:sync.previewRoot')}
            </button>
          </div>
          {@render reviewAt(slot)}
        </li>
      {/each}
    </ul>
  </div>
{/snippet}

<section class="workspace-section sync-page" id="catalog-sync" aria-label={$i18n.t('ui:app.catalogSync')}>
  {#if !restoring}
    <div class="sync-toolbar">
      <button onclick={() => refresh()} disabled={busy}>
        <RefreshCw size={17} strokeWidth={1.8} aria-hidden="true" />
        {$i18n.t('ui:sync.refresh')}
      </button>
    </div>
  {/if}
  {#if abort}
    <div class="sync-notice">
      <button onclick={() => abort?.abort()}>{$i18n.t('ui:sync.stopCurrent')}</button>
      <p>{$i18n.t('ui:sync.stopHint')}</p>
    </div>
  {/if}
  {#if error}<p class="sync-notice error" role="alert" bind:this={errorPanel} tabindex="-1">{renderFeedback($i18n, error)}</p>{/if}
  {#if message}<p class="sync-notice success-message" role="status">{renderFeedback($i18n, message)}</p>{/if}

  {#if restoring}
    <section class="restore-flow" aria-labelledby="restore-title">
      <div class="section-heading">
        <h2 id="restore-title">{$i18n.t('ui:workspaces.restoreLayout')}</h2>
        <a href="#/catalog-sync">{$i18n.t('ui:restore.exit')}</a>
      </div>
      {#if !offlineRestore}
        {@render migrationRehearsal()}
        <WorkspaceTransfer workspaces={listing?.workspaces ?? []} bind:rehearsalImport onrestoreBundle={openBundleRestore} />
      {/if}
      <ol class="restore-steps">
        {#each (offlineRestore ? offlineStages : restoreStages) as step (step)}
          {@const index = restoreStages.indexOf(step)}
          <li aria-current={index === restoreStageIndex ? 'step' : undefined} class:done={index < restoreStageIndex}>
            {$i18n.t(restoreStageLabels[step])}
          </li>
        {/each}
      </ol>
      <div class="restore-step">
        {#if restoreStage}
          <h3 id="restore-step-title" tabindex="-1">
            {$i18n.t(restoreStage === 'done' ? 'ui:restore.done' : restoreStageLabels[restoreStage])}
          </h3>
        {/if}
        {#if !offlineRestore}
          <div hidden={restoreStage !== 'account'}>
            <GitHub active={true} accountsOnly onready={flow.accountReady} />
          </div>
        {/if}
        {#if restoreStage === 'connection'}
          {@render connectionForm(true)}
        {:else if restoreStage === 'download' && connected}
          <p><strong>{connected.repository.owner}/{connected.repository.name}</strong> · {connected.branch}</p>
          <p>{$i18n.t('ui:restore.downloadHint')}</p>
          <button class="primary-button" onclick={() => plan('sync.download', {})} disabled={busy}>
            {$i18n.t('ui:sync.previewDownload')}
          </button>
          {@render reviewAt('sync.download')}
        {:else if restoreStage === 'roots' && status}
          {@render rootAssignments(offlineRestore ? status.unconfiguredWorkspaces.filter(ws => ws.id === targetWorkspaceId) : status.unconfiguredWorkspaces)}
          {@render restorePicker()}
        {:else if restoreStage === 'done'}
          <p>{$i18n.t(offlineRestore ? 'ui:transfer.ready' : 'ui:restore.doneHint')}</p>
          {@render restorePicker()}
          <div class="sync-actions">
            <a class="button-link primary-button" href="#/projects">{$i18n.t('ui:overview.openProjects')}</a>
            {#if status?.pending}
              <a href="#/catalog-sync">{$i18n.t('ui:overview.reviewPlacement')}</a>
            {/if}
          </div>
        {:else if restoreStage === null}
          {#if !error}
            <p role="status">{$i18n.t('ui:app.checking')}</p>
          {:else}
            <button onclick={() => refresh()} disabled={busy}>{$i18n.t('ui:sync.refresh')}</button>
          {/if}
        {/if}
        {#if cloneCompletion && (restoreStage === 'roots' || restoreStage === 'done')}
          <CloneCompletion verified={cloneCompletion} workspaceId={cloneCompletion.workspaceId}
            dismiss={() => cloneAttempt = null} />
        {/if}
      </div>
    </section>
  {:else}
    {@render migrationRehearsal()}
    <WorkspaceTransfer workspaces={listing?.workspaces ?? []} bind:rehearsalImport onrestoreBundle={openBundleRestore} catalogMappings={!!connected?.remoteRevision} />
    <RestoreProfiles workspaces={listing?.workspaces ?? []} />
    <div class="sync-columns">
      <section aria-labelledby="sync-title">
        <h2 id="sync-title" tabindex="-1">{$i18n.t('ui:sync.repository')}</h2>
        {#if connected}
          <p class="sync-copy">{$i18n.t('ui:sync.repositoryHint')}</p>
          <div class="sync-connection">
            <dl>
              <div>
                <dt>{$i18n.t('ui:sync.repositoryLabel')}</dt>
                <dd>
                  <strong>{connected.repository.owner}/{connected.repository.name}</strong>
                  <span class="sync-badge">{$i18n.t('ui:sync.connected')}</span>
                </dd>
              </div>
              <div>
                <dt>{$i18n.t('ui:sync.branchLabel')}</dt>
                <dd>{connected.branch}</dd>
              </div>
              <div>
                <dt>{$i18n.t('ui:sync.commitLabel')}</dt>
                <dd>
                  {#if connected.remoteRevision}
                    <CommitReference revision={connected.remoteRevision} repository={connected.repository} />
                  {:else}
                    {$i18n.t('ui:sync.noAcceptedTransfer')}
                  {/if}
                </dd>
              </div>
            </dl>
            {#if !editing}
              <button onclick={editConnection} disabled={busy}>{$i18n.t('ui:sync.changeConnection')}</button>
            {/if}
          </div>
          {#if autoSync?.state === 'disabled'}
            <p class="sync-copy">{$i18n.t('ui:sync.autoDisabled')}</p>
          {:else if autoSync}
            <p class="sync-copy">{$i18n.t('ui:sync.autoEnabled')}</p>
            {#if autoSync.state === 'conflict'}
              <p class="sync-notice error" role="status">{$i18n.t('ui:sync.autoConflict')}</p>
            {:else if autoSync.state === 'failed'}
              <p class="sync-notice error" role="status">{$i18n.t('ui:sync.autoFailed')}</p>
            {:else if autoSync.state === 'applied'}
              <p class="sync-notice success-message" role="status">{$i18n.t('ui:sync.autoApplied')}</p>
            {/if}
            <CatalogCheckHistory activity={autoSync} />
            {@render automationRecovery(autoSync)}
          {/if}
          {#if autoUpload?.connection}
            <div class="sync-auto-upload">
              <label>
                <input type="checkbox" checked={autoUploadEnabled} disabled={autoUploadSaving}
                  aria-describedby="catalog-auto-upload-help" onchange={(event) => {
                    event.currentTarget.checked = autoUploadEnabled;
                    void changeAutomaticUpload();
                  }} />
                {$i18n.t('ui:sync.autoUploadLabel')}
              </label>
              <p id="catalog-auto-upload-help">{$i18n.t('ui:sync.autoUploadHint')}</p>
              {#if autoUploadError}
                <p class="error" role="alert">{renderFeedback($i18n, autoUploadError)}</p>
              {:else if autoUploadEnabled}
                <div role="status">
                  {#if autoUpload.state === 'baseline-required'}
                    <p>{$i18n.t('ui:sync.autoUploadBaseline')}</p>
                  {:else if autoUpload.state === 'paused'}
                    <p>{$i18n.t('ui:sync.autoUploadPaused')}</p>
                  {:else if autoUpload.state === 'waiting'}
                    <p>{$i18n.t('ui:sync.autoUploadWaiting')}</p>
                  {:else if autoUpload.state === 'uploading'}
                    <p>{$i18n.t('ui:sync.autoUploadSending')}</p>
                  {:else if autoUpload.state === 'conflict'}
                    <p class="error">{$i18n.t('ui:sync.autoUploadConflict')}</p>
                  {:else if autoUpload.state === 'blocked'}
                    <p class="error">{$i18n.t('ui:sync.checkBlocked')}</p>
                  {:else if autoUpload.state === 'failed'}
                    <p class="error">{$i18n.t('ui:sync.autoUploadFailed')}</p>
                  {:else if autoUpload.state === 'uploaded' && autoUpload.commit}
                    <p>{$i18n.t('ui:sync.autoUploadSent')} <CommitReference revision={'git:' + autoUpload.commit} repository={connected.repository} /></p>
                  {:else if autoUpload.state === 'current' || autoUpload.state === 'idle'}
                    <p>{$i18n.t('ui:sync.autoUploadCurrent')}</p>
                  {/if}
                  {#if autoUpload.errorCode}<p><code>{autoUpload.errorCode}</code></p>{/if}
                  {#if autoUpload.nextAttemptAt}
                    <p>{$i18n.t('ui:sync.nextUploadAttempt')} <time datetime={autoUpload.nextAttemptAt}>
                      {transferTime.format(new Date(autoUpload.nextAttemptAt))}
                    </time></p>
                  {/if}
                  {@render automationRecovery(autoUpload)}
                </div>
              {/if}
            </div>
          {/if}
        {:else if status}
          <p class="sync-copy">{$i18n.t('ui:sync.noRemote')}</p>
          <a href="#/github">{$i18n.t('ui:app.github')}</a>
        {/if}

        {#if status && (!connected || editing)}
          {@render connectionForm(false)}
        {/if}

        {#if connected}
          <ul class="sync-list sync-transfers">
            {#each transfers as transfer (transfer.command)}
              <li class="sync-row">
                <div class="sync-transfer">
                  <h3>{$i18n.t(transfer.title)}</h3>
                  <div>
                    <p>{$i18n.t(transfer.direction)}</p>
                    <p>{$i18n.t('ui:sync.catalogOnly')}</p>
                  </div>
                  <button onclick={() => plan(transfer.command, {})} disabled={busy}>{$i18n.t(transfer.button)}</button>
                </div>
                {@render reviewAt(transfer.command)}
              </li>
            {/each}
          </ul>
        {/if}
      </section>

      <section class="sync-local" aria-labelledby="sync-local-title">
        <h2 id="sync-local-title" tabindex="-1">{$i18n.t('ui:sync.applyStructure')}</h2>
        <p class="sync-copy">
          {$i18n.t('ui:sync.localHint')}
          <strong>{$i18n.t('ui:sync.separateReview')}</strong>
        </p>
        {#if restoreWorkspace}
          <details bind:open={restoreOpen}>
            <summary>{$i18n.t('ui:restore.project')}</summary>
            {#if restoreOpen}{@render restorePicker()}{/if}
          </details>
        {/if}
        {#if restoreOutcomeError}<p class="error" role="alert">{renderFeedback($i18n, restoreOutcomeError)}</p>{/if}
        {#if cloneCompletion}
          {#key cloneCompletion}
            <CloneCompletion verified={cloneCompletion} workspaceId={cloneCompletion.workspaceId}
              dismiss={() => cloneAttempt = null} />
          {/key}
        {/if}
        {#if status}
          {#if status.unconfiguredWorkspaces.length}
            {@render rootAssignments(status.unconfiguredWorkspaces)}
          {/if}

          {#if status.pending || status.recorded}
            <form class="placement-controls" role="search" aria-label={$i18n.t('ui:sync.searchPlacements')} onsubmit={searchPlacements}>
              <div class="placement-search">
                <input type="search" bind:value={placementInput} aria-label={$i18n.t('ui:sync.searchPlacements')}
                  placeholder={$i18n.t('ui:sync.placementSearchPlaceholder')}
                  oninput={event => {
                    placementQuery = event.currentTarget.value.trim().toLocaleLowerCase();
                    placementPage = 1;
                  }} />
                <button type="submit">
                  <Search size={17} aria-hidden="true" />
                  {$i18n.t('ui:sync.placementSearchButton')}
                </button>
              </div>
              <div class="placement-filters">
                {#if status.recorded}
                  <label>
                    <input type="checkbox" bind:checked={placementRecorded} onchange={() => placementPage = 1} />
                    {$i18n.t('ui:sync.recordedPlacements', { count: status.recorded })}
                  </label>
                {/if}
                {#if placementWorkspaces.length > 1}
                  <select bind:value={placementWorkspace} onchange={() => placementPage = 1} aria-label={$i18n.t('ui:sync.filterWorkspace')}>
                    <option value="">{$i18n.t('ui:sync.allWorkspaces')}</option>
                    {#each placementWorkspaces as ws (ws.id)}
                      <option value={ws.id}>{ws.name}</option>
                    {/each}
                  </select>
                {/if}
                <select bind:value={placementFilter} onchange={() => placementPage = 1} aria-label={$i18n.t('ui:sync.placementType')}>
                  <option value="">{$i18n.t('ui:sync.allPlacementTypes')}</option>
                  {#each Object.entries(placementTypes) as [value, { label }] (value)}
                    <option {value}>{$i18n.t(label)}</option>
                  {/each}
                </select>
                {#if selectableVisiblePlacements.length}
                  <button type="button" onclick={selectVisiblePlacements} disabled={busy || placementLoading || selectedPlacements.length >= placementBatchLimit}>
                    {$i18n.t('ui:sync.selectVisiblePlacements')}
                  </button>
                {/if}
                {#if placementInput || placementQuery || placementFilter || placementWorkspace}
                  <button type="button" onclick={() => { placementWorkspace = ''; clearPlacementFilters(); }}>{$i18n.t('ui:sync.clearPlacementFilters')}</button>
                {/if}
              </div>
            </form>
            <div class="placement-summary">
              {#if placementLoading}
                <p class="placement-count" role="status">{$i18n.t('ui:app.checking')}</p>
              {:else if placementError}
                <p class="error" role="alert">{renderFeedback($i18n, placementError)}</p>
              {:else if placementData}
                <p class="placement-count" role="status">{placementPageCount > 1
                ? $i18n.t('ui:sync.placementRange', {
                    start: placementStart + 1, end: placementStart + visiblePlacements.length, total: matchingPlacementCount
                  })
                : $i18n.t('ui:sync.placementCount', { shown: matchingPlacementCount, total: placementRecorded ? status.recorded : status.pending })}
                </p>
              {/if}
              <Pagination page={placementData?.page.page ?? 1} pageCount={placementPageCount} label={$i18n.t('ui:sync.placementPages')}
                onpage={page => placementPage = page} disabled={busy || placementLoading} />
            </div>
            {#if selectedItems.length}
              <div class="placement-batch">
                <p role="status">{$i18n.t('ui:sync.placementBatchSize', { folders: selectedCategories.length, repositories: selectedClones.length })}</p>
                <div class="sync-actions">
                  {#if selectedCategories.length}
                    <button type="button" onclick={() => planBatch('category.place')} disabled={busy}>
                      {$i18n.t('ui:sync.previewFolderBatch')}
                    </button>
                  {/if}
                  {#if selectedClones.length}
                    <button type="button" onclick={() => planBatch('repo.clone')} disabled={busy}>
                      {$i18n.t('ui:sync.previewCloneBatch')}
                    </button>
                  {/if}
                  <button type="button" onclick={() => { selectedItems = []; clearReview(placementBatchSlot); }} disabled={busy}>
                    {$i18n.t('ui:sync.clearPlacementSelection')}
                  </button>
                </div>
              </div>
              {@render reviewAt(placementBatchSlot)}
            {/if}
            {#if visiblePlacements.length}
              <ul class="sync-list sync-placements">
                {#each visiblePlacements as item (`${item.workspaceId}:${item.entityId}`)}
                  {@const slot = `place:${item.workspaceId}:${item.entityId}`}
                  {@const isRepository = item.kind === 'repository'}
                  {@const type = placementType(item)}
                  {@const previewLabel = item.state === 'verified' ? null : placementTypes[type].preview}
                  <li class="sync-row" id={`sync-placement-${item.workspaceId}-${item.entityId}`} tabindex="-1">
                    <div class="sync-placement">
                      {#if batchPlacementType(item)}
                        <input type="checkbox" class="placement-checkbox" checked={selectedPlacements.includes(item.entityId)}
                          aria-label={$i18n.t(isRepository ? 'ui:sync.selectPendingRepository' : 'ui:sync.selectPendingFolder', { path: item.desiredPath })}
                          title={batchWorkspace && batchWorkspace !== item.workspaceId ? $i18n.t('ui:sync.batchOneWorkspace') : undefined}
                          disabled={busy || placementLoading || (!!batchWorkspace && batchWorkspace !== item.workspaceId) ||
                            (selectedPlacements.length >= placementBatchLimit && !selectedPlacements.includes(item.entityId))}
                          onchange={event => selectPlacement(item, event.currentTarget.checked)} />
                      {:else}
                        <span class="sync-icon">
                          {#if isRepository}<GitBranch size={21} strokeWidth={1.7} aria-hidden="true" />
                          {:else}<Folder size={21} strokeWidth={1.7} aria-hidden="true" />{/if}
                        </span>
                      {/if}
                    <div>
                      <strong>{item.desiredPath}</strong>
                      <p>
                        {$i18n.t(isRepository ? 'ui:sync.repositoryKind' : 'ui:sync.folderKind')}
                        {#if placementWorkspaces.length > 1 && workspaceNames.get(item.workspaceId)} · {workspaceNames.get(item.workspaceId)}{/if}
                      </p>
                      {#if type === 'local-binding'}
                        <p>{$i18n.t('ui:sync.localOnly')}</p>
                      {/if}
                      {#if item.state === 'verified'}<p>{$i18n.t('ui:sync.placementVerified')}</p>
                      {:else if item.state === 'needs-verification'}<p>{$i18n.t('ui:sync.placementNeedsVerification')}</p>{/if}
                    </div>
                    {#if previewLabel}
                      <button onclick={() => planPlacement(item, slot)} disabled={busy || placementLoading}>
                        {$i18n.t(previewLabel)}
                      </button>
                    {/if}
                  </div>
                  {@render reviewAt(slot)}
                </li>
              {/each}
            </ul>
            {#if placementPageCount > 1}
              <div class="placement-summary">
                <Pagination page={placementData?.page.page ?? 1} pageCount={placementPageCount} label={$i18n.t('ui:sync.placementPages')}
                  onpage={page => placementPage = page} disabled={busy || placementLoading} />
              </div>
            {/if}
            {:else if placementData}
              <p class="sync-empty">{$i18n.t('ui:sync.noPlacementMatches')}</p>
            {/if}
            {#if !placementRecorded && visiblePlacements.length && status.pending > 1 && status.pendingCategories}
              <p class="sync-copy sync-placement-hint">{$i18n.t('ui:sync.placementHint')}</p>
            {/if}
          {/if}

          {#if status.orphanBindings.length}
            <div class="sync-group">
              <h3>{$i18n.t('ui:sync.retainedFolders')}</h3>
              <p class="sync-copy">{$i18n.t('ui:sync.orphanHint')}</p>
              <ul class="sync-list">
                {#each status.orphanBindings as item (`${item.workspaceId}:${item.binding.entityId}`)}
                  {@const slot = `orphan:${item.workspaceId}:${item.binding.entityId}`}
                  <li class="sync-row">
                    <h4>{item.binding.actualRelativePath}</h4>
                    <p class="root-path">{$i18n.t('ui:sync.localRoot', { root: item.root })}</p>
                    <label class="form-field">
                      <span>{$i18n.t('ui:sync.orphanPolicy')}</span>
                      <select bind:value={orphanPolicies[slot]} onchange={() => { clearReview(slot); orphanRisk[slot] = false; }} disabled={busy}>
                        <option value="">{$i18n.t('ui:sync.choose')}</option>
                        <option value="keep-files">{$i18n.t('ui:sync.unlink')}</option>
                        <option value="quarantine">{$i18n.t('ui:sync.quarantine')}</option>
                      </select>
                    </label>
                    {#if orphanPolicies[slot] === 'quarantine'}
                      <label class="sync-choice">
                        <input type="checkbox" bind:checked={orphanRisk[slot]} onchange={() => clearReview(slot)} disabled={busy} />
                        {$i18n.t('ui:sync.orphanRisk')}
                      </label>
                    {/if}
                    <div class="sync-actions">
                      <button onclick={() => plan('orphan.remove', {
                        entityId: item.binding.entityId,
                        removalPolicy: orphanPolicies[slot],
                        acknowledgeRisk: orphanRisk[slot] ?? false
                      }, slot, item.workspaceId)} disabled={busy || !orphanPolicies[slot]}>
                        {$i18n.t('ui:sync.previewOrphan')}
                      </button>
                    </div>
                    {@render reviewAt(slot)}
                  </li>
                {/each}
              </ul>
            </div>
          {/if}
          {#if !hasLocalWork}<p class="sync-empty">{$i18n.t('ui:sync.noLocalWork')}</p>{/if}
        {/if}
      </section>
    </div>

    <section class="sync-history" aria-labelledby="sync-history-title">
      <h2 id="sync-history-title" tabindex="-1" bind:this={transferHistoryHeading}>{$i18n.t('ui:sync.transferHistory')}</h2>
      {#if history?.length}
        <ul class="sync-list">
          {#each history as item (item.id)}
            {@const canResume = item.recovery.nextAction === 'verify-and-resume'}
            {@const canStop = item.recovery.phase !== 'local-accepted' && (item.state === 'running' || item.state === 'interrupted')}
            {@const observedAt = item.finishedAt ?? item.startedAt}
            <li>
              <div class="sync-history-row">
                <strong>{commandTitle(item.command)}</strong>
                <span>{$i18n.t(item.recovery.phase === 'local-accepted' ? 'ui:sync.metadataAccepted' : `ui:sync.recovery.${item.recovery.phase}`)}</span>
                {#if item.recovery.phase !== 'local-accepted'}<span>{label($i18n.t, item.state)}</span>{/if}
                <span>{$i18n.t(item.trigger === 'automatic' ? 'ui:sync.automaticTransfer' : 'ui:sync.manualTransfer')}</span>
                {#if observedAt}<time datetime={observedAt}>{transferTime.format(new Date(observedAt))}</time>{/if}
                {#if item.commit}<CommitReference revision={item.commit} repository={item.repository} />{/if}
              </div>
              {#if item.error || canResume || canStop}
                <p class="root-path">{item.id}</p>
              {/if}
              {#if item.error}<p class="error">{item.error.code ? `[${item.error.code}] ` : ''}{item.error.message}</p>{/if}
              {#if item.recovery.inspectionError}<p class="error">{item.recovery.inspectionError.message}</p>{/if}
              {#if item.recovery.nextAction === 'fresh-review'}<p class="muted">{$i18n.t('ui:sync.recovery.fresh-review')}</p>{/if}
              {#if item.recovery.nextAction === 'wait-or-stop'}<p class="muted">{$i18n.t('ui:sync.recovery.wait-or-stop')}</p>{/if}
              {#if canResume || canStop}
                <div class="sync-actions">
                  {#if canResume}<button onclick={() => operate(item.id, 'resume')} disabled={busy}>{$i18n.t('ui:sync.verifyTransfer')}</button>{/if}
                  {#if canStop}<button onclick={() => operate(item.id, 'cancel')} disabled={busy}>{$i18n.t('ui:sync.stopTransfer')}</button>{/if}
                </div>
              {/if}
            </li>
          {/each}
        </ul>
      {:else if history}
        <p class="sync-empty">{$i18n.t('ui:sync.noHistory')}</p>
      {/if}
    </section>
  {/if}
</section>

{#snippet automationRecovery(issue: CatalogAutomationIssue)}
  {#if issue.operationId && issue.recovery}
    <p class="sync-copy">{$i18n.t(issue.recovery.phase === 'local-accepted' ? 'ui:sync.metadataAccepted' : `ui:sync.recovery.${issue.recovery.phase}`)} <code>{issue.operationId}</code></p>
    <button type="button" onclick={() => transferHistoryHeading?.focus()}>{$i18n.t('ui:sync.transferHistory')}</button>
  {/if}
{/snippet}

<style>
  .restore-selection { border: 1px solid var(--line); border-radius: .5rem; padding: .75rem; margin-block: 1rem; }
  .restore-selection h4 { margin-block: 0 .65rem; }
  .restore-flow { max-inline-size: 48rem; }
  .restore-steps {
    display: flex;
    flex-wrap: wrap;
    gap: 0.5rem 1.5rem;
    margin-block: 1rem 1.5rem;
    padding-inline-start: 1.5rem;
    color: var(--text-muted);
  }
  .restore-steps [aria-current="step"] { font-weight: 700; color: var(--text); }
  .restore-steps .done::marker { content: '✓  '; color: var(--success); }
  .restore-step h3 { margin-block: 0 0.75rem; }
  .restore-step > p { margin-block: 0.5rem 1rem; }
  .sync-page { font-size: 1rem; }
  .sync-page button { min-height: 2.625rem; font-size: var(--text-body); }
  .sync-toolbar { display: flex; justify-content: flex-end; margin-block-end: 1.125rem; }
  .sync-columns {
    --column-gap: 1.875rem;
    display: grid;
    grid-template-columns: minmax(0, 44fr) minmax(0, 56fr);
    gap: var(--column-gap);
  }
  .sync-local { border-inline-start: 1px solid var(--line); padding-inline-start: var(--column-gap); }
  h2 { font-size: 1.375rem; }
  h4, h5 { margin: 0; font-size: 1rem; font-weight: 650; overflow-wrap: anywhere; }
  .sync-auto-upload { margin: 1rem 0; }
  .sync-auto-upload label { display: inline-flex; align-items: center; gap: 0.5rem; font-weight: 650; }
  .sync-auto-upload p { margin: 0.35rem 0; }
  .sync-auto-upload p:not(.error) { color: var(--text-muted); }
  .sync-copy { margin: 0.625rem 0 1.25rem; color: var(--text-muted); }
  .sync-copy strong { display: block; margin-block-start: 0.25rem; color: var(--text); font-weight: 650; }
  .sync-notice { margin-block: 0 1rem; }
  .sync-notice p { margin-block-end: 0; color: var(--text-muted); }
  .sync-connection {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    margin-block-end: 1.375rem;
  }
  .sync-connection dl { display: block; grid-area: 1 / 1 / 2 / -1; margin: 0; font-size: inherit; }
  .sync-connection dl div {
    display: grid;
    grid-template-columns: 9.625rem minmax(0, 1fr);
    gap: 0.625rem;
    align-items: baseline;
    padding-block: 0.1875rem;
  }
  .sync-connection:has(button) dl div:last-child { padding-inline-end: 10rem; }
  .sync-connection dt { font-size: var(--text-body); font-weight: 500; }
  .sync-connection button { grid-area: 1 / 2; align-self: end; justify-self: end; }
  .sync-connection dd { margin: 0; font: inherit; overflow-wrap: anywhere; }
  .sync-badge {
    display: inline-block;
    margin-inline-start: 0.375rem;
    padding: 0.125rem 0.5rem;
    border-radius: 1rem;
    background: var(--subtle);
    font-size: var(--text-secondary);
    white-space: nowrap;
  }
  .sync-badge::before {
    content: '';
    display: inline-block;
    width: 0.45rem;
    height: 0.45rem;
    margin-inline-end: 0.3125rem;
    border-radius: 50%;
    background: var(--status-dot);
    vertical-align: 0.1em;
  }
  .sync-list { margin: 0; padding: 0; list-style: none; }
  .sync-row { padding-block: 1.125rem; }
  .sync-transfer, .sync-placement {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto;
    align-items: start;
    gap: 0.75rem 1rem;
  }
  .sync-transfer { grid-template-columns: minmax(4.5rem, auto) minmax(0, 1fr) auto; }
  .sync-transfer h3, .sync-transfer button { align-self: start; }
  .sync-transfer button { min-inline-size: 8.75rem; }
  .sync-transfer p, .sync-placement p { margin: 0; color: var(--text-muted); }
  .sync-transfer p + p, .sync-placement p + p { margin-block-start: 0.1875rem; }
  .sync-placement { align-items: center; }
  .sync-placement button { min-inline-size: 9.25rem; }
  .sync-placement strong { font-size: 1.125rem; overflow-wrap: anywhere; }
  .sync-icon {
    display: grid;
    place-items: center;
    width: 2.625rem;
    height: 2.625rem;
    border-radius: 0.625rem;
    background: var(--subtle);
  }
  .sync-placements .sync-row:focus-visible { outline: 2px solid var(--focus); outline-offset: -2px; }
  .sync-placements .sync-row:first-child { border-block-start: 0; padding-block-start: 0.5rem; }
  .placement-controls { display: grid; gap: 0.625rem; }
  .placement-search { display: grid; grid-template-columns: minmax(0, 1fr) auto; gap: 0.5rem; }
  .placement-filters { display: flex; flex-wrap: wrap; gap: 0.5rem; }
  .placement-controls .placement-filters select { width: auto; max-inline-size: 100%; }
  .placement-batch { margin-block: 0.75rem; padding: 0.75rem; background: var(--surface); border: 1px solid var(--line); border-radius: 0.375rem; }
  .placement-batch p { margin: 0; font-weight: 600; }
  .placement-checkbox { margin-inline: 0.375rem; }
  .placement-summary { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 0.5rem; margin-block: 0.375rem; }
  .placement-count { margin: 0.625rem 0 0.5rem; color: var(--text-muted); font-size: var(--text-secondary); }
  .sync-placement-hint { margin-block: 0.125rem 0; }
  .sync-empty { margin: 1rem 0 0; color: var(--text-muted); }
  .sync-history, .sync-group { border-block-start: 1px solid var(--line); padding-block-start: 1.25rem; }
  .sync-history { margin-block-start: 2rem; padding-block-start: 1.5rem; }
  .sync-history .sync-list { margin-block-start: 0.75rem; }
  .sync-history li { padding-block: 0.625rem; }
  .sync-history li + li { border-block-start: 1px solid var(--line); }
  .sync-history-row { display: flex; align-items: baseline; flex-wrap: wrap; gap: 0.375rem 1rem; }
  .sync-history-row > :is(span, time) { color: var(--text-muted); }
  .sync-history-row > span { padding-inline-start: 1rem; border-inline-start: 1px solid var(--line); }
  .sync-connection-form { margin-block-start: 1.25rem; display: grid; gap: 0.875rem; }
  .sync-fields, .sync-values { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 0.75rem; }
  .form-field { display: grid; gap: 0.375rem; }
  .form-field span { font-weight: 650; }
  .sync-actions { display: flex; flex-wrap: wrap; gap: 0.5rem; margin-block-start: 0.75rem; }
  .sync-connection-form .sync-actions { margin-block-start: 0; }
  .sync-connection-form + .sync-preview, .sync-connection-form ~ .sync-transfers { margin-block-start: 1.25rem; }
  .sync-choice { display: flex; align-items: flex-start; gap: 0.5rem; }
  .sync-choice input { margin-block-start: 0.375rem; }
  .sync-row .sync-choice { margin-block-start: 0.625rem; }
  .sync-preview { padding: 1rem; margin-block-start: 0.875rem; }
  .sync-preview :is(h5, .sync-conflict) { margin-block-start: 0.875rem; }
  .clone-placement-form { display: grid; gap: 0.75rem; margin-block: 0.75rem; }
  .catalog-changes {
    display: flex;
    flex-wrap: wrap;
    gap: 0.75rem 1.25rem;
    margin-block: 1rem;
  }
  .catalog-changes dt { color: var(--text-muted); }
  .catalog-changes dd { margin: 0; font-size: 1.125rem; font-weight: 700; }
  .catalog-details { margin-block-start: 1rem; border-block-start: 1px solid var(--line); padding-block-start: 0.75rem; }
  .catalog-details summary { cursor: pointer; font-weight: 650; }
  .sync-preview p { margin-block: 0.625rem; }
  .sync-preview .sync-json {
    max-height: 10rem;
    margin: 0.375rem 0 0.75rem;
    padding: 0.5rem;
    border: 1px solid var(--line);
    border-radius: 0.375rem;
    background: var(--surface);
  }
  .preview-list { margin: 0.375rem 0 0.625rem; padding-inline-start: 1.25rem; }
  .catalog-workspace { margin-block: 0.625rem; overflow-wrap: anywhere; }
  .catalog-workspace h6 { margin: 0 0 0.5rem; font-size: var(--text-body); font-weight: 650; }
  .catalog-note, .catalog-repositories span { color: var(--text-muted); }
  .catalog-group { padding-block: 0.625rem; border-block-start: 1px solid var(--line); }
  .catalog-path { display: flex; align-items: baseline; gap: 0.5rem; font-weight: 600; }
  .catalog-path :global(svg) { flex: none; align-self: start; margin-block-start: 0.2rem; }
  .catalog-repositories { padding-inline-start: 1.5rem; }
  .catalog-repositories li {
    display: flex;
    flex-wrap: wrap;
    justify-content: space-between;
    gap: 0.125rem 0.75rem;
    padding-block-start: 0.375rem;
  }
  .catalog-repository-metadata { flex-basis: 100%; min-inline-size: 0; }
  .sync-values dd { margin: 0; }
  .sync-conflict + button { margin-block-start: 0.75rem; }

  @media (max-width: 75rem) and (min-width: 62.5625rem), (max-width: 35rem) {
    .sync-connection:has(button) dl div:last-child { padding-inline-end: 0; }
    .sync-connection button { grid-area: 2 / 1; justify-self: start; margin-block-start: 0.5rem; }
  }
  @media (max-width: 75rem) and (min-width: 62.5625rem) {
    .sync-transfer { grid-template-columns: auto minmax(0, 1fr); align-items: baseline; }
    .sync-transfer button { grid-column: 2; justify-self: start; }
  }
  @media (max-width: 62.5rem) {
    .sync-columns { grid-template-columns: minmax(0, 1fr); gap: 1.5rem; }
    .sync-local { border-inline-start: 0; border-block-start: 1px solid var(--line); padding: 1.25rem 0 0; }
    .sync-history { margin-block-start: 1.5rem; }
  }
  @media (max-width: 35rem) {
    .sync-transfer, .sync-placement { grid-template-columns: auto minmax(0, 1fr); gap: 0.5rem 0.75rem; }
    :is(.sync-transfer, .sync-placement) button { grid-column: 2; justify-self: start; }
    .sync-connection dl div { grid-template-columns: 6.25rem minmax(0, 1fr); }
    .sync-values { grid-template-columns: minmax(0, 1fr); }
  }
</style>
