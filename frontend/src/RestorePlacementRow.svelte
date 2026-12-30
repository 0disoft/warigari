<script lang="ts">
  import type { Snippet } from 'svelte';
  import type { SavedRestoreCheckout, RestorePlacement } from './api';
  import { i18n } from './i18n';
  import PinComparison from './PinComparison.svelte';
  import RestorePreviousAttempt from './RestorePreviousAttempt.svelte';

  const guidance = {
    connected: 'ui:restore.connectedState',
    'choose-checkout': 'ui:restore.existingState',
    'preview-clone': 'ui:restore.cloneState',
    'review-placement': 'ui:restore.conflictState',
    'scan-incomplete': 'ui:restore.reviewState',
    'wait-for-restore': 'ui:restoreBatch.waitInProgress',
    'review-recovery': 'ui:restoreBatch.reviewRecovery',
    attention: 'ui:restore.conflictState'
  } as const;

  let { row, workspace, profile = false, pinned = false, candidateAction, children, href }: {
    row: RestorePlacement;
    workspace?: string;
    profile?: boolean;
    pinned?: boolean;
    candidateAction?: Snippet<[SavedRestoreCheckout]>;
    children?: Snippet;
    href?: string;
  } = $props();

  const reasons = {
    missing: 'ui:restoreSelection.missing', 'local-only': 'ui:restore.localOnlyHint',
    incomplete: 'ui:restoreBatch.incomplete', ambiguous: 'ui:restoreBatch.ambiguous',
    conflict: 'ui:restoreBatch.checkPath', unconfirmed: 'ui:restore.unconfirmedState',
    pending: 'ui:restore.reviewState', bind: 'ui:pin.bind', clone: 'ui:pin.clone',
    'revision-conflict': 'ui:pin.conflict', 'identity-conflict': 'ui:pin.identity',
    'missing-entry': 'ui:pin.missing', 'placement-review': 'ui:pin.pathConflict',
    'unverified-revision': 'ui:pin.unverified'
  } as const;
  const actions = {
    connected: 'ui:restoreProfiles.action.reuse', bind: 'ui:restoreProfiles.action.bind',
    clone: 'ui:restoreProfiles.action.clone', attention: 'ui:restoreProfiles.action.conflict'
  } as const;
  const excluded = $derived(row.handoffState === 'excluded');
  const needsRoot = $derived(row.handoffState === 'unlinked' && row.next.kind === 'attention' && !!row.workspaceId);
  const recovery = $derived(row.next.kind === 'wait-for-restore' || row.next.kind === 'review-recovery');
</script>

<div class="placement-row" data-next={row.next.kind}>
  <div class="heading">
    <strong>{#if workspace}{workspace} · {/if}{#if href}<a {href}>{row.path ?? row.key}</a>{:else}{row.path ?? row.key}{/if}</strong>
    {#if needsRoot && row.workspaceId}
      <a href={'#/catalog-sync?' + new URLSearchParams({workspace: row.workspaceId, task: 'root'})}>{$i18n.t('ui:restore.roots')}</a>
    {:else if !excluded}
      <span>{$i18n.t(guidance[row.next.kind])}</span>
    {/if}
  </div>
  {#if profile && !recovery && !excluded && !needsRoot}<p>{$i18n.t(actions[row.state])} · {row.remote ?? row.role}</p>{/if}
  {#if row.origin && row.origin !== row.remote}<code>{row.origin}</code>{/if}
  {#if row.actualPath && row.actualPath !== row.path}
    {#if row.next.kind === 'connected'}<p>{$i18n.t('ui:restore.connectedAt', { path: row.actualPath })}</p>
    {:else}<p>{$i18n.t('ui:pinComparison.local')} · <code>{row.actualPath}</code></p>{/if}
  {/if}
  <PinComparison {profile} {row} />
  {#if row.next.kind === 'connected' && !row.currentHead}<p>{$i18n.t('ui:restore.unknown')}</p>{/if}
  {#if pinned && !row.revision}<p>{$i18n.t('ui:pin.defaultRevision')}</p>{/if}
  {#if row.problem}<p class="problem">{row.problem.message}</p>{/if}
  {#if !recovery && pinned && row.next.kind === 'connected'}
    <p>{$i18n.t(row.revision ? 'ui:pin.reuse' : 'ui:pin.reuseDefault')}</p>
  {:else if !recovery && row.reason && Object.hasOwn(reasons, row.reason)}
    <p>{$i18n.t(reasons[row.reason as keyof typeof reasons])}</p>
  {/if}
  <RestorePreviousAttempt {row} />
  {#if row.checkouts?.length && !profile}
    <ul class="checkout-list">
      {#each row.checkouts as candidate (candidate.relativePath)}
        <li>
          <strong>{candidate.relativePath}</strong>
          <span>{candidate.dirty == null ? $i18n.t('ui:restore.unknown') :
            (candidate.branch ?? $i18n.t('ui:projects.detached')) + ' · ' +
            $i18n.t(candidate.dirty ? 'ui:git.localChanges' : 'ui:restore.clean')}</span>
          {#if row.checkoutHeads?.[candidate.relativePath]}<code>{row.checkoutHeads[candidate.relativePath]}</code>{/if}
          {#if row.next.kind === 'choose-checkout'}{@render candidateAction?.(candidate)}{/if}
        </li>
      {/each}
    </ul>
  {/if}
  {@render children?.()}
</div>

<style>
  .placement-row { min-inline-size: 0; overflow-wrap: anywhere; padding-block: .35rem; }
  .heading, .checkout-list li { display: flex; align-items: baseline; flex-wrap: wrap; gap: .25rem .8rem; }
  .heading strong { margin-inline-end: auto; }
  .heading span { color: var(--text-muted); }
  p, .placement-row :global(p) { margin-block: .3rem; }
  .problem { font-weight: 600; }
  code { white-space: normal; overflow-wrap: anywhere; }
  .checkout-list { list-style: none; padding: 0; margin-block: .5rem; }
  .checkout-list li { padding-block: .35rem; }
  .checkout-list code { font-size: .8125rem; text-wrap: balance; }
  @media (min-width: 65rem) {
    .checkout-list code { margin-inline-start: auto; }
  }
  .checkout-list li + li { border-top: 1px solid var(--line); }
  .placement-row :global(button) { max-inline-size: 100%; white-space: normal; overflow-wrap: anywhere; }
</style>
