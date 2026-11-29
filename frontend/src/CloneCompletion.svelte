<script lang="ts">
  import { openRepositoryFolder } from './api';
  import { i18n } from './i18n';
  import { feedback, renderFeedback, type Feedback } from './ui-text';
  import { localPath, type CloneResult } from './project-paths';

  let { result, workspaceId, dismiss }: {
    result: CloneResult;
    workspaceId: string;
    dismiss?: () => void;
  } = $props();
  const completed = $derived(result.plan?.command === 'repo.clone'
    ? result.plan.targets.filter(target => result.items.some(item => item.entityId === target.repository.id && item.status === 'succeeded'))
    : []);
  let opening = $state<string | null>(null);
  let error = $state<{ id: string; message: Feedback } | null>(null);

  async function open(id: string) {
    if (opening) return;
    opening = id;
    error = null;
    try { await openRepositoryFolder(workspaceId, id); }
    catch (cause) { error = { id, message: feedback('ui:projectTree.openFolderError', cause) }; }
    finally { opening = null; }
  }
</script>

{#if completed.length && result.plan?.root}
  <section class="plan-preview clone-completed" aria-label={$i18n.t('ui:git.cloneCompleted')}>
    <div class="section-heading">
      <h3>{$i18n.t('ui:git.cloneCompleted')}</h3>
      {#if dismiss}<button onclick={dismiss}>{$i18n.t('ui:git.dismissCloneResult')}</button>{/if}
    </div>
    <ul>
      {#each completed as target (target.repository.id)}
        {@const parameters = new URLSearchParams({ workspace: workspaceId, repository: target.repository.id })}
        <li>
          <strong>{target.path}</strong>
          <span class="root-path">{localPath(result.plan.root, target.path)}</span>
          <div class="workspace-actions">
            <button onclick={() => open(target.repository.id)} disabled={!!opening}>{$i18n.t('ui:git.openClonedFolder')}</button>
            <a href={'#/projects?' + parameters}>{$i18n.t('ui:git.viewClonedProject')}</a>
          </div>
          {#if error?.id === target.repository.id}
            <p class="error" role="alert">{renderFeedback($i18n, error.message)}</p>
          {/if}
        </li>
      {/each}
    </ul>
  </section>
{/if}

<style>
  .clone-completed { margin-block: .8rem; }
  ul { padding-inline-start: 1.25rem; }
  li + li { margin-top: .75rem; }
  li > span { display: block; overflow-wrap: anywhere; }
  .workspace-actions { margin-block-start: .35rem; }
</style>
