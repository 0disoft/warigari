<script lang="ts">
  import { onMount, untrack } from 'svelte';
  import { command } from './api';
  import { latestRead, watchChanges } from './changes';
  import { i18n } from './i18n';
  import { feedback, label, renderFeedback, type Feedback } from './ui-text';

  interface Account { login: string; active: boolean; state: string; storage: string }
  interface Profile { accounts: Account[]; selected: string | null; accountChanged: boolean }
  interface Repository { nameWithOwner: string; viewerPermission: string }
  interface RepositoryListing { repositories: Repository[]; mayHaveMore: boolean }
  interface CreatePreview { owner: string; name: string; account: string }
  type Action = 'inspect' | 'switch' | 'list' | 'preview' | 'create';

  let { active, accountsOnly = false, onready }: {
    active: boolean;
    accountsOnly?: boolean;
    onready?: (ready: boolean) => void;
  } = $props();
  const accountHeadingId = $derived(accountsOnly ? 'restore-accounts-title' : 'github-accounts-title');
  const loginHeadingId = $derived(accountsOnly ? 'restore-login-title' : 'github-login-title');
  let profile = $state<Profile | null>(null);
  let pending = $state<Action | null>(null);
  let accountError = $state<Feedback>('');
  let repositoryError = $state<Feedback>('');
  let repositoryMessage = $state<Feedback>('');
  let owner = $state('');
  let name = $state('');
  let repositoryListing = $state<RepositoryListing | null>(null);
  let preview = $state<CreatePreview | null>(null);
  const hasAuthenticatedAccount = $derived(profile?.accounts.some(account => account.state === 'authenticated') ?? false);
  const canManageRepositories = $derived(hasActiveSelection(profile));

  function hasActiveSelection(value: Profile | null) {
    return value !== null && !value.accountChanged && value.accounts.some(account =>
      account.login === value.selected && account.active && account.state === 'authenticated'
    );
  }

  function clearRepositoryResults() {
    repositoryListing = null;
    preview = null;
  }

  const profileRead = latestRead(() => command<Profile>('auth.status'), next => {
    if (next.selected !== profile?.selected || !hasActiveSelection(next)) {
      clearRepositoryResults();
    }
    profile = next;
  });

  async function readProfile() {
    try {
      await profileRead.refresh();
    } catch (cause) {
      profile = null;
      clearRepositoryResults();
      throw cause;
    }
  }

  async function perform(action: Action, task: () => Promise<void>) {
    if (pending) return;
    pending = action;
    const accountAction = action === 'inspect' || action === 'switch';
    if (accountAction) accountError = '';
    else { repositoryError = ''; repositoryMessage = ''; }
    try { await task(); }
    catch (cause) {
      const failure = feedback('ui:gitHub.setupError', cause);
      if (accountAction) accountError = failure;
      else repositoryError = failure;
    } finally { pending = null; }
  }

  function switchAccount(account: string) {
    return perform('switch', async () => {
      profileRead.invalidate();
      clearRepositoryResults();
      repositoryError = '';
      repositoryMessage = '';
      await command('auth.select', { account });
      await readProfile();
    });
  }

  function listRepositories(event: SubmitEvent) {
    event.preventDefault();
    if (!canManageRepositories) return;
    void perform('list', async () => {
      repositoryListing = null;
      repositoryListing = await command<RepositoryListing>('github.list', owner ? { owner } : {});
    });
  }

  function previewCreation(event: SubmitEvent) {
    event.preventDefault();
    if (!canManageRepositories || !owner || !name) return;
    void perform('preview', async () => {
      preview = null;
      preview = await command<CreatePreview>('github.create', { owner, name }, undefined, 'plan');
    });
  }

  function createRepository() {
    if (!preview || !canManageRepositories || preview.account !== profile?.selected) return;
    const { owner: repositoryOwner, name: repositoryName } = preview;
    return perform('create', async () => {
      preview = null;
      await command('github.create', { owner: repositoryOwner, name: repositoryName });
      repositoryMessage = feedback('ui:gitHub.created');
    });
  }

  $effect(() => { onready?.(canManageRepositories); });
  $effect(() => {
    if (active) untrack(() => void perform('inspect', readProfile));
  });
  onMount(() => watchChanges(() => {
    if (active) return readProfile().catch(cause => {
      if (!pending) accountError = feedback('ui:gitHub.setupError', cause);
    });
  }, () => pending !== null, undefined, ['profile']));
</script>

