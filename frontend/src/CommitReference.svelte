<script lang="ts">
  import { i18n } from './i18n';
  import type { SyncStatus } from './api';

  type Repository = NonNullable<SyncStatus['configuration']>['repository'];
  let { revision, repository }: { revision: string; repository?: Repository } = $props();
  const sha = $derived(revision.replace(/^git:/, ''));
  const valid = $derived(/^(?:[0-9a-f]{40}|[0-9a-f]{64})$/i.test(sha));
  const link = $derived(valid && repository
    ? 'https://github.com/' + encodeURIComponent(repository.owner) + '/' + encodeURIComponent(repository.name) + '/commit/' + sha
    : null);
  let copied = $state(false);
  let showFull = $state(false);
  let lastRevision = '';

  $effect(() => {
    if (sha === lastRevision) return;
    lastRevision = sha;
    copied = false;
    showFull = false;
  });

  async function copy() {
    const value = sha;
    try {
      await navigator.clipboard.writeText(value);
      if (value === sha) copied = true;
    } catch {
      if (value === sha) showFull = true;
    }
  }
</script>

<span class="commit-reference">
  {#if link}
    <a href={link} title={sha} target="_blank" rel="noopener noreferrer"><code>{sha.slice(0, 7)}</code></a>
  {:else}
    <code title={sha}>{sha.slice(0, 7)}</code>
  {/if}
  {#if valid}
    <button type="button" onclick={copy}>{$i18n.t('ui:sync.copyCommit')}</button>
    {#if copied}<small role="status">{$i18n.t('ui:sync.commitCopied')}</small>{/if}
    {#if showFull}<code class="full-commit" aria-label={$i18n.t('ui:sync.fullCommit')}>{sha}</code>{/if}
  {/if}
</span>

<style>
  .commit-reference { display: inline-flex; align-items: baseline; flex-wrap: wrap; gap: .25rem .55rem; min-width: 0; }
  button { padding: 0; border: 0; background: transparent; color: var(--text-muted); font-size: .85em; text-decoration: underline; }
  .full-commit { overflow-wrap: anywhere; }
</style>
