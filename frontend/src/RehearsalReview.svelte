<script lang="ts">
  import { onDestroy } from 'svelte';
  import { command, type WorkspaceRestoreOverview } from './api';
  import SavedRestoreReview from './SavedRestoreReview.svelte';
  import { i18n } from './i18n';
  import { feedback, renderFeedback, type Feedback } from './ui-text';

  let { workspaceId, repositoryIds, disabled, onplan, onclear }: {
    workspaceId: string;
    repositoryIds: string[];
    disabled: boolean;
    onplan: (name: string, args: Record<string, unknown>, evidence: WorkspaceRestoreOverview) => void;
    onclear: () => void;
  } = $props();
  let overview = $state<WorkspaceRestoreOverview>();
  let error = $state<Feedback>('');
  let active = $state<AbortController>();
  onDestroy(() => active?.abort());

  async function review() {
    if (active || disabled || !repositoryIds.length) return;
    onclear();
    const controller = new AbortController();
    active = controller;
    overview = undefined;
    error = '';
    try {
      overview = await command<WorkspaceRestoreOverview>('workspace.restore-overview',
        { repositoryIds, includeCheckoutHeads: true }, workspaceId, 'execute', controller.signal);
    } catch (cause) {
      if (!controller.signal.aborted) error = feedback('ui:restoreBatch.error', cause);
    } finally {
      active = undefined;
    }
  }
</script>

<button type="button" disabled={disabled || !!active || !repositoryIds.length} onclick={review}>
  {$i18n.t('ui:readiness.reviewCheckout')}
</button>
{#if active}
  <button type="button" onclick={() => active?.abort()}>{$i18n.t('ui:sync.stopCurrent')}</button>
{/if}
{#if error}<p role="alert" class="error">{renderFeedback($i18n, error)}</p>{/if}
{#if overview}
  {@const result = overview}
  <SavedRestoreReview {result} preferredOnly={false} {disabled}
    onbind={(repositoryId, candidate) => onplan('repo.bind', {
      repositoryId, relativePath: candidate.relativePath, expectedDirectoryIdentity: candidate.directoryIdentity
    }, result)}
    onclone={repositoryIds => onplan('repo.clone', { repositoryIds }, result)} />
{/if}
