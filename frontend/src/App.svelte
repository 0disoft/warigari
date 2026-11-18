<script lang="ts">
  import { onMount } from 'svelte';
  import Journey from './Journey.svelte';
  import Updates from './Updates.svelte';
  import { refreshWorkbench } from './changes';
  import Workspaces from './Workspaces.svelte';
 import Operations from './Operations.svelte';
import GitHub from './GitHub.svelte';
import GitHistory from './GitHistory.svelte';
import Sync from './Sync.svelte';
  let workspacePanel = $state<Workspaces | null>(null);
  import { connect, command, disconnect, type Version, type Doctor } from './api';

  let version = $state<Version | null>(null);
  let doctor = $state<Doctor | null>(null);
  let connected = $state(false);
  let busy = $state(true);
  let error = $state('');
  let ended = $state(false);
  let section = $state('overview');
  const navigation = [{ id: 'overview', label: 'Overview', icon: '◫' }, { id: 'workspaces', label: 'Workspaces', icon: '▱' }, { id: 'projects', label: 'Projects', icon: '⌘' }, { id: 'catalog-sync', label: 'Catalog sync', icon: '⇄' }, { id: 'history', label: 'Recovery & history', icon: '↺' }, { id: 'github', label: 'GitHub account', icon: '⑂' }, { id: 'environment', label: 'Diagnostics & updates', icon: '·' }];
  const build = __WARIGARI_VERSION__;

  async function refresh() {
    busy = true;
    error = '';
    try { const [next] = await Promise.all([command<Doctor>('doctor'), workspacePanel?.refresh()]); doctor = next; }
    catch (cause) { error = cause instanceof Error ? cause.message : 'Diagnostics are unavailable.'; }
    finally { busy = false; }
  }

  async function endSession() {
    try { await disconnect(); connected = false; ended = true; }
    catch (cause) { error = cause instanceof Error ? cause.message : 'The session could not be ended.'; }
  }

  onMount(() => {
    let disposed = false;
    let generation = 0;
    async function boot() {
      const attempt = ++generation;
      busy = true;
      error = '';
      ended = false;
      try {
        await connect();
        const [nextVersion, nextDoctor] = await Promise.all([command<Version>('version'), command<Doctor>('doctor')]);
        if (disposed || attempt !== generation) return;
        if (nextVersion.version !== build) throw new Error('The UI and service versions differ. Restart Warigari and reload this page.');
        version = nextVersion; doctor = nextDoctor; connected = true;
      } catch (cause) { if (!disposed && attempt === generation) error = cause instanceof Error ? cause.message : 'The local session could not be connected.'; }
      finally { if (!disposed && attempt === generation) busy = false; }
    }
    const onHash = () => { if (location.hash.startsWith('#bootstrap=')) void boot(); else section = location.hash.slice(1) || 'overview'; };
    window.addEventListener('hashchange', onHash);
    if (!location.hash.startsWith('#bootstrap=')) section = location.hash.slice(1) || 'overview';
    void boot();
    return () => { disposed = true; window.removeEventListener('hashchange', onHash); };
  });
</script>

<svelte:head><title>Warigari — Local workbench</title></svelte:head>

