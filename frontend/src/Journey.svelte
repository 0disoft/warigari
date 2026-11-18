<script lang="ts">
  import { onMount } from 'svelte';
  import { command } from './api';
  import { watchChanges } from './changes';
  let workspaces = $state<{ root: string; repositoryCount: number }[]>([]);
  let sync = $state<{ connected: boolean; pendingPlacements: unknown[]; orphanBindings: unknown[] } | null>(null);
  let error = $state('');
  let busy = false;
  async function refresh() {
    busy = true;
    try {
      const [listing, status] = await Promise.all([command<{ workspaces: typeof workspaces }>('workspace.list'), command<NonNullable<typeof sync>>('sync.status')]);
      workspaces = listing.workspaces; sync = status; error = '';
    } catch { error = 'Read the workspace and recovery panels before making changes. Existing data is preserved.'; }
    finally { busy = false; }
  }
  onMount(() => { void refresh(); return watchChanges(refresh, () => busy); });
</script>
<section class="environment workspace-section journey" aria-labelledby="journey-title">
  <div class="section-heading"><div><p class="eyebrow">GET STARTED · KEEP GOING</p><h2 id="journey-title">One layout, your own local folders</h2></div></div>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  <ol class="journey-steps">
    <li><strong>{workspaces.length ? 'Choose this computer’s roots' : 'Start here or restore a layout'}</strong><p>{workspaces.length ? `${workspaces.filter(w => !w.root).length} workspaces need a local root.` : 'Use existing folders here, or download your shared layout before creating a new workspace.'}</p><a href="#workspaces">Set up local workspaces</a> · <a href="#catalog-sync">Restore from another computer</a></li>
    <li><strong>Discover and organize</strong><p>Choose a workspace, scan its folders, and review the project tree. Local changes are always previewed.</p><a href="#workspaces">Choose a workspace</a></li>
    <li><strong>{sync?.connected ? 'Review your shared layout' : 'Connect your private catalog'}</strong><p>{sync?.connected ? `${sync.pendingPlacements.length} placements pending · ${sync.orphanBindings.length} retained local folders. Upload and download are manual.` : 'Select a GitHub account, then connect or create a private catalog repository.'}</p><a href={sync?.connected ? '#catalog-sync' : '#github'}>{sync?.connected ? 'Review sync and restoration' : 'Set up GitHub access'}</a></li>
  </ol>
</section>
