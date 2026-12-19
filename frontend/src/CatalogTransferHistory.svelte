<script module lang="ts">
  import type { CatalogTransferRecovery } from './api';

  export interface Operation {
    id: string;
    command: string;
    state: string;
    metadataAccepted: boolean;
    commit: string;
    startedAt: string;
    finishedAt: string | null;
    trigger: 'automatic' | 'manual';
    repository: { owner: string; name: string };
    error: { code?: string; entityId?: string; message: string } | null;
    recovery: CatalogTransferRecovery;
  }
</script>

<script lang="ts">
  import CommitReference from './CommitReference.svelte';
  import { i18n } from './i18n';
  import { label } from './ui-text';

  let { history, busy, commandTitle, operate, transferTime, transferHistoryHeading = $bindable() }: {
    history: Operation[] | null;
    busy: boolean;
    commandTitle: (name: string) => string;
    operate: (id: string, action: 'resume' | 'cancel') => void;
    transferTime: Intl.DateTimeFormat;
    transferHistoryHeading: HTMLElement | undefined;
  } = $props();
</script>

<section class="sync-history" aria-labelledby="sync-history-title">
  <h2 id="sync-history-title" tabindex="-1" bind:this={transferHistoryHeading}>{$i18n.t('ui:sync.transferHistory')}</h2>
  {#if history?.length}
    <ul class="sync-list">
      {#each history as item (item.id)}
        {@const canResume = item.recovery.nextAction === 'verify-and-resume'}
        {@const canStop = item.recovery.phase !== 'local-accepted' && (item.state === 'running' || item.state === 'interrupted')}
        {@const observedAt = item.finishedAt ?? item.startedAt}
        <li>
          <div class="sync-history-row">
            <strong>{commandTitle(item.command)}</strong>
            <span>{$i18n.t(item.recovery.phase === 'local-accepted' ? 'ui:sync.metadataAccepted' : `ui:sync.recovery.${item.recovery.phase}`)}</span>
            {#if item.recovery.phase !== 'local-accepted'}<span>{label($i18n.t, item.state)}</span>{/if}
            <span>{$i18n.t(item.trigger === 'automatic' ? 'ui:sync.automaticTransfer' : 'ui:sync.manualTransfer')}</span>
            {#if observedAt}<time datetime={observedAt}>{transferTime.format(new Date(observedAt))}</time>{/if}
            {#if item.commit}<CommitReference revision={item.commit} repository={item.repository} />{/if}
          </div>
          {#if item.error || canResume || canStop}
            <p class="root-path">{item.id}</p>
          {/if}
          {#if item.error}<p class="error">{item.error.code ? `[${item.error.code}] ` : ''}{item.error.message}</p>{/if}
          {#if item.recovery.inspectionError}<p class="error">{item.recovery.inspectionError.message}</p>{/if}
          {#if item.recovery.nextAction === 'fresh-review'}<p class="muted">{$i18n.t('ui:sync.recovery.fresh-review')}</p>{/if}
          {#if item.recovery.nextAction === 'wait-or-stop'}<p class="muted">{$i18n.t('ui:sync.recovery.wait-or-stop')}</p>{/if}
          {#if canResume || canStop}
            <div class="sync-actions">
              {#if canResume}<button onclick={() => operate(item.id, 'resume')} disabled={busy}>{$i18n.t('ui:sync.verifyTransfer')}</button>{/if}
              {#if canStop}<button onclick={() => operate(item.id, 'cancel')} disabled={busy}>{$i18n.t('ui:sync.stopTransfer')}</button>{/if}
            </div>
          {/if}
        </li>
      {/each}
    </ul>
  {:else if history}
    <p class="sync-empty">{$i18n.t('ui:sync.noHistory')}</p>
  {/if}
</section>

<style>
  button { min-height: 2.625rem; font-size: var(--text-body); }
  h2 { font-size: 1.375rem; }
  .sync-list { margin: 0; padding: 0; list-style: none; }
  .sync-empty { margin: 1rem 0 0; color: var(--text-muted); }
  .sync-history { border-block-start: 1px solid var(--line); margin-block-start: 2rem; padding-block-start: 1.5rem; }
  .sync-history .sync-list { margin-block-start: 0.75rem; }
  .sync-history li { padding-block: 0.625rem; }
  .sync-history li + li { border-block-start: 1px solid var(--line); }
  .sync-history-row { display: flex; align-items: baseline; flex-wrap: wrap; gap: 0.375rem 1rem; }
  .sync-history-row > :is(span, time) { color: var(--text-muted); }
  .sync-history-row > span { padding-inline-start: 1rem; border-inline-start: 1px solid var(--line); }
  .sync-actions { display: flex; flex-wrap: wrap; gap: 0.5rem; margin-block-start: 0.75rem; }
  @media (max-width: 62.5rem) {
    .sync-history { margin-block-start: 1.5rem; }
  }
</style>
