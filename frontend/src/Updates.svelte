<script lang="ts">
  import { onMount } from 'svelte';
  import { command } from './api';

  type Status = {
    installedVersion: string;
    latestVersion: string | null;
    state: 'available' | 'current' | 'ahead' | 'unpublished' | 'prerelease-only';
  };
  let { installed, packaged }: { installed: string; packaged: boolean } = $props();
  let observation = $state<Status | null>(null);
  let error = $state('');
  let busy = $state(false);
  let controller: AbortController | undefined;
  const states = {
    current: 'You are on the latest release.',
    ahead: 'Your installed build is newer than the latest release.',
    unpublished: 'No release is listed in the package registry.',
    'prerelease-only': 'The registry currently lists a prerelease. Your stable installation is unchanged.'
  };

  async function check() {
    busy = true;
    error = '';
    observation = null;
    controller = new AbortController();
    try {
      observation = await command<Status>('update.status', {}, undefined, 'execute', controller.signal);
    } catch (cause) {
      error = cause instanceof Error ? cause.message : 'Update availability could not be checked.';
    } finally {
      busy = false;
    }
  }

  onMount(() => {
    if (packaged) void check();
    return () => controller?.abort();
  });
</script>

{#if observation?.state === 'available'}
  <div class="notice" role="status">
    <a href="#updates">Warigari {observation.latestVersion} is available</a>
  </div>
{/if}
<section id="updates" class="environment workspace-section" aria-labelledby="updates-title">
  <div class="section-heading">
    <h2 id="updates-title">Version and update status</h2>
    <button onclick={check} disabled={busy}>{busy ? 'Checking…' : 'Check for updates'}</button>
  </div>
  <p>Installed version: <strong>{installed}</strong></p>
  {#if error}
    <p class="error" role="alert">{error}</p>
  {:else if observation?.state === 'available'}
    <p role="status">Version {observation.latestVersion} is available.</p>
    {#if packaged}
      <p class="section-copy">Stop the UI server in its terminal, then run <code>wrgr upgrade --yes</code> from your installed launcher.</p>
    {:else}
      <p class="section-copy">Stop the UI server, verify the matching release archive checksum, and replace the direct executable.</p>
    {/if}
  {:else if observation}
    <p role="status">{states[observation.state]}</p>
  {:else if !busy}
    <p class="section-copy">Update availability: not checked.</p>
  {/if}
</section>
