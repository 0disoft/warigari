<script lang="ts">
  import { jobNotices, reconnectJobs } from './api';
  import { catalogSource, i18n, languages, selectLanguage, translationStore } from './i18n';
  import { feedback, label, renderFeedback, type Feedback } from './ui-text';
  import { connectDev } from '@0disoft/saylo-vite/client';
  import { onMount, tick, untrack } from 'svelte';
  import { SvelteSet } from 'svelte/reactivity';
  import Activity from '@lucide/svelte/icons/activity';
  import MonitorCog from '@lucide/svelte/icons/monitor-cog';
  import ArrowLeftRight from '@lucide/svelte/icons/arrow-left-right';
  import ChevronDown from '@lucide/svelte/icons/chevron-down';
  import CircleUserRound from '@lucide/svelte/icons/circle-user-round';
  import FolderTree from '@lucide/svelte/icons/folder-tree';
  import GitBranch from '@lucide/svelte/icons/git-branch';
  import History from '@lucide/svelte/icons/history';
  import KeyRound from '@lucide/svelte/icons/key-round';
  import Layers from '@lucide/svelte/icons/layers';
  import LockKeyhole from '@lucide/svelte/icons/lock-keyhole';
  import LayoutDashboard from '@lucide/svelte/icons/layout-dashboard';
  import Menu from '@lucide/svelte/icons/menu';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import SunMoon from '@lucide/svelte/icons/sun-moon';
  import Terminal from '@lucide/svelte/icons/terminal';
  import Wrench from '@lucide/svelte/icons/wrench';
  import Updates from './Updates.svelte';
  import RuntimeStatus from './RuntimeStatus.svelte';
  import { changedScopes, latestRead, refreshWorkbench, watchChanges, type WorkbenchRevisions } from './changes';
  import Overview from './Overview.svelte';
  import Workspaces from './Workspaces.svelte';
  import Projects from './Projects.svelte';
  import Toasts from './Toasts.svelte';
  import { provideToasts } from './toasts';
  import { connect, command, disconnect, readAutoSync, readToolPreferences, renewSession, saveToolPreferences, type AutoSyncActivity, type Version, type Doctor, type SyncPlacements, type SyncStatus, type ToolPreferences, type WorkspaceListing } from './api';

  const toasts = provideToasts();
  let appliedDownloads = 0;
  let main = $state<HTMLElement>();
  let workspacePanel = $state<Workspaces | null>(null);
  let listing = $state<WorkspaceListing | null>(null);
  let syncStatus = $state<SyncStatus | null>(null);
  let autoSync = $state<AutoSyncActivity | null>(null);
  let toolPreferences = $state<ToolPreferences | null>(null);
  let savingTools = $state(false);
  let toolPrefsError = $state<Feedback>('');
  let version = $state<Version | null>(null);
  let availableVersion = $state<string | null>(null);
  let doctor = $state<Doctor | null>(null);
  let diagnosticsRequest: AbortController | undefined;
  let diagnosticsLoading = $state(false);
  let diagnosticsError = $state<Feedback>('');
  let refreshingWorkbench = $state(false);
  const syncBadgeCount = $derived(
    (syncStatus?.pending ?? 0) +
    (syncStatus?.unconfiguredWorkspaces.length ?? 0) +
    (syncStatus?.orphanBindings.length ?? 0)
  );
  const syncAlert = $derived(autoSync?.state === 'conflict' || autoSync?.state === 'failed' || autoSync?.state === 'blocked');
  const syncNavDescription = $derived(autoSync?.state === 'conflict' ? $i18n.t('ui:overview.autoSyncConflict')
    : autoSync?.state === 'failed' ? $i18n.t('ui:overview.autoSyncFailed')
    : autoSync?.state === 'blocked' ? $i18n.t('ui:sync.checkBlocked')
    : syncBadgeCount > 0 ? $i18n.t('ui:app.catalogSyncReviewCount', { count: syncBadgeCount }) : undefined);
  const scrollPositions = new Map<View, number>();
  let connected = $state(false);
  let sessionInstance = $state('');
  let busy = $state(true);
  let error = $state<Feedback>('');
  let sessionError = $state<Feedback>('');
  let sessionEnding = $state(false);
  let endSessionControl = $state<HTMLButtonElement>();
  let ended = $state(false);
  const themeCookie = 'warigari_ui_theme=';
  const themeOptions = [
    { value: 'system', label: 'ui:app.themeSystem' },
    { value: 'light', label: 'ui:app.themeLight' },
    { value: 'dark', label: 'ui:app.themeDark' }
  ] as const;
  const systemTheme = window.matchMedia('(prefers-color-scheme: dark)');
  const savedTheme = document.cookie.split(';').map(cookie => cookie.trim()).find(cookie => cookie.startsWith(themeCookie))?.slice(themeCookie.length);
  let theme = $state<(typeof themeOptions)[number]['value']>(savedTheme === 'light' || savedTheme === 'dark' ? savedTheme : 'system');
  let systemDark = $state(systemTheme.matches);
  const iconSize = 18;
  const navigation = [
    { id: 'overview', label: 'ui:app.overview', icon: LayoutDashboard },
    { id: 'setup', label: 'ui:setup.title', icon: MonitorCog },
    { id: 'workspaces', label: 'ui:app.workspaces', icon: Layers },
    { id: 'projects', label: 'ui:app.projects', icon: FolderTree },
    { id: 'catalog-sync', label: 'ui:app.catalogSync', icon: ArrowLeftRight },
    { id: 'vault', label: 'ui:vault.title', icon: LockKeyhole },
    { id: 'history', label: 'ui:app.history', icon: History },
    { id: 'github', label: 'ui:app.github', icon: CircleUserRound },
    { id: 'environment', label: 'ui:app.diagnosticsUpdates', icon: Activity }
  ] as const;
  type View = (typeof navigation)[number]['id'];
  let section = $state<View>('overview');
  const visited = new SvelteSet<View>();
  let routeParams = $state(new URLSearchParams());
  const requestedWorkspaceId = $derived(section === 'projects' ? routeParams.get('workspace') : null);
  const requestedRepository = $derived(section === 'projects' ? routeParams.get('repository') : null);
  const syncWorkspaceId = $derived(section === 'catalog-sync' ? routeParams.get('workspace') : null);
  const syncTask = $derived.by(() => {
    const task = section === 'catalog-sync' ? routeParams.get('task') : null;
    return task === 'root' || task === 'placement' ? task : null;
  });
  const restoring = $derived(section === 'catalog-sync' && routeParams.has('restore'));
  const offlineRestore = $derived(restoring && routeParams.has('offline'));
  const currentPage = $derived(navigation.find(item => item.id === section) ?? navigation[0]);
  const diagnosticTools = new Map([
    ['git', { label: 'Git', icon: GitBranch }],
    ['gh', { label: 'GitHub CLI', icon: Terminal }],
    ['ssh', { label: 'ssh', icon: KeyRound }]
  ]);
  const directoryNames = new Set(['config', 'data', 'cache']);
  const build = __WARIGARI_VERSION__;

  $effect(() => { document.documentElement.lang = $i18n.locale; });
  $effect(() => {
    if (connected) visited.add(section);
    else visited.clear();
  });

  // The overview needs counts, but the full sync view and its history can wait.
  $effect(() => {
    if (!connected || visited.has('catalog-sync')) return;
    const controller = new AbortController();
    const summary = latestRead(
      () => command<SyncPlacements>('sync.placements', { summaryOnly: true }, undefined, 'execute', controller.signal),
      result => { syncStatus = result.summary; }
    );
    const refresh = () => summary.refresh().catch(() => {
      if (!controller.signal.aborted) syncStatus = null;
    });
    void refresh();
    const unwatch = watchChanges(refresh, undefined, summary.invalidate, ['state']);
    return () => {
      summary.invalidate();
      controller.abort();
      unwatch();
    };
  });

  $effect(() => {
    if (!connected || section !== 'environment') return;
    untrack(() => { void refreshDiagnostics(); });
    return () => {
      diagnosticsRequest?.abort();
      diagnosticsRequest = undefined;
      diagnosticsLoading = false;
    };
  });

  $effect.pre(() => { document.documentElement.dataset.theme = theme === 'system' ? (systemDark ? 'dark' : 'light') : theme; });
  $effect(() => {
    if (!connected || sessionEnding) return;
    const instance = sessionInstance;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    void reconnectJobs(controller.signal);
    let reading = false;
    let resync = false;
    let previous: WorkbenchRevisions | undefined;
    async function refreshAutoSync(wait = false) {
      if (reading || controller.signal.aborted) return;
      clearTimeout(timer);
      reading = true;
      try {
        const activity = await readAutoSync(controller.signal, wait);
        if (controller.signal.aborted) return;
        if (!activity) {
          expireSession();
          return;
        }
        if (activity.instanceId && activity.instanceId !== instance) {
          location.reload();
          return;
        }
        autoSync = activity;
        const downloaded = activity.appliedDownloads > appliedDownloads;
        appliedDownloads = activity.appliedDownloads;
        if (downloaded) toasts.completed('sync.auto-download');
        if (activity.revisions) {
          const affected = new Set(previous ? changedScopes(previous, activity.revisions) : []);
          if (downloaded) {
            affected.add('state');
            affected.add('catalog');
            affected.add('placements');
            affected.add('sync');
          }
          previous = activity.revisions;
          if (resync) refreshWorkbench();
          else if (affected.size) refreshWorkbench([...affected]);
          resync = false;
        } else {
          resync = true;
          if (downloaded) refreshWorkbench();
        }
      } catch {
        if (!controller.signal.aborted) {
          autoSync = null;
          resync = true;
        }
      } finally {
        reading = false;
        if (!controller.signal.aborted) timer = setTimeout(() => void refreshAutoSync(!resync && !document.hidden), document.hidden ? 15000 : resync ? 5000 : 750);
      }
    }
    function resumeObservation() {
      if (document.visibilityState === 'visible') void refreshAutoSync();
    }
    document.addEventListener('visibilitychange', resumeObservation, { signal: controller.signal });
    window.addEventListener('online', resumeObservation, { signal: controller.signal });
    void refreshAutoSync();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  });

  $effect(() => {
    if (!connected || sessionEnding) return;
    const controller = new AbortController();
    const interval = 15_000;
    const activityEvents = ['pointerdown', 'click', 'keydown', 'input', 'wheel'];
    let lastActivity = -Infinity;
    let lastSent = -Infinity;
    let pending = false;
    let sending = false;
    let timer: number | undefined;

    function scheduleRenewal() {
      if (!pending || sending || timer !== undefined || controller.signal.aborted) return;
      const wait = Math.max(0, lastSent + interval - performance.now());
      timer = window.setTimeout(sendRenewal, wait);
    }

    async function sendRenewal() {
      timer = undefined;
      pending = false;
      const now = performance.now();
      // Discard old activity if the browser suspended the tab before the timer ran.
      if (controller.signal.aborted || now - lastActivity > 2 * interval) return;
      lastSent = now;
      sending = true;
      try {
        if (!await renewSession(controller.signal) && !controller.signal.aborted) expireSession();
      } catch {
        // A later interaction can retry after a temporary connection failure.
      } finally {
        sending = false;
        scheduleRenewal();
      }
    }

    function recordActivity(event: Event) {
      if (!event.isTrusted || document.visibilityState !== 'visible') return;
      if (endSessionControl && event.composedPath().includes(endSessionControl)) return;
      lastActivity = performance.now();
      pending = true;
      scheduleRenewal();
    }

    for (const type of activityEvents) {
      window.addEventListener(type, recordActivity, { capture: true, passive: true, signal: controller.signal });
    }
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  });

  function expireSession() {
    connected = false;
    error = feedback('ui:app.sessionExpired');
  }

  function selectTheme(value: string) {
    if (value !== 'light' && value !== 'dark' && value !== 'system') return;
    theme = value;
    // Keep the appearance preference across local server ports.
    document.cookie = `${themeCookie}${value}; Path=/; SameSite=Strict; Max-Age=31536000`;
  }

  function readPage(): View {
    const [route, query] = location.hash.replace(/^#\/?/, '').split('?', 2);
    routeParams = new URLSearchParams(query);
    if (route === 'updates') return 'environment';
    if (route === 'discovery' || route === 'git-work') return 'projects';
    return navigation.find(item => item.id === route)?.id ?? 'overview';
  }

  async function refreshDiagnostics() {
    if (diagnosticsRequest) return;
    const controller = new AbortController();
    const { signal } = controller;
    diagnosticsRequest = controller;
    diagnosticsLoading = true;
    diagnosticsError = '';
    toolPrefsError = '';
    await Promise.all([
      command<Doctor>('doctor', {}, undefined, 'execute', signal).then(result => {
        if (!signal.aborted) doctor = result;
      }).catch(cause => {
        if (!signal.aborted) diagnosticsError = feedback('ui:app.diagnosticsError', cause);
      }),
      readToolPreferences(signal).then(result => {
        if (!signal.aborted) toolPreferences = result;
      }).catch(cause => {
        if (!signal.aborted) toolPrefsError = feedback('ui:app.diagnosticsError', cause);
      })
    ]);
    if (!signal.aborted) {
      diagnosticsRequest = undefined;
      diagnosticsLoading = false;
    }
  }

  async function updateToolPreference(update: { terminal?: string; editor?: string }) {
    if (savingTools) return;
    savingTools = true;
    toolPrefsError = '';
    try {
      toolPreferences = await saveToolPreferences(update);
      toasts.completed('tool.preferences');
    } catch (cause) {
      toolPrefsError = feedback('ui:app.toolPreferencesError', cause);
    } finally {
      savingTools = false;
    }
  }

  function handleRefreshWorkbench() {
    if (refreshingWorkbench) return;
    refreshingWorkbench = true;
    refreshWorkbench();
    toasts.completed('workbench.refresh');
    setTimeout(() => { refreshingWorkbench = false; }, 500);
  }

  async function copyDirectoryPath(path: string) {
    try {
      await navigator.clipboard.writeText(path);
      toasts.completed('path.copy');
    } catch {}
  }

  async function endSession() {
    sessionError = '';
    sessionEnding = true;
    try { await disconnect(); jobNotices.set([]); connected = false; ended = true; availableVersion = null; }
    catch (cause) { sessionError = feedback('ui:app.endSessionError', cause); }
    finally { sessionEnding = false; }
  }

  onMount(() => {
    const disconnectTranslations = import.meta.hot ? connectDev(translationStore, {
      catalogSource,
      onDiagnostic: ({ message, diagnostics }) => {
        if (message) console.warn('Saylo catalogs:', message, diagnostics);
      }
    }) : undefined;
    let disposed = false;
    let generation = 0;
    async function boot() {
      const attempt = ++generation;
      busy = true;
      error = '';
      sessionError = '';
      ended = false;
      try {
        const instance = await connect();
        const nextVersion = await command<Version>('version');
        if (disposed || attempt !== generation) return;
        if (nextVersion.version !== build) {
          error = feedback('ui:app.versionMismatch');
          return;
        }
        version = nextVersion;
        doctor = null;
        toolPreferences = null;
        sessionInstance = instance;
        connected = true;
      } catch (cause) { if (!disposed && attempt === generation) error = feedback('ui:app.connectionError', cause); }
      finally { if (!disposed && attempt === generation) busy = false; }
    }
    const onHash = async () => {
      if (location.hash.startsWith('#bootstrap=')) {
        section = 'overview';
        routeParams = new URLSearchParams();
        void boot();
        return;
      }
      const next = readPage();
      if (next === section) return;
      scrollPositions.set(section, window.scrollY);
      section = next;
      await tick();
      if (disposed) return;
      const savedScroll = routeParams.size > 0 ? 0 : (scrollPositions.get(next) ?? 0);
      window.scrollTo(0, savedScroll);
      main?.focus({ preventScroll: true });
    };
    const onGlobalKey = async (event: KeyboardEvent) => {
      if (!connected || event.altKey) return;
      const target = event.target as HTMLElement | null;
      const editingText = Boolean(target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.tagName === 'SELECT' || target.isContentEditable));
      const isPalette = (event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'k';
      const isSlash = !event.ctrlKey && !event.metaKey && event.key === '/' && !editingText;
      if (!isPalette && !isSlash) return;
      event.preventDefault();
      if (section !== 'projects') {
        location.hash = '/projects';
        await tick();
      }
      const searchBox = document.querySelector<HTMLInputElement>('#projects input[type="search"]');
      searchBox?.focus();
      searchBox?.select();
    };
    window.addEventListener('hashchange', onHash);
    window.addEventListener('keydown', onGlobalKey);
    const onSystemTheme = (event: MediaQueryListEvent) => { systemDark = event.matches; };
    systemTheme.addEventListener('change', onSystemTheme);
    systemDark = systemTheme.matches;
    if (!location.hash.startsWith('#bootstrap=')) section = readPage();
    void boot();
    return () => {
      disposed = true;
      window.removeEventListener('hashchange', onHash);
      window.removeEventListener('keydown', onGlobalKey);
      systemTheme.removeEventListener('change', onSystemTheme);
      disconnectTranslations?.();
    };
  });
</script>

{#snippet loadingView()}
  <p role="status">{$i18n.t('ui:discovery.working')}</p>
{/snippet}

{#snippet failedView()}
  <p class="error" role="alert">{$i18n.t('ui:app.viewLoadError')}</p>
{/snippet}

<svelte:head><title>{$i18n.t('ui:app.pageTitle')}</title></svelte:head>

<div class="app-shell">
  <aside class="sidebar" aria-label={$i18n.t('ui:app.sidebarLabel')}>
    <a class="brand" href="#/overview" aria-label={$i18n.t('ui:app.overviewLabel')}><img src="/favicon.svg" alt="" /><span>warigari<span class="brand-dot">.</span></span></a>
    <nav aria-label={$i18n.t('ui:app.navigationLabel')}>
      <div class="nav-links">
        {#each navigation as item (item.id)}
          <a href={`#/${item.id}`} aria-current={section === item.id ? 'page' : undefined}
            aria-describedby={item.id === 'catalog-sync' && syncNavDescription ? 'catalog-sync-nav-description' : undefined}>
            <item.icon class="nav-icon" size={iconSize} aria-hidden="true" />
            <span>{$i18n.t(item.label)}</span>
            {#if item.id === 'catalog-sync' && (syncBadgeCount > 0 || syncAlert)}
              <span class="nav-badge" class:nav-badge-alert={syncAlert} aria-hidden="true">{syncAlert ? '!' : syncBadgeCount}</span>
            {/if}
          </a>
          {#if item.id === 'catalog-sync' && syncNavDescription}
            <span id="catalog-sync-nav-description" hidden>{syncNavDescription}</span>
          {/if}
        {/each}
      </div>
      <div class="toolbar-picker mobile-menu">
        <Menu class="picker-icon" size={16} aria-hidden="true" />
        <select aria-label={$i18n.t('ui:app.navigationLabel')} value={section}
          onchange={event => { location.hash = `/${event.currentTarget.value}`; }}>
          {#each navigation as item (item.id)}
            <option value={item.id}>{$i18n.t(item.label)}</option>
          {/each}
        </select>
        <ChevronDown class="picker-chevron" size={14} aria-hidden="true" />
      </div>
    </nav>
  </aside>

  <div class="main-shell">
    <header class="topbar">
      <div class="topbar-inner">
        <h1 id="view-title">{$i18n.t(currentPage.label)}</h1>
        <div class="topbar-controls">
          <span class="connection" class:online={connected}><span aria-hidden="true"></span>{connected ? $i18n.t('ui:app.connected') : busy ? $i18n.t('ui:app.connecting') : $i18n.t('ui:app.disconnected')}</span>
          {#if connected}
            <button class="refresh-button" class:refreshing={refreshingWorkbench} onclick={handleRefreshWorkbench} disabled={refreshingWorkbench}>
              <RefreshCw size={16} aria-hidden="true" />
              {$i18n.t('ui:app.refresh')}
            </button>
          {/if}
          <div class="toolbar-picker appearance-picker">
            <SunMoon class="picker-icon" size={16} aria-hidden="true" />
            <select aria-label={$i18n.t('ui:app.appearance')} value={theme} onchange={event => selectTheme(event.currentTarget.value)}>
              {#each themeOptions as option (option.value)}
                <option value={option.value}>{$i18n.t(option.label)}</option>
              {/each}
            </select>
            <ChevronDown class="picker-chevron" size={14} aria-hidden="true" />
          </div>
          <div class="toolbar-picker">
            <select aria-label={$i18n.t('ui:app.language')} value={$i18n.locale} onchange={async event => {
              const picker = event.currentTarget;
              await selectLanguage(picker.value);
              picker.value = translationStore.getSnapshot().locale;
            }}>
              {#each languages as language (language.locale)}
                <option value={language.locale} lang={language.locale}>{language.label}</option>
              {/each}
            </select>
            <ChevronDown class="picker-chevron" size={14} aria-hidden="true" />
          </div>
        </div>
      </div>
    </header>
    {#if connected}<Toasts />{/if}
    <main bind:this={main} class="workbench-content" tabindex="-1" aria-labelledby="view-title">
      {#if connected && $jobNotices.length}
        <details class="job-monitor" open>
          <summary aria-live="polite">{$i18n.t('ui:app.history')} · {$i18n.t('ui:label.running')} ({$jobNotices.filter(j => j.state === 'running').length})</summary>
          {#each $jobNotices as job (job.id)}
            <p><code>{job.command}</code> · {$i18n.t(`ui:label.${job.state}`)} · <small>{job.id}</small></p>
          {/each}
          <a href="#/history">{$i18n.t('ui:app.history')}</a>
        </details>
      {/if}
      {#if ended}
        <section class="notice" role="status"><h2>{$i18n.t('ui:app.sessionEnded')}</h2><p>{$i18n.t('ui:app.restartPrefix')} <code>wrgr ui</code> {$i18n.t('ui:app.restartSuffix')}</p></section>
      {:else if error && !connected}
        <section class="notice" role="alert">
          <h2>{$i18n.t('ui:app.connectTitle')}</h2>
          <p>{renderFeedback($i18n, error)}</p>
          <button type="button" onclick={() => location.reload()}>{$i18n.t('ui:app.reconnect')}</button>
          <p>{$i18n.t('ui:app.runPrefix')} <code>wrgr ui</code>{$i18n.t('ui:app.runAlternative')} <code>wrgr ui --no-open</code>.</p>
        </section>
      {:else if busy && !version}
        <section class="notice" role="status"><p>{$i18n.t('ui:app.connectingWorkbench')}</p></section>
      {:else if version && connected}
        {#if availableVersion && section !== 'environment'}
          <div class="notice" role="status">
            <a href="#/environment">{$i18n.t('ui:updates.availableBanner', { latestVersion: availableVersion })}</a>
          </div>
        {/if}
        {#if section === 'setup'}
          {#await import('./Setup.svelte') then { default: Setup }}
            <Setup {listing} />
          {:catch}
            <p role="alert">{$i18n.t('ui:health.failed')}</p>
          {/await}
        {/if}
        <div id="overview" hidden={section !== 'overview'}><Overview updateWorkspace={routeParams.get('update')} visible={section === 'overview'} {listing} {syncStatus} {autoSync} /></div>
        <div id="workspaces" hidden={section !== 'workspaces'}><Workspaces bind:this={workspacePanel} bind:listing active={section === 'workspaces'} /></div>
        <div id="projects" hidden={section !== 'projects'}><Projects active={section === 'projects'} {listing} {requestedWorkspaceId} {requestedRepository} onchanged={() => workspacePanel?.refresh(false) ?? Promise.resolve()} /></div>
        {#if visited.has('catalog-sync')}
          <div hidden={section !== 'catalog-sync'}>
            {#await import('./Sync.svelte')}
              {@render loadingView()}
            {:then { default: Sync }}
              <Sync updateWorkspace={routeParams.get('update')} bind:status={syncStatus} {listing} {autoSync} targetWorkspaceId={syncWorkspaceId} targetTask={syncTask} {restoring} {offlineRestore} active={section === 'catalog-sync'} />
            {:catch}
              {@render failedView()}
            {/await}
          </div>
        {/if}
        {#if section === 'vault'}
          {#await import('./Vault.svelte')}
            {@render loadingView()}
          {:then { default: Vault }}
            <Vault />
          {:catch}
            {@render failedView()}
          {/await}
        {/if}
        {#if visited.has('history')}
          <div id="history" hidden={section !== 'history'}>
            {#await import('./Recovery.svelte')}
              {@render loadingView()}
            {:then { default: Recovery }}
              <Recovery active={section === 'history'} requestedOperation={section === 'history' ? routeParams.get('operation') : null}
                showBackups={section === 'history' && routeParams.has('backups')} />
            {:catch}
              {@render failedView()}
            {/await}
          </div>
        {/if}
        {#if visited.has('github')}
          <div id="github" hidden={section !== 'github'}>
            {#await import('./GitHub.svelte')}
              {@render loadingView()}
            {:then { default: GitHub }}
              <GitHub active={section === 'github'} />
            {:catch}
              {@render failedView()}
            {/await}
          </div>
        {/if}
        <div id="environment" hidden={section !== 'environment'}>
          <Updates installed={version.version} packaged={version.packaged ?? false} archiveUpdates={version.archiveUpdates ?? false}
            implementedCommands={version.implementedCommands} bind:availableVersion />
          <RuntimeStatus active={section === 'environment'} {autoSync} runningVersion={version.version} />
          {#if toolPreferences}
            <section aria-labelledby="preferred-tools-title">
              <div class="section-heading diagnostics-heading">
                <h2 id="preferred-tools-title">{$i18n.t('ui:app.preferredTools')}</h2>
              </div>
              <p class="section-copy">{$i18n.t('ui:app.preferredToolsHint')}</p>
              {#if toolPrefsError}<p class="error" role="alert">{renderFeedback($i18n, toolPrefsError)}</p>{/if}
              <div class="tool-preference-fields">
                <label class="form-field">
                  <span>{$i18n.t('ui:app.preferredEditor')}</span>
                  <select value={toolPreferences.editor} disabled={savingTools || diagnosticsLoading}
                    onchange={event => updateToolPreference({ editor: event.currentTarget.value })}>
                    {#each toolPreferences.editors as option (option.id)}
                      <option value={option.id}>
                        {option.id === 'auto'
                          ? $i18n.t('ui:app.toolAuto')
                          : option.available
                            ? option.label
                            : $i18n.t('ui:app.toolUnavailable', { name: option.label })}
                      </option>
                    {/each}
                  </select>
                </label>
                <label class="form-field">
                  <span>{$i18n.t('ui:app.preferredTerminal')}</span>
                  <select value={toolPreferences.terminal} disabled={savingTools || diagnosticsLoading}
                    onchange={event => updateToolPreference({ terminal: event.currentTarget.value })}>
                    {#each toolPreferences.terminals as option (option.id)}
                      <option value={option.id}>
                        {option.id === 'auto'
                          ? $i18n.t('ui:app.toolAuto')
                          : option.available
                            ? option.label
                            : $i18n.t('ui:app.toolUnavailable', { name: option.label })}
                      </option>
                    {/each}
                  </select>
                </label>
              </div>
            </section>
          {/if}
          <div class="diagnostics-overview">
            <section aria-labelledby="environment-title">
              <div class="section-heading diagnostics-heading">
                <h2 id="environment-title">{$i18n.t('ui:app.localTools')}</h2>
                <button onclick={refreshDiagnostics} disabled={diagnosticsLoading}>{diagnosticsLoading ? $i18n.t('ui:app.checking') : $i18n.t('ui:app.refreshDiagnostics')}</button>
              </div>
              <p class="runtime-meta">{$i18n.t('ui:app.runtime')} <strong>{version.platform} / {version.architecture}</strong></p>
              <p class="section-copy">{$i18n.t('ui:app.diagnosticsHint')}</p>
              {#if diagnosticsError}<p class="error" role="alert">{renderFeedback($i18n, diagnosticsError)}</p>{/if}
              {#if !toolPreferences && toolPrefsError}<p class="error" role="alert">{renderFeedback($i18n, toolPrefsError)}</p>{/if}
              {#if doctor}
                <ul class="checks">
                  {#each doctor.checks.filter(check => !directoryNames.has(check.name)) as check (check.name)}
                    {@const tool = diagnosticTools.get(check.name)}
                    {@const Icon = tool?.icon ?? Wrench}
                    <li>
                      <div class="tool-icon"><Icon size={iconSize} aria-hidden="true" /></div>
                      <div class="check-description">
                        <strong>{tool?.label ?? label($i18n.t, check.name)}</strong>
                        {#if check.status !== 'available'}
                          <p>{check.status === 'missing' ? $i18n.t('ui:app.toolMissing') : check.message}</p>
                        {/if}
                      </div>
                      <span class="check-status" class:available={check.status === 'available'}>{label($i18n.t, check.status)}</span>
                    </li>
                  {/each}
                </ul>
              {/if}
            </section>
            {#if doctor}
              <section class="diagnostics-paths" aria-labelledby="diagnostics-paths-title">
                <div class="section-heading diagnostics-heading">
                  <h2 id="diagnostics-paths-title">{$i18n.t('ui:app.appDirectories')}</h2>
                </div>
                <dl class="diagnostics-path-list">
                  {#each directoryNames as name (name)}
                    {@const path = doctor.directories[name]}
                    <div>
                      <dt>{label($i18n.t, name)}</dt>
                      <dd class:directory-unavailable={!path}>
                        <span class="root-path">{path || label($i18n.t, 'unavailable')}</span>
                        {#if path}
                          <button type="button" class="inline-copy" onclick={() => copyDirectoryPath(path)}>{$i18n.t('ui:workspaces.copyPath')}</button>
                        {/if}
                      </dd>
                      {#each doctor.checks.filter(check => check.name === name) as issue}
                        <dd class="directory-note">{issue.message}</dd>
                      {/each}
                    </div>
                  {/each}
                </dl>
              </section>
            {/if}
          </div>
        </div>
      {/if}
      {#if connected}
        {#if sessionError}<p class="error" role="alert">{renderFeedback($i18n, sessionError)}</p>{/if}
        <footer><button class="text-button" bind:this={endSessionControl} onclick={endSession} disabled={sessionEnding}>{$i18n.t('ui:app.endSession')}</button></footer>
      {/if}
    </main>
  </div>
</div>
