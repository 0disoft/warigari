<script lang="ts">
  import { command } from './api';
  import { i18n } from './i18n';
  import { feedback, renderFeedback, type Feedback } from './ui-text';

  interface Listing {
    page: number;
    hasNext: boolean;
  }

  type Projects = Listing & { projects: { project: string; private: boolean }[] };
  type Branches = Listing & { project: string; branches: { name: string; default: boolean }[] };
  type AccessState = 'readable' | 'authentication-required' | 'connection-failed' | 'tool-missing' | 'unknown' | 'no-remote';

  let { project, onproject, branch, onbranch, transport, disabled }: {
    project: string;
    onproject: (value: string) => void;
    branch: string;
    onbranch: (value: string) => void;
    transport: string;
    disabled: boolean;
  } = $props();

  let account = $state('');
  let projects = $state<Projects | null>(null);
  let branches = $state<Branches | null>(null);
  let search = $state('');
  let projectSearch = $state('');
  let loading = $state(false);
  let checking = $state(false);
  let error = $state<Feedback>('');
  let accessError = $state<Feedback>('');
  let access = $state<{ project: string; transport: string; state: AccessState } | null>(null);

  const currentBranches = $derived(branches?.project === project ? branches : null);
  const currentAccess = $derived(access?.project === project && access.transport === transport ? access : null);

  async function browse(list: 'account' | 'projects' | 'branches', page = 1, query = search.trim()) {
    loading = true;
    error = '';
    try {
      switch (list) {
        case 'account':
          account = '';
          projects = null;
          branches = null;
          account = (await command<{ account: string }>('gitlab.account')).account;
          break;
        case 'projects':
          projects = null;
          projectSearch = query;
          projects = await command<Projects>('gitlab.projects', { account, search: query, page });
          break;
        case 'branches':
          branches = null;
          branches = await command<Branches>('gitlab.branches', { account, project, page });
          break;
      }
    } catch (cause) {
      error = feedback('ui:gitlab.browseError', cause);
    } finally {
      loading = false;
    }
  }

  async function checkAccess() {
    checking = true;
    access = null;
    accessError = '';
    try {
      access = await command<NonNullable<typeof access>>('gitlab.access', { project, transport });
    } catch (cause) {
      accessError = feedback('ui:gitlab.accessError', cause);
    } finally {
      checking = false;
    }
  }
</script>

<label class="form-field">
  <span>{$i18n.t('ui:gitlab.branch')}</span>
  <input value={branch} oninput={event => onbranch(event.currentTarget.value)} {disabled} />
</label>

<details class="gitlab-picker">
  <summary>{$i18n.t('ui:gitlab.browse')}</summary>
  <div class="workspace-actions">
    <button type="button" onclick={() => browse('account')} disabled={disabled || loading}>{$i18n.t('ui:gitlab.checkAccount')}</button>
    {#if account}<p>{$i18n.t('ui:gitlab.account')} <code>{account}</code></p>{/if}
  </div>
  {#if account}
    <div class="workspace-actions">
      <label class="form-field">
        <span>{$i18n.t('ui:gitlab.search')}</span>
        <input bind:value={search} maxlength="128" disabled={disabled || loading} />
      </label>
      <button type="button" onclick={() => browse('projects')} disabled={disabled || loading}>{$i18n.t('ui:gitlab.listProjects')}</button>
      <button type="button" onclick={() => browse('branches')} disabled={disabled || loading || !project}>{$i18n.t('ui:gitlab.listBranches')}</button>
    </div>
  {/if}
  {#if projects}
    <ul aria-label={$i18n.t('ui:gitlab.listProjects')}>
      {#each projects.projects as row (row.project)}
        <li><button type="button" onclick={() => onproject(row.project)} {disabled}>{row.project}</button></li>
      {:else}
        <li>{$i18n.t('ui:gitlab.empty')}</li>
      {/each}
    </ul>
    <div class="workspace-actions">
      <button type="button" onclick={() => browse('projects', projects!.page - 1, projectSearch)} disabled={disabled || loading || projects.page <= 1}>{$i18n.t('ui:pagination.previous')}</button>
      <button type="button" onclick={() => browse('projects', projects!.page + 1, projectSearch)} disabled={disabled || loading || !projects.hasNext}>{$i18n.t('ui:pagination.next')}</button>
    </div>
  {/if}
  {#if currentBranches}
    <ul aria-label={$i18n.t('ui:gitlab.listBranches')}>
      {#each currentBranches.branches as row (row.name)}
        <li><button type="button" onclick={() => onbranch(row.name)} {disabled}>{row.name}</button>
          {#if row.default} · {$i18n.t('ui:pin.defaultRevision')}{/if}
        </li>
      {:else}
        <li>{$i18n.t('ui:gitlab.empty')}</li>
      {/each}
    </ul>
    <div class="workspace-actions">
      <button type="button" onclick={() => browse('branches', currentBranches!.page - 1)} disabled={disabled || loading || currentBranches.page <= 1}>{$i18n.t('ui:pagination.previous')}</button>
      <button type="button" onclick={() => browse('branches', currentBranches!.page + 1)} disabled={disabled || loading || !currentBranches.hasNext}>{$i18n.t('ui:pagination.next')}</button>
    </div>
  {/if}
  {#if error}<p class="error" role="alert">{renderFeedback($i18n, error)}</p>{/if}
</details>

<div class="workspace-actions gitlab-picker">
  <button type="button" onclick={checkAccess} disabled={disabled || checking || !project}>{$i18n.t('ui:gitlab.checkTransport')}</button>
  {#if currentAccess}<p role="status">{$i18n.t(`ui:readiness.remote.${currentAccess.state}`)}</p>{/if}
  {#if accessError}<p class="error" role="alert">{renderFeedback($i18n, accessError)}</p>{/if}
</div>

<style>
  .gitlab-picker { grid-column: 1 / -1; min-width: 0; }
  ul { display: flex; flex-wrap: wrap; gap: .5rem; padding: 0; list-style: none; }
  li { max-width: 100%; overflow-wrap: anywhere; }
</style>
