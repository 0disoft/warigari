<script lang="ts">
  import DeviceExclusions from './DeviceExclusions.svelte';
  import { SyncReview } from './sync-review.svelte';
  import CatalogPreview from './CatalogPreview.svelte';
  import type { CatalogWorkspace } from './catalog-preview';
  import EnvironmentPanel from './EnvironmentPanel.svelte';
  import { onMount, tick, untrack } from 'svelte';
  import Folder from '@lucide/svelte/icons/folder';
  import GitBranch from '@lucide/svelte/icons/git-branch';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import Search from '@lucide/svelte/icons/search';
  import GitHub from './GitHub.svelte';
  import SyncRepositoryPicker from './SyncRepositoryPicker.svelte';
  import WorkspaceFolderField from './WorkspaceFolderField.svelte';
  import { CatalogPlacements, batchPlacementType } from './catalog-placements.svelte';
  import CatalogCheckHistory from './CatalogCheckHistory.svelte';
  import CatalogAutomation from './CatalogAutomation.svelte';
  import CatalogConflicts, { type Conflict, resolvable } from './CatalogConflicts.svelte';
  import CatalogTransferHistory, { type Operation } from './CatalogTransferHistory.svelte';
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
  import WorkspaceReadiness from './WorkspaceReadiness.svelte';
  import GitLabMapping from './GitLabMapping.svelte';
  import { command, commandOutcome, readRestoreInventory, readRestoreSelection, readSyncTransferHistory, readRestoreNext, saveRestoreSelection, type SavedRestoreCheckout, type SavedRestoreReviewResult, type WorkspaceRestoreOverview, type RestoreNextAction, type SavedRestoreReviewRow, type RestoreInventoryPage, type RestoreProject, type RestoreProgress, type RestoreSelection, type AutoSyncActivity, type PendingPlacement, type SyncPlacements, type SyncStatus, type WorkspaceListing } from './api';
  import type { RestoreOutcome } from './api';
  import { watchChanges } from './changes';
  import Pagination from './Pagination.svelte';
  import { i18n } from './i18n';
  import { feedback, renderFeedback, type Feedback } from './ui-text';
  import { useToasts } from './toasts';

  interface Problem { code?: string; entityId?: string; message: string }
  type Configuration = NonNullable<SyncStatus['configuration']>;
  interface Preview {
    command: string;
    arguments?: { repositoryId?: string; alternateName?: string };
    plan?: { id: string; state: string; catalogRevision?: string; localStateRevision?: string; conflicts: Conflict[]; actions?: { kind: string; path?: string; from?: string; to?: string; target?: string }[] };
    configuration?: Configuration;
    root?: string;
    targets?: CloneTarget[];
    workspaces?: CatalogWorkspace[];
    gitLabMappings?: { workspaceId: string; repositoryId: string; project: string }[];
    catalogDetails?: { entityId: string; change: 'added' | 'removed' | 'changed'; before?: string; after?: string; fields: string[] }[];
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
  let { updateWorkspace, status = $bindable(null), listing = null, autoSync, targetWorkspaceId, targetTask, restoring, offlineRestore, active }: {
    updateWorkspace: string | null;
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
  const reviews = new SyncReview<Review>(slot => JSON.stringify([
    active, restoring, offlineRestore, targetWorkspaceId, targetTask,
    status?.configuration, status?.catalogRevision, status?.localRevision,
    slot === placementBatchSlot ? placements.ids : null,
    slot === 'connection' ? [owner, repository, branch, transport, creating] : null,
    slot === 'restore-project' ? [restoreWorkspace?.id, restoreProjectId] : null,
    slot === restoreBatchSlot ? [restoreWorkspace?.id, selectedRestoreIDs, savedSelection?.revision] : null,
    slot === 'pinned-restore' ? restoreWorkspace?.id : null
  ]), () => {
    alternate = null;
    if (active && !abort) error = feedback('ui:sync.diagnosticStale');
  });
  let exclusions = $state<DeviceExclusions>();
  const review = $derived(reviews.current);
  let alternate = $state<AlternatePlacement | null>(null);
  let roots = $state<Record<string, string>>({});
  let orphanPolicies = $state<Record<string, string>>({});
  let orphanRisk = $state<Record<string, boolean>>({});
  let history = $state<Operation[] | null>(null);
  const transferTime = $derived(new Intl.DateTimeFormat($i18n.locale, { dateStyle: 'medium', timeStyle: 'short' }));
  let abort = $state<AbortController | null>(null);
  let refreshRequest = 0;
  const placementBatchSlot = 'placement-batch';
  const placements = new CatalogPlacements(() => active, () => clearReview(placementBatchSlot));
  const showPlacementTools = $derived(!!status?.pending || placements.recorded || !!placements.items.length);
  const placementRoots = $derived(new Map((listing?.workspaces ?? []).map(ws => [ws.id, ws])));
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
  let pendingSelectionSave: { request: number; refresh: boolean } | undefined;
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
    if (workspaceId === lastSelectionWorkspace && pendingSelectionSave?.request === selectionRequest) {
      pendingSelectionSave.refresh = true;
      return;
    }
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
    pendingSelectionSave = { request, refresh: false };
    busy = true;
    restoreSelectionError = '';
    try {
      const next = await saveRestoreSelection(current.workspaceId, current.revision, selectedRestoreIDs);
      if (request !== selectionRequest) return;
      savedSelection = next;
      selectedRestoreIDs = next.entries.map(item => item.id);
      restoreSelectionSaved = true;
      if (pendingSelectionSave.refresh) selectionReload++;
    } catch (cause) {
      if (request === selectionRequest) restoreSelectionError = feedback('ui:restoreSelection.error', cause);
    } finally {
      pendingSelectionSave = undefined;
      busy = false;
    }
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

  $effect(() => {
    if (review?.slot === 'pinned-restore' && review.workspaceId !== restoreWorkspace?.id) {
      clearReview('pinned-restore');
    }
  });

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

  function handleOwnerInput(value: string) {
    clearReview('connection');
    const trimmed = value.trim().replace(/^https?:\/\/github\.com\//i, '').replace(/^git@github\.com:/i, '').replace(/\.git$/i, '').replace(/^\/+|\/+$/g, '');
    const parts = trimmed.split('/');
    if (parts.length === 2 && parts[0] && parts[1]) {
      owner = parts[0];
      repository = parts[1];
    }
  }

  function commandTitle(name: string) {
    const key = commandLabels[name as keyof typeof commandLabels];
    return key ? $i18n.t(key) : name;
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
      const requested = new Set(placements.ids);
      const next = await command<SyncPlacements>('sync.placements', {
        summaryOnly: true, ...(requested.size ? { entityIds: [...requested] } : {})
      });
      statusRead = true;
      if (request !== refreshRequest) return;
      status = next.summary;
      placements.refresh(next, requested);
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
    if (reviews.clear(slot)) alternate = null;
  }

  function dismissReview(slot: string) {
    clearReview(slot);
    void reviews.restoreFocus(slot, restoring);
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
    if (!active) return;
    const ticket = reviews.begin(slot);
    busy = true;
    if (name === 'sync.upload') {
      selectedGitLab = Array.isArray(args.gitLabRepositoryIds) ? args.gitLabRepositoryIds : [];
    }
    error = '';
    message = '';
    alternate = null;
    const batchReview = slot === restoreBatchSlot ? savedReview : null;
    const expected = batchReview ?? restoreEvidence;
    try {
      const preview = await command<Preview>(name, args, workspaceId, 'plan');
      if (!reviews.pending(ticket)) return;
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
      reviews.present(ticket, { slot, preview, workspaceId, clonePlacement, relatedPlacements,
        createArgs: name === 'sync.create' ? { owner, name: repository, branch, transport } : undefined,
        restoreRevision: batchReview?.selectionRevision });
    } catch (cause) {
      if (reviews.pending(ticket)) error = feedback('ui:sync.planError', cause);
    } finally {
      if (reviews.pending(ticket) && !reviews.current) reviews.clear(slot);
      busy = false;
    }
  }

  let selectedGitLab = $state<string[]>([]);

  async function connect(guided: boolean) {
    const args = { owner, name: repository, branch, transport };
    if (creating && !guided) {
      await plan('sync.create', args, 'connection');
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

  function planBatch(kind: 'category.place' | 'repo.clone') {
    if (busy || !placements.batchWorkspace) return;
    const args = kind === 'category.place'
      ? { categoryIds: placements.categories.map(item => item.entityId) }
      : { repositoryIds: placements.clones.map(item => item.entityId) };
    void plan(kind, args, placementBatchSlot, placements.batchWorkspace);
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

  function canApprove(current: Review) {
    const { preview, slot } = current;
    if (!cloneCanApply(preview) || (!preview.plan?.id && !current.createArgs)) return false;
    const mappings = preview.gitLabMappings ?? [];
    return slot !== 'sync.upload' || (selectedGitLab.length === mappings.length &&
      selectedGitLab.every(id => mappings.some(mapping => mapping.repositoryId === id)));
  }

  async function apply(current: Review) {
    if (busy || !reviews.accepts(current) || !canApprove(current)) return;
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
    if (active && succeeded && current.clonePlacement) {
      if (current.clonePlacement.kind === 'alternate' && current.slot !== placementBatchSlot) {
        placements.input = current.clonePlacement.path;
        placements.query = placements.input.toLocaleLowerCase();
        placements.filter = 'repo.clone';
        placements.page = 1;
      }
      await plan('repo.clone', { repositoryIds: current.clonePlacement.repositoryIds }, current.slot, current.workspaceId);
    } else if (!succeeded && error) {
      reviews.forgetOrigin();
      await tick();
      if (active) errorPanel?.focus();
    } else {
      if (active) await reviews.restoreFocus(current.slot, restoring);
    }
  }

  async function resolve(current: Review) {
    const pending = current.preview.plan;
    if (busy || !reviews.accepts(current) || !pending || !resolvable(pending.conflicts)) return;
    busy = true;
    error = '';
    try {
      const preview = await command<Preview>('plan.resolve', {
        planId: pending.id,
        resolutions: pending.conflicts.map(c => ({ conflictId: c.id, choice: reviews.decisions[c.id!] }))
      });
      reviews.replace(current, { ...current, preview });
    } catch (cause) {
      if (reviews.accepts(current)) error = feedback('ui:sync.conflictError', cause);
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

    const hasPlacementTarget = targetTask === 'placement' && placementWorkspaces.some(ws => ws.id === targetWorkspaceId);
    if (hasPlacementTarget && placementTarget !== key) {
      placementTarget = key;
      placements.clearFilters();
      placements.recorded = false;
      placements.workspace = targetWorkspaceId;
      placements.data = null;
      untrack(() => placements.revision++);
      return;
    }
    if (hasPlacementTarget && (placements.loading || placements.data?.workspace !== targetWorkspaceId)) return;
    const placement = hasPlacementTarget ? placements.rows[0] : undefined;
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

{#snippet reviewData(data: unknown, title: string)}
  <!-- svelte-ignore a11y_no_noninteractive_tabindex (Allow keyboard scrolling in the bounded preview.) -->
  <pre class="sync-json" role="region" tabindex="0" aria-label={title}>{JSON.stringify(data, null, 2)}</pre>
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
        <PinnedRestore {workspaceId} onimport={() => refresh(true, false)} selected={selectedRestoreIDs} disabled={busy}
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
          {#key savedSelection.revision}
            <EnvironmentPanel {workspaceId} disabled={busy || selectionChanged} />
            <WorkspaceReadiness {workspaceId} disabled={busy || selectionChanged} onreview={() => previewSavedProjects()} />
          {/key}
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
    <section class="plan-preview sync-preview" aria-label={$i18n.t('ui:sync.reviewPlan')} bind:this={reviews.panel} tabindex="-1">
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
        {#if preview.catalogDetails?.length}
          <div class="catalog-diff">
            <h4>{$i18n.t('ui:sync.catalogChanges')} ({preview.catalogDetails.length} / {changes.added + changes.removed + changes.changed})</h4>
            {#each preview.catalogDetails as row (row.entityId)}
              <p data-change={row.change}>{$i18n.t(`ui:sync.${row.change}`)} · <code>{row.entityId}</code>
                {#if row.before || row.after}{row.before ?? '∅'} → {row.after ?? '∅'}{/if}
                {row.fields.join(', ')}
              </p>
            {/each}
          </div>
        {/if}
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
        <CatalogConflicts {conflicts} {busy} bind:decisions={reviews.decisions} {explainProblem} {reviewData} resolve={() => resolve(current)} />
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
              disabled={busy || !canApprove(current)}>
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
              <CatalogPreview workspaces={preview.workspaces} uploading={false} />
            </details>
          {:else}
            <h5>{$i18n.t('ui:sync.reviewCatalog')}</h5>
            <CatalogPreview workspaces={preview.workspaces} uploading={slot === 'sync.upload'} />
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
      {#if status?.connected}
        {@const pending = status.workspaces.filter(ws => ws.pending > 0)}
        {#if pending.length}
          <details>
            <summary>{$i18n.t('ui:overview.pendingPlacement', { count: status.pending })}</summary>
            {#each pending as ws (ws.id)}
              <p><a href={'#/catalog-sync?' + new URLSearchParams({workspace:ws.id, task:'placement'})}>{ws.name} · {ws.pending}</a></p>
            {/each}
          </details>
        {/if}
        <a href="#/setup">{$i18n.t('ui:setup.title')}</a>
        <a href="#/overview">{$i18n.t('ui:health.title')}</a>
      {/if}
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
    <div class="sync-columns">
      <section aria-labelledby="sync-title">
        {#if updateWorkspace && updateWorkspace === targetWorkspaceId}
          <a class="button-link" href={'#/overview?' + new URLSearchParams({ update: updateWorkspace })}>
            {$i18n.t('ui:flow.return')}
          </a>
        {/if}
        <h2 id="sync-title" tabindex="-1">{$i18n.t('ui:sync.repository')}</h2>
        {#if connected}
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
                <dd><GitBranch size={16} aria-hidden="true" />{connected.branch}</dd>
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
          </div>
          <CatalogAutomation {autoSync} {connected} {transferTime} showHistory={() => transferHistoryHeading?.focus()} />
        {:else if status}
          <p class="sync-copy">{$i18n.t('ui:sync.noRemote')}</p>
          <a href="#/github">{$i18n.t('ui:app.github')}</a>
        {/if}

        {#if connected}
          <div class="transfer-menu">
            <h3>{$i18n.t('ui:sync.upload')} · {$i18n.t('ui:sync.download')}</h3>
            {#if !editing}
              <button onclick={editConnection} disabled={busy}>{$i18n.t('ui:sync.changeConnection')}</button>
            {:else}
              {@render connectionForm(false)}
            {/if}
            <p class="sync-copy">{$i18n.t('ui:sync.catalogOnly')}</p>
            <ul class="sync-list sync-transfers">
              {#each transfers as transfer (transfer.command)}
                <li class="sync-row">
                  <div class="sync-transfer">
                    <h3>{$i18n.t(transfer.title)}</h3>
                    <div>
                      <p>{$i18n.t(transfer.direction)}</p>
                    </div>
                    <button onclick={() => plan(transfer.command, {})} disabled={busy}>{$i18n.t(transfer.button)}</button>
                  </div>
                  {@render reviewAt(transfer.command)}
                </li>
              {/each}
            </ul>
          </div>
        {:else if status}
          {@render connectionForm(false)}
        {/if}
      </section>

      <section class="sync-local" class:compact={!showPlacementTools && !status?.unconfiguredWorkspaces.length && !status?.orphanBindings.length} aria-labelledby="sync-local-title">
        <h2 id="sync-local-title" title={$i18n.t('ui:sync.localHint')} tabindex="-1">{$i18n.t('ui:sync.applyStructure')}</h2>
        <DeviceExclusions bind:this={exclusions} {active} disabled={busy} changed={() => {
          placements.clear();
          if (review) clearReview(review.slot);
          selectionReload++;
          void refresh(true, false);
        }} />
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
            <form class="placement-controls" class:recorded-only={!showPlacementTools} role="search" aria-label={$i18n.t('ui:sync.searchPlacements')} onsubmit={placements.search}>
              <div class="placement-search">
                <input type="search" bind:value={placements.input} aria-label={$i18n.t('ui:sync.searchPlacements')}
                  placeholder={$i18n.t('ui:sync.placementSearchPlaceholder')}
                  oninput={event => {
                    placements.query = event.currentTarget.value.trim().toLocaleLowerCase();
                    placements.page = 1;
                  }} />
                <button type="submit">
                  <Search size={17} aria-hidden="true" />
                  {$i18n.t('ui:sync.placementSearchButton')}
                </button>
              </div>
              <div class="placement-filters">
                {#if status.recorded}
                  <label>
                    <input type="checkbox" bind:checked={placements.recorded} onchange={() => placements.page = 1} />
                    {$i18n.t('ui:sync.recordedPlacements', { count: status.recorded })}
                  </label>
                {/if}
                {#if placementWorkspaces.length > 1}
                  <select bind:value={placements.workspace} onchange={() => placements.page = 1} aria-label={$i18n.t('ui:sync.filterWorkspace')}>
                    <option value="">{$i18n.t('ui:sync.allWorkspaces')}</option>
                    {#each placementWorkspaces as ws (ws.id)}
                      <option value={ws.id}>{ws.name}</option>
                    {/each}
                  </select>
                {/if}
                <select bind:value={placements.filter} onchange={() => placements.page = 1} aria-label={$i18n.t('ui:sync.placementType')}>
                  <option value="">{$i18n.t('ui:sync.allPlacementTypes')}</option>
                  {#each Object.entries(placementTypes) as [value, { label }] (value)}
                    <option {value}>{$i18n.t(label)}</option>
                  {/each}
                </select>
                {#if placements.selectable.length}
                  <button type="button" onclick={placements.selectVisible} disabled={busy || placements.loading || placements.ids.length >= placements.limit}>
                    {$i18n.t('ui:sync.selectVisiblePlacements')}
                  </button>
                {/if}
                {#if placements.input || placements.query || placements.filter || placements.workspace}
                  <button type="button" onclick={() => { placements.workspace = ''; placements.clearFilters(); }}>{$i18n.t('ui:sync.clearPlacementFilters')}</button>
                {/if}
              </div>
            </form>
            <div class="placement-summary">
              {#if placements.loading}
                <p class="placement-count" role="status">{$i18n.t('ui:app.checking')}</p>
              {:else if placements.error}
                <p class="error" role="alert">{renderFeedback($i18n, placements.error)}</p>
              {:else if placements.data && showPlacementTools}
                <p class="placement-count" role="status">{placements.pageCount > 1
                ? $i18n.t('ui:sync.placementRange', {
                    start: placements.start + 1, end: placements.start + placements.rows.length, total: placements.total
                  })
                : $i18n.t('ui:sync.placementCount', { shown: placements.total, total: placements.recorded ? status.recorded : status.pending })}
                </p>
              {/if}
              <Pagination page={placements.data?.page.page ?? 1} pageCount={placements.pageCount} label={$i18n.t('ui:sync.placementPages')}
                onpage={page => placements.page = page} disabled={busy || placements.loading} />
            </div>
            {#if placements.rows.length}
              <ul class="sync-list sync-placements">
                {#each placements.rows as item (`${item.workspaceId}:${item.entityId}`)}
                  {@const slot = `place:${item.workspaceId}:${item.entityId}`}
                  {@const isRepository = item.kind === 'repository'}
                  {@const type = placementType(item)}
                  {@const local = placementRoots.get(item.workspaceId)}
                  {@const previewLabel = item.state === 'verified' ? null : placementTypes[type].preview}
                  <li class="sync-row" id={`sync-placement-${item.workspaceId}-${item.entityId}`} tabindex="-1">
                    <div class="sync-placement">
                      {#if batchPlacementType(item)}
                        <input type="checkbox" class="placement-checkbox" checked={placements.ids.includes(item.entityId)}
                          aria-label={$i18n.t(isRepository ? 'ui:sync.selectPendingRepository' : 'ui:sync.selectPendingFolder', { path: item.desiredPath })}
                          title={placements.batchWorkspace && placements.batchWorkspace !== item.workspaceId ? $i18n.t('ui:sync.batchOneWorkspace') : undefined}
                          disabled={busy || placements.loading || (!!placements.batchWorkspace && placements.batchWorkspace !== item.workspaceId) ||
                            (placements.ids.length >= placements.limit && !placements.ids.includes(item.entityId))}
                          onchange={event => placements.select(item, event.currentTarget.checked)} />
                      {:else}
                        <span class="sync-icon">
                          {#if isRepository}<GitBranch size={21} strokeWidth={1.7} aria-hidden="true" />
                          {:else}<Folder size={21} strokeWidth={1.7} aria-hidden="true" />{/if}
                        </span>
                      {/if}
                    <div class="placement-target">
                      <strong>{item.desiredPath}</strong>
                      <p>
                        {$i18n.t(isRepository ? 'ui:sync.repositoryKind' : 'ui:sync.folderKind')}
                        {#if local} · {local.name}{/if}
                        {#if local?.root} · <span class="root-path">{local.root}</span>{/if}
                      </p>
                      {#if isRepository && item.state === 'pending'}
                        {#if item.action === 'repo.place'}
                          <p>{$i18n.t('ui:devicePolicy.bound')}</p>
                        {:else}
                          <button disabled={busy || placements.loading} onclick={() => exclusions?.change(item.workspaceId, item.entityId, true)}>
                            {$i18n.t('ui:devicePolicy.exclude')}
                          </button>
                        {/if}
                      {/if}
                      {#if type === 'local-binding'}
                        <p>{$i18n.t('ui:sync.localOnly')}</p>
                      {/if}
                      {#if item.state === 'verified'}<p>{$i18n.t('ui:sync.placementVerified')}</p>
                      {:else if item.state === 'needs-verification'}<p>{$i18n.t('ui:sync.placementNeedsVerification')}</p>{/if}
                    </div>
                    <span class="placement-kind">{$i18n.t(placementTypes[type].label)}</span>
                    {#if previewLabel}
                      <button onclick={() => planPlacement(item, slot)} disabled={busy || placements.loading}>
                        {$i18n.t(previewLabel)}
                      </button>
                    {/if}
                  </div>
                  {@render reviewAt(slot)}
                </li>
              {/each}
            </ul>
            {#if placements.pageCount > 1}
              <div class="placement-summary">
                <Pagination page={placements.data?.page.page ?? 1} pageCount={placements.pageCount} label={$i18n.t('ui:sync.placementPages')}
                  onpage={page => placements.page = page} disabled={busy || placements.loading} />
              </div>
            {/if}
            {:else if placements.data && showPlacementTools}
              <p class="sync-empty">{$i18n.t('ui:sync.noPlacementMatches')}</p>
            {/if}
            {#if placements.items.length}
              <div class="placement-batch">
                <p role="status">{$i18n.t('ui:sync.placementBatchSize', { folders: placements.categories.length, repositories: placements.clones.length })}</p>
                <div class="sync-actions">
                  {#if placements.categories.length}
                    <button type="button" class="primary-button" onclick={() => planBatch('category.place')} disabled={busy}>
                      {$i18n.t('ui:sync.previewFolderBatch')}
                    </button>
                  {/if}
                  {#if placements.clones.length}
                    <button type="button" class:primary-button={!placements.categories.length} onclick={() => planBatch('repo.clone')} disabled={busy}>
                      {$i18n.t('ui:sync.previewCloneBatch')}
                    </button>
                  {/if}
                  <button type="button" onclick={() => placements.clear()} disabled={busy}>
                    {$i18n.t('ui:sync.clearPlacementSelection')}
                  </button>
                </div>
              </div>
              {@render reviewAt(placementBatchSlot)}
            {/if}
            {#if !placements.recorded && placements.rows.length && status.pending > 1 && status.pendingCategories}
              <p class="sync-copy sync-placement-hint" title={$i18n.t('ui:sync.separateReview')}>{$i18n.t('ui:sync.placementHint')}</p>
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

    {#if connected && autoSync && autoSync.state !== 'disabled'}
      <CatalogCheckHistory activity={autoSync} />
    {/if}
    {#if restoreWorkspace}
      <details bind:open={restoreOpen}>
        <summary>{$i18n.t('ui:restore.project')}</summary>
        {#if restoreOpen}{@render restorePicker()}{/if}
      </details>
    {/if}
    {@render migrationRehearsal()}
    <WorkspaceTransfer workspaces={listing?.workspaces ?? []} bind:rehearsalImport onrestoreBundle={openBundleRestore} catalogMappings={!!connected?.remoteRevision} />
    <RestoreProfiles workspaces={listing?.workspaces ?? []} />
    <CatalogTransferHistory {history} {busy} {commandTitle} {operate} {transferTime} bind:transferHistoryHeading />
  {/if}
</section>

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
  .sync-page .sync-toolbar details, .sync-page .transfer-menu { border: 0; padding: 0; margin: 0; }
  .sync-page .sync-toolbar { margin-block-end: .75rem; align-items: center; }
  .sync-toolbar > button { margin-inline-end: auto; }
  .sync-page .transfer-menu { font-size: var(--text-secondary); }
  .sync-page .transfer-menu { padding-block: 1rem; border-top: 1px solid var(--line); }
  .sync-local .sync-placement-hint { font-size: var(--text-secondary); margin-bottom: 0; }
  .sync-page button { min-height: 2.625rem; font-size: var(--text-body); }
  .sync-toolbar { display: flex; gap: .8rem; align-items: baseline; flex-wrap: wrap; justify-content: flex-end; margin-block-end: 1.125rem; }
  .sync-columns {
    --column-gap: .5rem;
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: var(--column-gap);
  }
  .sync-local { padding-block: 1rem; }
  .sync-connection dt { font-size: var(--text-small); margin-bottom: .25rem; color: var(--text-muted); }
  .transfer-menu > h3 { display: inline-block; margin-inline-end: 1rem; }

  .sync-local.compact { padding-block: .875rem; }
  .sync-local .placement-controls { margin-top: 1rem; }
  .placement-target .root-path { font-size: var(--text-small); overflow-wrap: anywhere; }
  .sync-local.compact h2 { font-size: 1.125rem; }
  .sync-local h2 { font-size: clamp(1.25rem, 2vw, 1.75rem); letter-spacing: -.025em; }
  .sync-placements .sync-row { padding: .875rem .75rem; border-bottom: 1px solid var(--line); }
  .sync-placements .sync-row:has(.placement-checkbox:checked) { background: var(--accent-soft); box-shadow: inset 3px 0 var(--accent-edge); }
  .sync-placements .sync-placement strong { font-size: 1rem; }
  .sync-placement button { background: transparent; }
  .placement-batch { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: .75rem; }
  .placement-batch .sync-actions { margin: 0; }
  h2 { font-size: 1.375rem; }
  h4, h5 { margin: 0; font-size: 1rem; font-weight: 650; overflow-wrap: anywhere; }
  .sync-copy { margin: 0.625rem 0 1.25rem; color: var(--text-muted); }

  .sync-notice { margin-block: 0 1rem; }
  .sync-notice p { margin-block-end: 0; color: var(--text-muted); }
  .sync-connection { padding: .625rem 1rem; border: 1px solid var(--line); border-radius: .5rem; background: var(--surface); }
  .sync-connection dl { display: flex; flex-wrap: wrap; gap: .75rem 1.5rem; align-items: center; margin: 0; }
  .sync-connection dl div { min-width: 0; }
  .sync-connection dl div:last-child { margin-inline-start: auto; }
  .sync-connection dl div:nth-child(2) dd { display: flex; gap: .375rem; align-items: center; }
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
  .sync-placement p + p { margin-block-start: 0.1875rem; }
  .sync-placement { align-items: center; }
  .placement-kind { color: var(--text-muted); overflow-wrap: anywhere; }
  .placement-target strong { font-family: monospace; }
  .sync-placements .sync-placement { grid-template-columns: 2.625rem minmax(0, 1fr) minmax(7rem, 20%) minmax(10rem, 24%); }
  .sync-placements .sync-placement button { min-inline-size: 0; justify-self: end; }
  @media (max-width: 48rem) {
    .sync-placements .sync-placement { grid-template-columns: auto minmax(0, 1fr); }
    .sync-placements .sync-placement button, .placement-kind { grid-column: 2; justify-self: start; }
  }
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
  .sync-placements .sync-row:first-child { border-block-start: 1px solid var(--line); }
  .placement-controls { display: grid; gap: 0.625rem; }
  @media (min-width: 64rem) {
    .placement-controls { grid-template-columns: minmax(15rem, 1fr) minmax(0, 2fr); align-items: center; }
    .placement-filters { justify-content: flex-end; align-items: center; }
  }
  .placement-controls.recorded-only { display: block; }
  .recorded-only .placement-filters { justify-content: flex-start; }
  .recorded-only .placement-search, .recorded-only .placement-filters select { display: none; }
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
  .sync-group { border-block-start: 1px solid var(--line); padding-block-start: 1.25rem; }
  .sync-connection-form { margin-block-start: 1.25rem; display: grid; gap: 0.875rem; }
  .sync-fields { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 0.75rem; }
  .form-field { display: grid; gap: 0.375rem; }
  .form-field span { font-weight: 650; }
  .sync-actions { display: flex; flex-wrap: wrap; gap: 0.5rem; margin-block-start: 0.75rem; }
  .sync-connection-form .sync-actions { margin-block-start: 0; }
  .sync-connection-form + .sync-preview, .sync-connection-form ~ .sync-transfers { margin-block-start: 1.25rem; }
  .sync-choice { display: flex; align-items: flex-start; gap: 0.5rem; }
  .sync-choice input { margin-block-start: 0.375rem; }
  .sync-row .sync-choice { margin-block-start: 0.625rem; }
  .sync-preview { padding: 1rem; margin-block-start: 0.875rem; }
  .sync-preview h5 { margin-block-start: 0.875rem; }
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


  @media (max-width: 75rem) and (min-width: 62.5625rem) {
    .sync-transfer { grid-template-columns: auto minmax(0, 1fr); align-items: baseline; }
    .sync-transfer button { grid-column: 2; justify-self: start; }
  }
  @media (max-width: 62.5rem) {
    .sync-columns { grid-template-columns: minmax(0, 1fr); gap: 1.5rem; }
    .sync-local { border-inline-start: 0; border-block-start: 1px solid var(--line); padding: 1.25rem 0 0; }
  }
  @media (max-width: 35rem) {
    .sync-transfer, .sync-placement { grid-template-columns: auto minmax(0, 1fr); gap: 0.5rem 0.75rem; }
    :is(.sync-transfer, .sync-placement) button { grid-column: 2; justify-self: start; }
    .sync-connection dl div:last-child { margin-inline-start: 0; flex-basis: 100%; }
    .sync-toolbar { justify-content: flex-start; gap: .5rem 1rem; }
    .sync-toolbar > button { margin-inline-end: 0; }
    .sync-transfers .sync-transfer { grid-template-columns: minmax(5.25rem,auto) minmax(0,1fr); }
  }
</style>
