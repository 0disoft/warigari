<script module lang="ts">
  export interface Conflict {
    id?: string;
    code: string;
    message?: string;
    field?: string;
    entityId?: string;
    base?: unknown;
    local?: unknown;
    remote?: unknown;
    choices?: string[];
  }

  export function resolvable(conflicts: Conflict[]) {
    return conflicts.length > 0 && conflicts.every(c => c.id && c.choices?.includes('keep-local'));
  }
</script>

<script lang="ts">
  import type { Snippet } from 'svelte';
  import { i18n } from './i18n';

  let { conflicts, busy, decisions = $bindable(), explainProblem, resolve, reviewData }: {
    conflicts: Conflict[];
    busy: boolean;
    decisions: Record<string, string>;
    explainProblem: (problem: Conflict) => string;
    resolve: () => void;
    reviewData: Snippet<[unknown, string]>;
  } = $props();

  function applyBulkConflictChoice(conflicts: Conflict[], choice: 'keep-local' | 'use-remote') {
    const next = { ...decisions };
    for (const conflict of conflicts) {
      if (conflict.id && conflict.choices?.includes(choice)) next[conflict.id] = choice;
    }
    decisions = next;
  }
</script>

{#snippet reviewValue(data: unknown, title: string)}
  {#if data === null || data === undefined}
    {$i18n.t('ui:sync.noPlanValue')}
  {:else if typeof data === 'string' || typeof data === 'number'}
    <span class="root-path">{data}</span>
  {:else}
    <details>
      <summary>{$i18n.t('ui:sync.showPlanData')}</summary>
      {@render reviewData(data, title)}
    </details>
  {/if}
{/snippet}

{#if resolvable(conflicts) && conflicts.length > 1}
  <div class="sync-actions">
    <button type="button" onclick={() => applyBulkConflictChoice(conflicts, 'keep-local')} disabled={busy}>
      {$i18n.t('ui:sync.keepAllLocal')}
    </button>
    <button type="button" onclick={() => applyBulkConflictChoice(conflicts, 'use-remote')} disabled={busy}>
      {$i18n.t('ui:sync.useAllRemote')}
    </button>
  </div>
{/if}
{#each conflicts as conflict}
  <div class="sync-conflict">
    <p class="error">{explainProblem(conflict)}</p>
    {#if conflict.entityId}<code>{conflict.entityId} · {conflict.field ?? ''}</code>{/if}
    {#if conflict.base !== undefined}
      <details><summary>{$i18n.t('ui:sync.commonBase')}</summary>
        {@render reviewValue(conflict.base, $i18n.t('ui:sync.commonBase'))}
      </details>
    {/if}
    {#if conflict.local !== undefined || conflict.remote !== undefined}
      <dl class="sync-values">
        <div>
          <dt>{$i18n.t('ui:sync.thisComputer')}</dt>
          <dd>{@render reviewValue(conflict.local, $i18n.t('ui:sync.thisComputer'))}</dd>
        </div>
        <div>
          <dt>GitHub</dt>
          <dd>{@render reviewValue(conflict.remote, 'GitHub')}</dd>
        </div>
      </dl>
    {/if}
    {#if conflict.id && conflict.choices?.includes('keep-local')}
      {@const conflictId = conflict.id}
      <label class="form-field">
        <span>{$i18n.t('ui:sync.conflict')}</span>
        <select bind:value={decisions[conflictId]} disabled={busy}>
          <option value="">{$i18n.t('ui:sync.choose')}</option>
          {#each conflict.choices as choice}
            <option value={choice}>{choice === 'keep-local' ? $i18n.t('ui:sync.keepLocal') : $i18n.t('ui:sync.useRemote')}</option>
          {/each}
        </select>
      </label>
    {/if}
  </div>
{/each}
{#if resolvable(conflicts)}
  <button onclick={resolve} disabled={busy || conflicts.some(c => !decisions[c.id!])}>
    {$i18n.t('ui:sync.resolve')}
  </button>
{:else}
  <p>{$i18n.t('ui:sync.blocked')}</p>
{/if}

<style>
  button { min-height: 2.625rem; font-size: var(--text-body); }
  .sync-values { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 0.75rem; }
  .form-field { display: grid; gap: 0.375rem; }
  .form-field span { font-weight: 650; }
  .sync-actions { display: flex; flex-wrap: wrap; gap: 0.5rem; margin-block-start: 0.75rem; }
  .sync-conflict { margin-block-start: 0.875rem; }
  p { margin-block: 0.625rem; }
  .sync-values dd { margin: 0; }
  .sync-conflict + button { margin-block-start: 0.75rem; }
  @media (max-width: 35rem) {
    .sync-values { grid-template-columns: minmax(0, 1fr); }
  }
</style>