{#snippet loginInstructions()}
  <section class="github-login" aria-labelledby={loginHeadingId}>
    <h2 id={loginHeadingId}>{$i18n.t('ui:gitHub.signInHeading')}</h2>
    <p>{$i18n.t('ui:gitHub.signInHint')}</p>
    <code>gh auth login --hostname github.com --web</code>
  </section>
{/snippet}

<div class:workspace-section={!accountsOnly}>
  <div class="github-columns" class:accounts-only={accountsOnly}>
    <section aria-labelledby={accountHeadingId}>
      <div class="section-heading github-heading">
        <h2 id={accountHeadingId}>{$i18n.t('ui:gitHub.heading')}</h2>
        <button onclick={() => perform('inspect', readProfile)} disabled={pending !== null}>
          {pending === 'inspect' ? $i18n.t('ui:app.checking') : $i18n.t('ui:gitHub.inspect')}
        </button>
      </div>
      {#if !hasAuthenticatedAccount}
        {@render loginInstructions()}
      {:else}
        <p class="section-copy">{$i18n.t('ui:gitHub.accountsHint')}</p>
      {/if}
      {#if accountError}<p class="error" role="alert">{renderFeedback($i18n, accountError)}</p>{/if}
      {#if profile?.accountChanged}<p class="error" role="status">{$i18n.t('ui:gitHub.accountChanged')}</p>{/if}
      {#if profile?.selected && !profile.accounts.some(account => account.login === profile?.selected)}
        <p class="error">{$i18n.t('ui:gitHub.selectedUnavailable', { login: profile.selected })}</p>
      {/if}
      {#if profile?.accounts.length}
        <ul class="github-account-list">
          {#each profile.accounts as item (item.login)}
            {@const selected = item.login === profile.selected}
            <li>
              <div class="github-account-name">
                <strong>{item.login}</strong>
                <p class:invalid={item.state !== 'authenticated'}>
                  {label($i18n.t, item.state)}{#if item.active} · {$i18n.t('ui:gitHub.active')}{/if} · {label($i18n.t, item.storage)}
                </p>
              </div>
              <div class="github-account-actions">
                {#if selected}<span class="github-selected">{$i18n.t('ui:gitHub.selected')}</span>{/if}
                {#if item.state === 'authenticated' && (!selected || !item.active)}
                  <button onclick={() => switchAccount(item.login)} disabled={pending !== null}
                    aria-label={$i18n.t(accountsOnly && item.active ? 'ui:restore.continueAs' : 'ui:gitHub.useAccount', { login: item.login })}>
                    {accountsOnly && item.active
                      ? $i18n.t('ui:restore.continueAs', { login: item.login })
                      : $i18n.t('ui:gitHub.select')}
                  </button>
                {/if}
              </div>
            </li>
          {/each}
        </ul>
      {/if}
      {#if hasAuthenticatedAccount && (!accountsOnly || profile?.accounts.some(item => item.state === 'authenticated' && !item.active))}
        <p class="section-copy">{$i18n.t('ui:gitHub.switchHint')}</p>
      {/if}
    </section>

    {#if !accountsOnly}
      <section class="github-repositories" aria-labelledby="github-repositories-title">
        <div class="section-heading github-heading">
          <h2 id="github-repositories-title">{$i18n.t('ui:gitHub.privateRepos')}</h2>
        </div>
        <p class="section-copy">{$i18n.t('ui:gitHub.repositoriesHint')}</p>
        {#if !canManageRepositories}<p class="section-copy">{$i18n.t('ui:gitHub.selectFirst')}</p>{/if}
        <form class="github-form" onsubmit={listRepositories}>
          <div class="form-field">
            <label for="github-owner">{$i18n.t('ui:gitHub.owner')}</label>
            <input id="github-owner" aria-describedby="github-owner-hint" bind:value={owner} oninput={clearRepositoryResults} disabled={pending !== null} maxlength="39" spellcheck="false" />
            <p id="github-owner-hint" class="directory-note">{$i18n.t('ui:gitHub.ownerHint')}</p>
          </div>
          <button class="primary-button" type="submit" disabled={pending !== null || !canManageRepositories}>
            {pending === 'list' ? $i18n.t('ui:app.checking') : $i18n.t('ui:gitHub.listPrivate')}
          </button>
        </form>
        <form class="github-form github-create" onsubmit={previewCreation}>
          <div class="form-field">
            <label for="github-name">{$i18n.t('ui:gitHub.newRepoName')}</label>
            <input id="github-name" bind:value={name} oninput={() => preview = null} disabled={pending !== null} maxlength="100" spellcheck="false" />
          </div>
          <button type="submit" disabled={pending !== null || !canManageRepositories || !owner || !name}>
            {pending === 'preview' ? $i18n.t('ui:app.checking') : $i18n.t('ui:gitHub.previewCreate')}
          </button>
        </form>
        {#if preview && canManageRepositories && preview.account === profile?.selected}
          <div class="plan-preview">
            <p>{$i18n.t('ui:gitHub.confirmCreate', { owner: preview.owner, name: preview.name })}</p>
            <button onclick={createRepository} disabled={pending !== null}>{$i18n.t('ui:gitHub.create')}</button>
          </div>
        {/if}
        {#if repositoryError}<p class="error" role="alert">{renderFeedback($i18n, repositoryError)}</p>{/if}
        {#if repositoryMessage}
          <p class="success-message" role="status">
            {renderFeedback($i18n, repositoryMessage)}
            <a href="#/catalog-sync">{$i18n.t('ui:gitHub.goToSync')}</a>
          </p>
        {/if}
        {#if repositoryListing}
          {@const repositories = repositoryListing.repositories}
          <section class="github-results" aria-labelledby="github-results-title">
            <h3 id="github-results-title">{$i18n.t('ui:gitHub.results')}</h3>
            {#if repositories.length}
              <p class="directory-note" role="status">{$i18n.t('ui:gitHub.resultCount', { count: repositories.length })}</p>
              <ul class="github-repository-list">
                {#each repositories as repository (repository.nameWithOwner)}
                  <li>
                    <a href={'https://github.com/' + repository.nameWithOwner.split('/').map(encodeURIComponent).join('/')}
                      target="_blank" rel="noopener noreferrer">{$i18n.t('ui:gitHub.repository', { nameWithOwner: repository.nameWithOwner, viewerPermission: label($i18n.t, repository.viewerPermission) })}</a>
                  </li>
                {/each}
              </ul>
              {#if repositoryListing.mayHaveMore}<p class="directory-note">{$i18n.t('ui:gitHub.listLimit')}</p>{/if}
            {:else}
              <p class="section-copy" role="status">{$i18n.t('ui:gitHub.noRepositories')}</p>
            {/if}
          </section>
        {/if}
      </section>
    {/if}
  </div>
  {#if hasAuthenticatedAccount && !accountsOnly}
    <div class="github-login-footer">{@render loginInstructions()}</div>
  {/if}
</div>

<style>
  .github-columns {
    --column-gap: clamp(1.25rem, 2.65vw, 2.25rem);
    display: grid;
    grid-template-columns: minmax(0, 45fr) minmax(0, 55fr);
    gap: var(--column-gap);
    padding-block-start: 1rem;
  }
  .github-columns.accounts-only { grid-template-columns: minmax(0, 1fr); padding-block-start: 0; }
  .github-heading { min-height: 2.75rem; }
  h2 { font-size: 1.375rem; }
  .github-columns .section-copy, .github-login p { font-size: 1rem; }
  .github-heading + .section-copy { max-inline-size: 29.5rem; margin-block: 1rem 1.75rem; }
  .github-repositories { border-inline-start: 1px solid var(--line); padding-inline-start: var(--column-gap); }
  .github-account-list, .github-repository-list { list-style: none; margin: 1.25rem 0 0; padding: 0; }
  .github-account-list li {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 0.75rem 1rem;
    border-block-start: 1px solid var(--line);
    padding-block: 1.3125rem;
  }
  .github-account-list li:last-child { border-block-end: 1px solid var(--line); }
  .github-account-name { min-width: 0; overflow-wrap: anywhere; }
  .github-account-name strong { font-size: 1.0625rem; }
  .github-account-name p { margin: 0.25rem 0 0; color: var(--text-muted); font-size: 1rem; }
  .github-account-name .invalid { color: var(--warning); }
  .github-account-actions { display: flex; align-items: center; flex-wrap: wrap; gap: 0.5rem; }
  .github-selected { border-radius: 0.375rem; padding: 0.25rem 0.625rem; color: var(--warning); background: var(--accent-soft); font-weight: 650; }
  .github-form { display: grid; gap: 1rem; font-size: 1rem; }
  .github-form .directory-note { margin: 0; font-size: var(--text-secondary); }
  .github-form button { justify-self: start; min-height: 2.75rem; padding-inline: 1rem; }
  .github-create { margin-block-start: 1.25rem; padding-block-start: 1.25rem; border-block-start: 1px solid var(--line); }
  .github-results { margin-block-start: 1.25rem; padding-block-start: 1.25rem; border-block-start: 1px solid var(--line); }
  .github-repository-list li { padding-block: 0.625rem; border-block-start: 1px solid var(--line); overflow-wrap: anywhere; }
  .github-login { margin-block-start: 1rem; }
  .github-login p { margin: 0.625rem 0 0.875rem; color: var(--text-muted); }
  .github-login code { display: block; padding: 0.625rem 0.75rem; font-size: var(--text-body); overflow-wrap: anywhere; }
  .github-login-footer { margin-block-start: 3rem; padding-block-start: 1.75rem; border-block-start: 1px solid var(--line); }
  .github-login-footer .github-login { margin-block-start: 0; }

  @media (max-width: 62.5rem) {
    .github-columns { grid-template-columns: minmax(0, 1fr); gap: 1.25rem; }
    .github-repositories { border-inline-start: 0; border-block-start: 1px solid var(--line); padding: 1rem 0 0; }
    .github-login-footer { margin-block-start: 1.25rem; padding-block-start: 1rem; }
  }
</style>
