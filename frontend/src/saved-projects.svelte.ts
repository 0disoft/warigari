import { onDestroy, untrack } from 'svelte';
import { command, readRestoreInventory, readRestoreSelection, saveRestoreSelection, type WorkspaceRestoreOverview,
  type RestoreInventoryPage, type RestoreProgress, type RestoreSelection, type SyncStatus } from './api';
import { feedback, type Feedback } from './ui-text';

export function createSavedProjects(options: {
  workspace: () => string | undefined;
  visible: () => boolean;
  scope: () => string;
  status: () => SyncStatus | null;
  busy: () => boolean;
  setBusy: (value: boolean) => void;
  clear: () => void;
  begin: () => () => boolean;
}) {
  let preview: AbortController | undefined;
  let previousScope = '';
  let restoreInventory = $state<RestoreInventoryPage | null>(null);
  let restoreSearch = $state('');
  let restorePage = $state(1);
  let restoreInventoryError = $state<Feedback>('');
  let savedSelection = $state<RestoreSelection | null>(null);
  let savedReview = $state<WorkspaceRestoreOverview | null>(null);
  let savedPreferredOnly = $state(false);
  let savedReviewError = $state<Feedback>('');
  let restoreProgress = $state<RestoreProgress | null>(null);
  let restoreProgressError = $state<Feedback>('');
  let selectedRestoreIDs = $state<string[]>([]);
  let savedOnly = $state(false);
  let restoreSelectionError = $state<Feedback>('');
  let restoreSelectionSaved = $state(false);
  let verifying = $state(false);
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
  $effect(() => {
    const workspaceId = options.workspace();
    // A sync or placement refresh can change paths even when the query stays the same.
    if (!options.status() || !options.visible() || !workspaceId) return;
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
    const workspaceId = options.workspace();
    const reload = selectionReload;
    if (!options.status() || !options.visible() || !workspaceId) return;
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
      verifying = false;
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
    if (!options.status() || !options.visible() || !selection?.revision) return;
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
    if (!savedSelection || options.busy() || !canSaveSelection) return;
    const current = savedSelection;
    const request = ++selectionRequest;
    pendingSelectionSave = { request, refresh: false };
    options.setBusy(true);
    restoreSelectionError = '';
    try {
      const next = await saveRestoreSelection(current.workspaceId, current.revision, selectedRestoreIDs);
      if (request !== selectionRequest) return;
      savedSelection = next;
      selectedRestoreIDs = next.entries.map(item => item.id);
      restoreSelectionSaved = true;
    } catch (cause) {
      if (request === selectionRequest) restoreSelectionError = feedback('ui:restoreSelection.error', cause);
    } finally {
      if (pendingSelectionSave.refresh) selectionReload++;
      pendingSelectionSave = undefined;
      options.setBusy(false);
    }
  }

  function reloadSelection() {
    clearSavedReview();
    savedSelection = null;
    selectedRestoreIDs = [];
    restoreSelectionSaved = false;
    selectionReload++;
  }

  function clearSavedReview(stale = false) {
    preview?.abort();
    preview = undefined;
    savedReview = null;
    savedPreferredOnly = false;
    savedReviewError = stale ? feedback('ui:restoreBatch.stale') : '';
    options.clear();
  }

  async function previewSavedProjects(preferredOnly = false) {
    if (options.busy() || !savedSelection || selectionChanged || !savedSelection.entries.length) return;
    const { workspaceId, revision } = savedSelection;
    const controller = new AbortController();
    clearSavedReview();
    preview = controller;
    const pending = options.begin();
    try {
      const result = await command<WorkspaceRestoreOverview>('workspace.restore-overview',
        { includeCheckoutHeads: true, selectionRevision: revision, ...(preferredOnly ? { preferredOnly } : {}) }, workspaceId, 'execute', controller.signal);
      if (controller.signal.aborted || !pending()) return;
      if (result.workspaceId !== workspaceId || result.selectionRevision !== revision ||
          result.catalogRevision !== options.status()?.catalogRevision || result.localStateRevision !== options.status()?.localRevision) {
        clearSavedReview(true);
        return;
      }
      savedReview = result;
      savedPreferredOnly = preferredOnly;
    } catch (cause) {
      if (!controller.signal.aborted && pending()) savedReviewError = feedback('ui:restoreBatch.error', cause);
    } finally {
      if (preview === controller) preview = undefined;
    }
  }

  $effect(() => {
    const scope = options.scope();
    if (scope !== previousScope) {
      previousScope = scope;
      untrack(() => clearSavedReview());
    }
  });
  onDestroy(() => preview?.abort());

  return {
    get verifying() { return verifying; },
    get view() { return { restoreInventory, restoreInventoryError }; },
    get selectedRestoreIDs() { return selectedRestoreIDs; },
    get savedSelection() { return savedSelection; },
    get savedReview() { return savedReview; },
    get controls() {
      return { savedSelection, savedReview, savedPreferredOnly, savedReviewError, restoreProgress, restoreProgressError,
        selectedRestoreIDs, savedOnly, restoreSelectionError, restoreSelectionSaved, selectionChanged, canSaveSelection, restoreSearch };
    },
    setFilter(value: boolean) { savedOnly = value; restorePage = 1; },
    search(value: string) { restoreSearch = value; restorePage = 1; },
    page(value: number) { restorePage = value; },
    reload() { verifying = true; selectionReload++; },
    reloadProgress() { progressReload++; },
    clearSavedReview, previewSavedProjects, pickRestoreProject, reloadSelection, saveSelectedProjects
  };
}
