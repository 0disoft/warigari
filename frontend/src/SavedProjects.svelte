<script lang="ts">
  import type { Snippet } from 'svelte';
  import type { createSavedProjects } from './saved-projects.svelte';
  import type { RestoreProject, RestoreInventoryPage } from './api';
  import { i18n } from './i18n';
  import { renderFeedback } from './ui-text';
  import EnvironmentPanel from './EnvironmentPanel.svelte';
  import WorkspaceReadiness from './WorkspaceReadiness.svelte';
  import SavedRestoreReview from './SavedRestoreReview.svelte';
  import RestoreProgressPanel from './RestoreProgress.svelte';
  import RestoreInventory, { type RestoreState } from './RestoreInventory.svelte';

  let { model, workspaceId, busy, restoreInventory, restoreProjects, restoreProjectId,
    restoreState, selectRestoreProject, onplan, children }: {
    model: ReturnType<typeof createSavedProjects>;
    workspaceId: string;
    busy: boolean;
    restoreInventory: RestoreInventoryPage;
    restoreProjects: RestoreProject[];
    restoreProjectId: string;
    restoreState: (item: RestoreProject) => RestoreState;
    selectRestoreProject: (id: string) => void;
    onplan: (name: string, args: Record<string, unknown>) => void;
    children: Snippet;
  } = $props();
  const { savedSelection, savedReview, savedPreferredOnly, savedReviewError, restoreProgress, restoreProgressError,
    selectedRestoreIDs, savedOnly, restoreSelectionError, restoreSelectionSaved, selectionChanged, canSaveSelection,
    restoreSearch } = $derived(model.controls);
  const { previewSavedProjects, pickRestoreProject, reloadSelection, saveSelectedProjects } = $derived(model);
</script>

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
    <label><input type="checkbox" checked={savedOnly} onchange={event => model.setFilter(event.currentTarget.checked)} /> {$i18n.t('ui:restoreSelection.only')}</label>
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
      onbind={(repositoryId, candidate) => onplan('repo.bind', {
        repositoryId, relativePath: candidate.relativePath, expectedDirectoryIdentity: candidate.directoryIdentity,
      })}
      onclone={repositoryIds => onplan('repo.clone', { repositoryIds })} />
    {@render children()}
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
    onsearch={model.search} onpage={model.page}
    selected={restoreProjectId} disabled={busy} onselect={selectRestoreProject}
    picks={selectedRestoreIDs} allowMore={selectedRestoreIDs.length < (savedSelection?.limit ?? 0)}
    onpick={savedSelection?.workspaceId === workspaceId ? pickRestoreProject : undefined} />
{/key}

<style>
  .sync-actions { display: flex; flex-wrap: wrap; align-items: center; gap: .5rem; margin-block-start: .75rem; }
</style>
