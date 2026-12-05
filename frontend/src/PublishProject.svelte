<script lang="ts">
  import { commandOutcome, requestWorkspaceFolder, reviewPublication, type Workspace } from './api';
  import { i18n } from './i18n';

  interface Publication {
    path: string;
    owner: string;
    name: string;
    files: { path: string; size: number }[] | null;
    selected: string[] | null;
    stage: '' | 'initialize' | 'commit' | 'create' | 'push' | 'register' | 'done';
    commit: string;
    review: string;
    reviewCounts?: { candidates: number; excluded: number };
  }

  let { workspace }: { workspace: Workspace } = $props();
  let relative = $state('');
  let owner = $state('');
  let name = $state('');
  let preview = $state<Publication | null>(null);
  let selected = $state<string[]>([]);
  let busy = $state(false);
  let error = $state('');

  async function choose() {
    busy = true;
    error = '';
    try {
      const result = await requestWorkspaceFolder<{ path: string }>({ action: 'choose', path: workspace.root });
      if (!result.path) return;
      const root = workspace.root.replace(/\\/g, '/').replace(/\/+$/, '') + '/';
      const folder = result.path.replace(/\\/g, '/');
      const windows = /^[a-z]:\//i.test(root) || root.startsWith('//');
      const prefix = windows ? root.toLowerCase() : root;
      if (!(windows ? folder.toLowerCase() : folder).startsWith(prefix) || folder.length <= root.length) {
        error = $i18n.t('ui:publish.insideWorkspace');
        return;
      }
      relative = folder.slice(root.length);
      name = relative.split('/').at(-1) ?? '';
      preview = null;
      selected = [];
    } catch (cause) {
      error = cause instanceof Error ? cause.message : $i18n.t('ui:publish.failed');
    } finally {
      busy = false;
    }
  }

  async function review() {
    busy = true;
    error = '';
    preview = null;
    selected = [];
    try {
      const result = await reviewPublication<Publication>(workspace.id, {
        relativePath: relative.trim(), owner: owner.trim(), name: name.trim()
      });
      preview = result;
      selected = result.selected ?? [];
    } catch (cause) {
      error = cause instanceof Error ? cause.message : $i18n.t('ui:publish.failed');
    } finally {
      busy = false;
    }
  }

  async function publish() {
    const plan = preview;
    if (!plan) return;
    busy = true;
    error = '';
    try {
      const result = await commandOutcome<Publication>('repo.publish', {
        relativePath: plan.path, owner: plan.owner, name: plan.name, files: selected, review: plan.review
      }, workspace.id);
      if (result.ok || result.data?.stage) preview = result.data;
      if (!result.ok) error = result.errors[0]?.message ?? $i18n.t('ui:publish.failed');
    } catch (cause) {
      error = cause instanceof Error ? cause.message : $i18n.t('ui:publish.failed');
    } finally {
      busy = false;
    }
  }

  const stageKeys = {
    initialize: 'ui:publish.stage.initialize',
    commit: 'ui:publish.stage.commit',
    create: 'ui:publish.stage.create',
    push: 'ui:publish.stage.push',
    register: 'ui:publish.stage.register'
  } as const;
</script>

<details class="publication">
  <summary>{$i18n.t('ui:publish.title')}</summary>
  <form onsubmit={(event) => { event.preventDefault(); void review(); }}>
    <div class="folder">
      <label>
        {$i18n.t('ui:publish.folder')}
        <input required bind:value={relative} disabled={busy} oninput={() => preview = null} />
      </label>
      <button type="button" onclick={choose} disabled={busy}>{$i18n.t('ui:publish.choose')}</button>
    </div>
    <div class="destination">
      <label>
        {$i18n.t('ui:publish.owner')}
        <input bind:value={owner} disabled={busy} oninput={() => preview = null} />
      </label>
      <label>
        {$i18n.t('ui:publish.name')}
        <input required bind:value={name} disabled={busy} oninput={() => preview = null} />
      </label>
    </div>
    <button type="submit" disabled={busy}>{$i18n.t('ui:publish.review')}</button>
  </form>
  {#if error}<p role="alert">{error}</p>{/if}
  {#if busy}<p role="status">{$i18n.t('ui:publish.working')}</p>{/if}
  {#if preview}
    {#if preview.stage === 'done'}
      <p role="status">{$i18n.t('ui:publish.done')} <a href={`https://github.com/${preview.owner}/${preview.name}`} target="_blank" rel="noreferrer">{preview.owner}/{preview.name}</a></p>
    {:else}
      <p>{$i18n.t('ui:publish.privateTarget')} <code>{preview.owner}/{preview.name}</code></p>
      {#if preview.stage}<p>{$i18n.t(stageKeys[preview.stage])}</p>{/if}
      {#if preview.reviewCounts}
        <p>{$i18n.t('ui:publish.reviewCounts', {
          candidates: preview.reviewCounts.candidates, excluded: preview.reviewCounts.excluded
        })}</p>
      {/if}
      <fieldset disabled={busy || !!preview.stage}>
        <legend>{$i18n.t('ui:publish.files')}</legend>
        {#each preview.files ?? [] as file (file.path)}
          <label class="file">
            <input type="checkbox" value={file.path} bind:group={selected} />
            <span>{file.path}</span>
          </label>
        {:else}
          <p>{$i18n.t('ui:publish.noFiles')}</p>
        {/each}
      </fieldset>
      <button type="button" class="primary-button" onclick={publish} disabled={busy || selected.length === 0 || selected.length > 128}>
        {$i18n.t(preview.stage ? 'ui:publish.resume' : 'ui:publish.apply')}
      </button>
    {/if}
  {/if}
</details>

<style>
  .publication { margin-block: 0.75rem; }
  summary { cursor: pointer; width: fit-content; font-weight: 650; }
  form, fieldset { margin-block: 0.75rem; }
  .folder, .destination { display: flex; align-items: end; gap: 0.75rem; flex-wrap: wrap; margin-bottom: 0.75rem; }
  label:not(.file) { display: grid; gap: 0.25rem; }
  fieldset { max-height: 14rem; overflow: auto; }
  .file { display: flex; gap: 0.5rem; margin-block: 0.25rem; overflow-wrap: anywhere; }
</style>