<div class="app-shell">
  <aside class="sidebar" aria-label="Application sidebar">
    <a class="brand" href="/" aria-label="Warigari overview"><img src="/favicon.svg" alt="" /><span>warigari<span class="brand-dot">.</span></span></a>
    <p class="eyebrow sidebar-label">YOUR WORKBENCH</p>
    <nav aria-label="Main navigation">
      {#each navigation as item}<a href={`#${item.id}`} aria-current={section === item.id ? 'location' : undefined} onclick={() => section = item.id}><span aria-hidden="true">{item.icon}</span>{item.label}</a>{/each}
    </nav>
    <div class="sidebar-bottom"><span class="local-indicator"></span><div><strong>Runs on your computer</strong><p>Local UI · no cloud service</p></div></div>
  </aside>

  <div class="main-shell">
    <header class="topbar"><span>Overview <span class="separator">/</span> Local runtime</span><span class="connection" class:online={connected}><span></span>{connected ? 'Connected locally' : busy ? 'Connecting…' : 'Session disconnected'}</span></header>
    <main id="overview">
      <section class="intro"><p class="eyebrow">A PLACE FOR YOUR PROJECTS</p><h1>Your workspace,<br />wherever you work.</h1><p class="intro-copy">One project layout. Every laptop.<br />The foundation for your portable development workbench.</p><span class="phase-badge">LOCAL WORKBENCH <span>Manual sync · reviewed changes</span></span></section>

      {#if ended}
        <section class="notice" role="status"><h2>Local session ended</h2><p>Restart <code>wrgr ui</code> to create a new launch link. The server stays running until you stop it in the terminal.</p></section>
      {:else if error && !connected}
        <section class="notice" role="alert"><h2>Connect your local session</h2><p>{error}</p><p>Run <code>wrgr ui</code>, or open the private launch file printed by <code>wrgr ui --no-open</code>.</p></section>
      {:else if busy && !version}
        <section class="notice" role="status"><p>Connecting to the local workbench…</p></section>
      {:else if version}
        <div class="summary-grid">
          <section class="summary"><p class="eyebrow">APPLICATION</p><strong class="version" data-testid="app-version">{version.version}</strong><p>CLI and bundled UI, in step.</p></section>
          <section class="summary"><p class="eyebrow">THIS COMPUTER</p><strong>{version.platform} <span class="muted">/ {version.architecture}</span></strong><p>Native Go runtime.</p></section>
          <section class="summary"><p class="eyebrow">YOUR WORKBENCH</p><strong>Projects across computers</strong><p>Scan, organize, and restore your layout.</p></section>
        </div>

        {#if connected}<Journey /><div class="workbench-toolbar"><p>Changed something in the CLI? Refresh every panel to see the latest state.</p><button onclick={refreshWorkbench}>Refresh workbench</button></div><div id="workspaces"><Workspaces bind:this={workspacePanel} /></div>{/if}

        {#if connected}<div id="history"><Operations /></div>
<Sync />
<GitHistory />
<div id="github"><GitHub /></div>{/if}

        <section class="environment workspace-section" id="environment" aria-labelledby="environment-title">
          <div class="section-heading"><div><p class="eyebrow">ENVIRONMENT</p><h2 id="environment-title">Local tools and paths</h2></div><button onclick={refresh} disabled={busy || !connected}>{busy ? 'Checking…' : 'Refresh diagnostics'}</button></div>
          <p class="section-copy">Check locally installed tools and application locations. GitHub authentication is not checked.</p>
          {#if error}<p class="error" role="alert">{error}</p>{/if}
          {#if doctor}
            <ul class="checks">{#each doctor.checks as check}<li><div class="tool-icon" aria-hidden="true">{check.name === 'git' ? '⑂' : check.name === 'gh' ? '⌘' : '·'}</div><div class="check-description"><strong>{check.name === 'git' ? 'Git' : check.name === 'gh' ? 'GitHub CLI' : check.name}</strong><p>{check.message}</p></div><span class="check-status" class:available={check.status === 'available'}>{check.status}</span></li>{/each}</ul>
            <details><summary>Application directory locations</summary><p class="directory-note">Resolved application locations. Workspace metadata is created when you save settings.</p><dl>{#each Object.entries(doctor.directories) as [name, value]}<dt>{name}</dt><dd>{value}</dd>{/each}</dl></details>
          {/if}
        </section>

        <Updates installed={version.version} packaged={version.packaged ?? false} />
        <section class="next-step"><div class="next-icon" aria-hidden="true">↗</div><div><h2>A small foundation, built to grow.</h2><p>Git work and folder changes run through explicit plans with durable item outcomes. Catalog upload/download is manual; accepting metadata and applying files are separate reviewed steps.</p></div></section>
      {/if}
      <footer><span>warigari · {build}</span>{#if connected}<button class="text-button" onclick={endSession}>End local session</button>{:else}<span>Private by default. Portable by design.</span>{/if}</footer>
    </main>
  </div>
</div>
