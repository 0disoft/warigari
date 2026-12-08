<script lang="ts">
  import { onDestroy } from 'svelte';
  import { command, importWorkspaceBundle } from './api';
  import { refreshWorkbench } from './changes';
  import { i18n } from './i18n';
  import { feedback, renderFeedback, type Feedback } from './ui-text';

  interface Row {
    repositoryId: string;
    path: string;
    project: string;
    current: string;
    state: 'ready' | 'different' | 'unchanged' | 'missing' | 'github' | 'checkout-mismatch';
  }
  interface Review { review: string; entries: Row[]; applied: string[] }

  let { workspaceId, repositories, source, catalog = false }: {
    workspaceId: string;
    source?: File;
    catalog?: boolean;
    repositories: { id: string; directoryName: string; github: object | null }[];
  } = $props();
  const choices = $derived(repositories.filter(repo => !repo.github));
  let exports = $state<string[]>([]);
  let approved = $state<string[]>([]);
  let file = $state<File>();
  let review = $state<Review | null>(null);
  let busy = $state(false);
  let error = $state<Feedback>('');
  const controller = new AbortController();
  onDestroy(() => controller.abort());

  async function perform(task: () => Promise<void>) {
    if (busy) return;
    busy = true;
    error = '';
    try { await task(); }
    catch (cause) {
      if (!controller.signal.aborted) error = feedback('ui:gitlabTransfer.error', cause);
    } finally { busy = false; }
  }

  function download() {
    return perform(async () => {
      const transfer = await command('workspace.gitlab-export', { repositoryIds: exports }, workspaceId, 'execute', controller.signal);
      const url = URL.createObjectURL(new Blob([JSON.stringify(transfer, null, 2) + '\n'], { type: 'application/json' }));
      const link = document.createElement('a');
      link.href = url;
      link.download = 'warigari-gitlab-' + workspaceId + '.json';
      link.click();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
    });
  }

  function inspect(apply: boolean) {
    const selected = source ?? file;
    if ((!selected && !catalog) || (apply && (!review || !approved.length))) return;
    return perform(async () => {
      if (!source && selected && selected.size > 56 * 1024) {
        error = feedback('ui:gitlabTransfer.tooLarge');
        return;
      }
      if (source) {
        review = await importWorkspaceBundle<Review>(source, 'mappings', apply ? review?.review : undefined,
          apply ? approved : [], controller.signal);
      } else {
        const input = catalog ? { catalog: true } : { document: await selected?.text() };
        const args = apply ? { ...input, review: review?.review, repositoryIds: approved } : input;
        review = await command<Review>('workspace.gitlab-import', args, workspaceId, apply ? 'execute' : 'plan', controller.signal);
      }
      approved = [];
      if (review.applied.length) refreshWorkbench();
    });
  }
</script>

<details>
  <summary>{$i18n.t(catalog ? 'ui:gitlabTransfer.catalogImport' : 'ui:gitlabTransfer.title')}</summary>
  {#if !catalog && choices.length}
    <label class="form-field">
      <span>{$i18n.t('ui:gitlabTransfer.exportSelection')}</span>
      <select multiple bind:value={exports} disabled={busy} size={Math.min(5, choices.length + 1)}>
        {#each choices as repo (repo.id)}
          <option value={repo.id}>{repo.directoryName}</option>
        {/each}
      </select>
    </label>
    <button type="button" onclick={download} disabled={busy || !exports.length || exports.length > 48}>{$i18n.t('ui:gitlabTransfer.export')}</button>
  {/if}
  {#if !source && !catalog}
  <label class="form-field">
    <span>{$i18n.t('ui:gitlabTransfer.file')}</span>
    <input type="file" accept=".json,application/json" disabled={busy} onchange={event => {
      file = event.currentTarget.files?.[0]; review = null; approved = []; error = '';
    }} />
  </label>
  {/if}
  <button type="button" onclick={() => inspect(false)} disabled={busy || (!catalog && !(source ?? file))}>{$i18n.t('ui:gitlabTransfer.preview')}</button>
  {#if error}<p role="alert" class="error">{renderFeedback($i18n, error)}</p>{/if}
  {#if review}
    {#if review.applied.length}
      <p role="status">{$i18n.t('ui:gitlabTransfer.applied', { count: review.applied.length })}</p>
    {:else}
      <ul>
        {#each review.entries as row (row.repositoryId)}
          <li>
            <label>
              {#if row.state === 'ready' || row.state === 'different'}
                <input type="checkbox" value={row.repositoryId} bind:group={approved} disabled={busy || (approved.length >= 48 && !approved.includes(row.repositoryId))} />
              {/if}
              <strong>{row.path || row.repositoryId}</strong> · <code>{row.project}</code>
            </label>
            · {$i18n.t(`ui:gitlabTransfer.state.${row.state}`)}
            {#if row.current && row.current !== row.project}<span> · {$i18n.t('ui:gitlabTransfer.current', { path: row.current })}</span>{/if}
          </li>
        {/each}
      </ul>
      <button type="button" onclick={() => inspect(true)} disabled={busy || !approved.length}>{$i18n.t('ui:gitlabTransfer.apply')}</button>
    {/if}
  {/if}
</details>
