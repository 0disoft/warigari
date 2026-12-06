<script lang="ts">
  import { commandOutcome, requestWorkspaceFolder, reviewPublication, type PublicationMetadata, type Workspace } from './api';
  import { i18n } from './i18n';

  interface Publication {
    path: string;
    owner: string;
    name: string;
    files: { path: string; size: number }[] | null;
    selected: string[] | null;
    stage: '' | 'initialize' | 'commit' | 'create' | 'metadata' | 'push' | 'register' | 'done';
    metadata?: PublicationMetadata;
    commit: string;
    review: string;
    reviewCounts?: { candidates: number; excluded: number };
  }

  let { workspace }: { workspace: Workspace } = $props();
  let relative = $state('');
  let owner = $state('');
  let name = $state('');
  let description = $state('');
  let homepage = $state('');
  let topics = $state('');
  let skipMetadata = $state(false);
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
      const metadata: PublicationMetadata = skipMetadata ? { skipMetadata: true } : {
        description: description.trim(),
        homepage: homepage.trim(),
        topics: topics.split(',').map(topic => topic.trim()).filter(Boolean)
      };
      const result = await reviewPublication<Publication>(workspace.id, {
        relativePath: relative.trim(), owner: owner.trim(), name: name.trim(), ...metadata
      });
      preview = result;
      selected = result.selected ?? [];
      if (result.stage && result.metadata) {
        skipMetadata = !!result.metadata.skipMetadata;
        if (!result.metadata.skipMetadata) {
          description = result.metadata.description;
          homepage = result.metadata.homepage;
          topics = result.metadata.topics.join(', ');
        }
      }
    } catch (cause) {
      error = cause instanceof Error ? cause.message : $i18n.t('ui:publish.failed');
    } finally {
      busy = false;
    }
  }

  async function publish() {
    const plan = preview;
    if (!plan?.metadata) return;
    busy = true;
    error = '';
    try {
      const result = await commandOutcome<Publication>('repo.publish', {
        relativePath: plan.path, owner: plan.owner, name: plan.name, ...plan.metadata, files: selected, review: plan.review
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
    metadata: 'ui:publish.stage.metadata',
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
    <label class="skip-metadata">
      <input type="checkbox" bind:checked={skipMetadata} disabled={busy} onchange={() => preview = null} />
      {$i18n.t('ui:publish.skipMetadata')}
    </label>
    {#if !skipMetadata}
      <div class="metadata-inputs">
        <label>
          {$i18n.t('ui:publish.description')}
          <input required bind:value={description} maxlength="350" disabled={busy} oninput={() => preview = null} />
        </label>
        <label>
          {$i18n.t('ui:publish.homepage')}
          <input type="url" required bind:value={homepage} maxlength="2048" disabled={busy} oninput={() => preview = null} />
        </label>
        <label>
          {$i18n.t('ui:publish.topics')}
          <input required bind:value={topics} maxlength="1040" disabled={busy} oninput={() => preview = null} aria-describedby="publication-topics-help" />
        </label>
        <small id="publication-topics-help">{$i18n.t('ui:publish.topicsHelp')}</small>
      </div>
    {/if}
    <button type="submit" disabled={busy}>{$i18n.t('ui:publish.review')}</button>
  </form>
  {#if error}<p role="alert">{error}</p>{/if}
  {#if busy}<p role="status">{$i18n.t('ui:publish.working')}</p>{/if}
  {#if preview}
    {#if preview.stage === 'done'}
      <p role="status">{$i18n.t('ui:publish.done')} <a href={`https://github.com/${preview.owner}/${preview.name}`} target="_blank" rel="noreferrer">{preview.owner}/{preview.name}</a></p>
    {:else}
      <p>{$i18n.t('ui:publish.privateTarget')} <code>{preview.owner}/{preview.name}</code></p>
      {#if preview.metadata?.skipMetadata}
        <p>{$i18n.t('ui:publish.metadataSkipped')}</p>
      {:else if preview.metadata}
        <dl class="metadata-review">
          <dt>{$i18n.t('ui:publish.description')}</dt>
          <dd>{preview.metadata.description}</dd>
          <dt>{$i18n.t('ui:publish.homepage')}</dt>
          <dd>{preview.metadata.homepage}</dd>
          <dt>{$i18n.t('ui:publish.topics')}</dt>
          <dd>{preview.metadata.topics.join(', ')}</dd>
        </dl>
      {/if}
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
      <button type="button" class="primary-button" onclick={publish} disabled={busy || !preview.metadata || selected.length === 0 || selected.length > 128}>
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
  label:not(.file, .skip-metadata) { display: grid; gap: 0.25rem; }
  .skip-metadata { display: flex; align-items: center; gap: 0.5rem; margin-block: 0.75rem; }
  .metadata-inputs { display: grid; gap: 0.5rem; max-width: 36rem; margin-block: 0.75rem; }
  .metadata-review { display: grid; grid-template-columns: auto 1fr; gap: 0.25rem 1rem; }
  .metadata-review dd { margin: 0; overflow-wrap: anywhere; }
  fieldset { max-height: 14rem; overflow: auto; }
  .file { display: flex; gap: 0.5rem; margin-block: 0.25rem; overflow-wrap: anywhere; }
</style>
