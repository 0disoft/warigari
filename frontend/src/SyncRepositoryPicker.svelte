<script lang="ts">
  import { onDestroy } from 'svelte';
  import { command } from './api';
  import { i18n } from './i18n';
  import { feedback, renderFeedback, type Feedback } from './ui-text';

  interface RepositoryListing {
    repositories: { nameWithOwner: string }[];
    mayHaveMore: boolean;
  }
  interface BranchListing { branches: string[]; mayHaveMore: boolean }

  let { owner, repository, disabled, onrepository }: {
    owner: string;
    repository: string;
    disabled: boolean;
    onrepository: (owner: string, repository: string) => void;
  } = $props();

  let repositoryListing = $state<RepositoryListing | null>(null);
  let branchListing = $state<(BranchListing & { forRepository: string }) | null>(null);
  let query = $state('');
  let repositoryError = $state<Feedback>('');
  let branchError = $state<{ forRepository: string; message: Feedback } | null>(null);
  let repositoriesRequest = $state<AbortController | null>(null);
  let branchesRequest = $state<AbortController | null>(null);

  const fullName = $derived(owner + '/' + repository);
  const selectable = $derived(repositoryListing?.repositories.filter(item =>
    item.nameWithOwner.toLocaleLowerCase().includes(query.trim().toLocaleLowerCase())
  ) ?? []);
  const currentBranches = $derived(branchListing?.forRepository === fullName ? branchListing : null);

  async function loadRepositories() {
    const controller = new AbortController();
    repositoriesRequest = controller;
    repositoryError = '';
    try {
      repositoryListing = await command<RepositoryListing>('github.list', { accessible: true },
        undefined, 'execute', controller.signal);
    } catch (cause) {
      if (!controller.signal.aborted) repositoryError = feedback('ui:sync.repositoryLookupError', cause);
    } finally {
      repositoriesRequest = null;
    }
  }

  async function loadBranches(nextOwner: string, nextRepository: string) {
    branchesRequest?.abort();
    const controller = new AbortController();
    const forRepository = nextOwner + '/' + nextRepository;
    branchesRequest = controller;
    branchError = null;
    try {
      const result = await command<BranchListing>('github.branches', { owner: nextOwner, name: nextRepository },
        undefined, 'execute', controller.signal);
      if (!controller.signal.aborted) branchListing = { ...result, forRepository };
    } catch (cause) {
      if (!controller.signal.aborted) branchError = { forRepository, message: feedback('ui:sync.branchLookupError', cause) };
    } finally {
      if (branchesRequest === controller) branchesRequest = null;
    }
  }

  function pick(name: string) {
    const [nextOwner, nextRepository] = name.split('/');
    onrepository(nextOwner, nextRepository);
    void loadBranches(nextOwner, nextRepository);
  }

  onDestroy(() => {
    repositoriesRequest?.abort();
    branchesRequest?.abort();
  });
</script>

<div class="github-picker">
  <div class="sync-actions">
    <button type="button" onclick={loadRepositories} disabled={disabled || !!repositoriesRequest}>
      {$i18n.t(repositoriesRequest ? 'ui:app.checking' : 'ui:sync.findRepositories')}
    </button>
    <button type="button" onclick={() => loadBranches(owner, repository)}
      disabled={disabled || !owner || !repository || !!branchesRequest}>
      {$i18n.t(branchesRequest ? 'ui:app.checking' : 'ui:sync.findBranches')}
    </button>
  </div>
  {#if repositoryError}<p class="error" role="alert">{renderFeedback($i18n, repositoryError)}</p>{/if}
  {#if repositoryListing}
    <label class="form-field">
      <span>{$i18n.t('ui:sync.searchPrivateRepositories')}</span>
      <input type="search" bind:value={query} {disabled} />
    </label>
    {#if selectable.length}
      <label class="form-field">
        <span>{$i18n.t('ui:sync.pickRepository')}</span>
        <select value={fullName} {disabled} onchange={event => {
          if (event.currentTarget.value) pick(event.currentTarget.value);
        }}>
          <option value="">{$i18n.t('ui:sync.choose')}</option>
          {#each selectable as candidate (candidate.nameWithOwner)}
            <option value={candidate.nameWithOwner}>{candidate.nameWithOwner}</option>
          {/each}
        </select>
      </label>
    {:else}
      <p role="status">{$i18n.t('ui:gitHub.noRepositories')}</p>
    {/if}
    {#if repositoryListing.mayHaveMore}<p class="directory-note">{$i18n.t('ui:sync.repositoryLookupLimit')}</p>{/if}
  {/if}
  {#if branchError?.forRepository === fullName}
    <p class="error" role="alert">{renderFeedback($i18n, branchError.message)}</p>
  {/if}
  {#if currentBranches}
    {#if currentBranches.branches.length}
      <p class="directory-note" role="status">{$i18n.t('ui:sync.pickBranch')}</p>
      <datalist id="catalog-branch-options">
        {#each currentBranches.branches as name (name)}<option value={name}></option>{/each}
      </datalist>
    {:else}
      <p role="status">{$i18n.t('ui:sync.noBranches')}</p>
    {/if}
    {#if currentBranches.mayHaveMore}<p class="directory-note">{$i18n.t('ui:sync.branchLookupLimit')}</p>{/if}
  {/if}
</div>

<style>
  .github-picker { display: grid; gap: 0.75rem; }
  .sync-actions { display: flex; flex-wrap: wrap; gap: 0.5rem; }
  .github-picker p { margin: 0; }
</style>
