<script lang="ts">
  import { command } from './api';
  import { i18n } from './i18n';
  import { feedback, renderFeedback, type Feedback } from './ui-text';

  let { workspaceId, repositoryId, disabled = false, onchange }: {
    workspaceId: string; repositoryId: string; disabled?: boolean; onchange: () => void;
  } = $props();
  let original = $state<string | null>(null);
  let project = $state('');
  let busy = $state(false);
  let error = $state<Feedback>('');
  let saved = $state(false);

  async function load() {
    if (busy) return;
    busy = true;
    error = '';
    saved = false;
    try {
      const result = await command<{ project: string }>('repo.gitlab', { repositoryId }, workspaceId);
      original = project = result.project;
    } catch (cause) {
      error = feedback('ui:gitlab.error', cause);
    } finally { busy = false; }
  }

  async function save(event: SubmitEvent) {
    event.preventDefault();
    if (original === null || busy || disabled || project.trim() === original) return;
    busy = true;
    error = '';
    saved = false;
    try {
      const result = await command<{ project: string }>('repo.set-gitlab',
        { repositoryId, project: project.trim(), expectedProject: original }, workspaceId);
      original = project = result.project;
      saved = true;
      onchange();
    } catch (cause) {
      error = feedback('ui:gitlab.error', cause);
    } finally { busy = false; }
  }
</script>

<details ontoggle={event => { if (event.currentTarget.open && original === null) void load(); }}>
  <summary>{$i18n.t('ui:gitlab.title')}</summary>
  {#if error}<p class="error" role="alert">{renderFeedback($i18n, error)}</p>{/if}
  {#if original !== null}
    <form onsubmit={save}>
      <label class="form-field">
        <span>{$i18n.t('ui:gitlab.project')}</span>
        <input bind:value={project} placeholder="group/subgroup/project" maxlength="1024" spellcheck="false" autocomplete="off" disabled={busy || disabled} />
      </label>
      <p>{$i18n.t('ui:gitlab.deviceOnly')}</p>
      <button type="submit" disabled={busy || disabled || project.trim() === original}>{$i18n.t('ui:gitlab.save')}</button>
      <button type="button" disabled={busy || disabled} onclick={load}>{$i18n.t('ui:gitlab.reload')}</button>
    </form>
    {#if saved}<p role="status">{$i18n.t('ui:gitlab.saved')}</p>{/if}
  {:else if !busy}
    <button type="button" disabled={disabled} onclick={load}>{$i18n.t('ui:gitlab.reload')}</button>
  {/if}
</details>
