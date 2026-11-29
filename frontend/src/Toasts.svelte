<script lang="ts">
  import { onDestroy } from 'svelte';
  import Check from '@lucide/svelte/icons/check';
  import CircleAlert from '@lucide/svelte/icons/circle-alert';
  import Clock from '@lucide/svelte/icons/clock';
  import X from '@lucide/svelte/icons/x';
  import { i18n } from './i18n';
  import { toastActions, toastStatuses, useToasts } from './toasts';

  const { notices, dismiss, clear } = useToasts();
  onDestroy(clear);
</script>

<div class="toast-stack" role="status" aria-atomic="false">
  {#each $notices as { id, action, status } (id)}
    {@const title = $i18n.t(toastActions[action])}
    <div class="toast" data-status={status}>
      <span class="toast-message">
        {#if status === 'working'}<Clock size={18} aria-hidden="true" />
        {:else if status === 'completed'}<Check size={18} aria-hidden="true" />
        {:else}<CircleAlert size={18} aria-hidden="true" />{/if}
        {$i18n.t(toastStatuses[status], { action: title })}
      </span>
      {#if status !== 'working'}
        <button type="button" aria-label={$i18n.t('ui:toast.dismiss', { action: title })} onclick={() => dismiss(id)}>
          <X size={16} aria-hidden="true" />
        </button>
      {/if}
    </div>
  {/each}
</div>

<style>
  .toast-stack {
    position: fixed;
    z-index: 3;
    inset-inline-end: 1rem;
    inset-block-end: 1rem;
    display: grid;
    justify-items: end;
    gap: 0.5rem;
    max-inline-size: min(24rem, calc(100% - 2rem));
    max-block-size: calc(100dvh - 2rem);
    overflow-y: auto;
    overscroll-behavior: contain;
    border-radius: var(--radius);
  }
  .toast {
    display: flex;
    align-items: center;
    gap: 0.75rem;
    min-block-size: 3rem;
    padding: 0.625rem 0.75rem;
    background: var(--surface);
    border: 1px solid var(--control-line);
    border-radius: var(--radius);
  }
  .toast-message { display: flex; align-items: center; gap: 0.5rem; font-weight: 600; }
  .toast-message :global(svg) { flex: none; color: var(--warning); }
  .toast[data-status='completed'] .toast-message :global(svg) { color: var(--success); }
  .toast[data-status='failed'] .toast-message :global(svg) { color: var(--danger); }
  .toast button { flex: none; min-block-size: 2rem; padding: 0.375rem; }
  @media (max-width: 48rem) {
    .toast-stack { position: static; display: block; max-inline-size: none; max-block-size: none; overflow: visible; }
    .toast { margin: .5rem 1rem 0; }
    .toast:not(:last-child) { display: none; }
    .toast-message { flex: 1; overflow-wrap: anywhere; }
  }
</style>
