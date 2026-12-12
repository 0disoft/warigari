<script lang="ts">
  import { onDestroy } from 'svelte';
  import { command, rehearseBundle, type RehearsalOptions, type Workspace, type WorkspaceBundleReview } from './api';
  import { i18n } from './i18n';
  import ProjectToolEvidence, { type ProjectEnvironment } from './ProjectToolEvidence.svelte';
  import { feedback, renderFeedback, type Feedback } from './ui-text';

  type Project = {
    repositoryId: string;
    path: string;
    action: 'clone' | 'link' | 'reuse' | 'review';
    reason?: string;
    problem?: { message: string };
    checkout?: string;
    branch?: string;
    dirty?: boolean;
    requiredRevision?: string;
    remote?: string;
    remoteAccess: 'not-checked' | 'no-remote' | 'readable' | 'authentication-required' | 'connection-failed' | 'tool-missing' | 'unknown';
    transport: 'https' | 'ssh';
    environment?: ProjectEnvironment;
  };

  type Report = {
    workspaceId: string;
    workspaceName: string;
    root?: string;
    rootState: 'available' | 'unlinked' | 'unavailable';
    scanComplete: boolean | null;
    tools: Record<string, 'available' | 'missing'>;
    projects: Project[];
    remoteProgress?: { total: number; checked: number; failed: number; nextCursor?: string; retryCursor?: string };
    credentials: { name: string; state: 'available' | 'missing' | 'unavailable' | 'locked' }[];
    import?: WorkspaceBundleReview;
  };

  let { workspaces, onimport }: { workspaces: Workspace[]; onimport: (source: File) => void } = $props();
  let source = $state('');
  let file = $state<File>();
  let root = $state('');
  let names = $state('');
  let checkRemotes = $state(false);
  let transport = $state<'' | 'https' | 'ssh'>('');
  let result = $state<{ report: Report; bundle?: File; alternate: boolean; options: RehearsalOptions }>();
  let error = $state<Feedback>('');
  let active = $state<AbortController>();
  const workspace = $derived(workspaces.find(item => item.id === source));
  const bundleSelected = $derived(source === 'bundle' || !workspaces.length);

  function resume(cursor: string, all = false) {
    if (result) void runChecks(result.options, result.bundle, result.report.workspaceId, cursor, all);
  }

  onDestroy(() => active?.abort());

  async function rehearse(event: SubmitEvent) {
    event.preventDefault();
    if (active || (bundleSelected ? !file : !workspace)) return;
    error = '';
    result = undefined;
    const options: RehearsalOptions = {
      root: root.trim() || undefined,
      credentialNames: [...new Set(names.split(/[\s,]+/).filter(Boolean))],
      checkRemotes,
      transport: transport || undefined
    };
    await runChecks(options, bundleSelected ? file : undefined, workspace?.id);
  }

  async function runChecks(options: RehearsalOptions, bundle?: File, workspaceId?: string, cursor?: string, all = false) {
    if (active) return;
    const controller = new AbortController();
    active = controller;
    error = '';
    try {
      do {
        const request = { ...options, remoteCursor: cursor };
        const report = bundle
          ? await rehearseBundle<Report>(bundle, request, controller.signal)
          : await command<Report>('workspace.rehearse', {
              ...request, credentialNames: options.credentialNames?.length ? options.credentialNames : undefined
            }, workspaceId, 'execute', controller.signal);
        if (controller.signal.aborted) return;
        if (cursor && result) {
          const previous = new Map(result.report.projects.map(row => [row.repositoryId, row.remoteAccess]));
          for (const project of report.projects) {
            if (project.remoteAccess === 'not-checked') {
              project.remoteAccess = previous.get(project.repositoryId) ?? 'not-checked';
            }
          }
        }
        const linked = workspaces.find(item => item.id === report.workspaceId);
        result = { report, bundle, options, alternate: report.root !== linked?.root };
        cursor = report.remoteProgress?.nextCursor;
      } while (all && cursor && !controller.signal.aborted);
    } catch (cause) {
      if (!controller.signal.aborted) error = feedback('ui:rehearsal.error', cause);
    } finally {
      if (active === controller) active = undefined;
    }
  }
</script>

<details class="preview rehearsal">
  <summary>{$i18n.t('ui:rehearsal.title')}</summary>
  <form onsubmit={rehearse}>
    {#if workspaces.length}
      <label class="form-field">
        <span>{$i18n.t('ui:rehearsal.source')}</span>
        <select bind:value={source} required disabled={!!active}>
          <option value="" disabled>{$i18n.t('ui:rehearsal.chooseSource')}</option>
          {#each workspaces as item (item.id)}
            <option value={item.id}>{item.name}</option>
          {/each}
          <option value="bundle">{$i18n.t('ui:rehearsal.bundle')}</option>
        </select>
      </label>
    {/if}
    {#if bundleSelected}
      <label class="form-field">
        <span>{$i18n.t('ui:rehearsal.bundle')}</span>
        <input type="file" accept=".json,application/json" required disabled={!!active}
          onchange={event => file = event.currentTarget.files?.[0]} />
      </label>
    {/if}
    <label class="form-field">
      <span>{$i18n.t('ui:rehearsal.root')}</span>
      <input bind:value={root} maxlength="4096" placeholder={workspace?.root || undefined} disabled={!!active} />
    </label>
    <label class="form-field">
      <span>{$i18n.t('ui:readiness.credentials')}</span>
      <input bind:value={names} maxlength="2080" autocomplete="off" spellcheck="false" disabled={!!active} />
    </label>
    <p>{$i18n.t('ui:readiness.namesOnly')}</p>
    <label>
      <input type="checkbox" bind:checked={checkRemotes} disabled={!!active} />
      {$i18n.t('ui:rehearsal.remoteOptIn')}
    </label>
    {#if checkRemotes}
      <label class="form-field">
        <span>{$i18n.t('ui:readiness.remoteTransport')}</span>
        <select bind:value={transport} disabled={!!active}>
          <option value="">{$i18n.t('ui:rehearsal.transportDefault')}</option>
          <option value="https">HTTPS</option>
          <option value="ssh">SSH</option>
        </select>
      </label>
    {/if}
    <div class="workspace-actions">
      <button class="primary-button" disabled={!!active || (bundleSelected ? !file : !workspace)}>{$i18n.t('ui:rehearsal.run')}</button>
      {#if active}
        <button type="button" onclick={() => active?.abort()}>{$i18n.t('ui:sync.stopCurrent')}</button>
      {/if}
    </div>
  </form>
  {#if error}<p class="error" role="alert">{renderFeedback($i18n, error)}</p>{/if}
  {#if result}
    {@const report = result.report}
    <section aria-label={$i18n.t('ui:rehearsal.result')}>
      <h3>{report.workspaceName}</h3>
      <p>{$i18n.t(`ui:readiness.root.${report.rootState}`)} {#if report.root}<code>{report.root}</code>{/if}</p>
      {#if report.scanComplete === false}<p>{$i18n.t('ui:rehearsal.partialScan')}</p>{/if}
      <ul class="checks">
        {#each Object.entries(report.tools) as [tool, state] (tool)}
          <li><code>{tool}</code> · {$i18n.t(`ui:readiness.tool.${state}`)}</li>
        {/each}
        {#each report.credentials as credential (credential.name)}
          <li><code>{credential.name}</code> · {$i18n.t(`ui:readiness.credential.${credential.state}`)}</li>
        {/each}
      </ul>
      {#if report.import}
        <p>{$i18n.t('ui:transfer.counts', { categories: report.import.categories, repositories: report.import.repositories })}</p>
        <p>{$i18n.t('ui:bundle.counts', { pins: report.import.pins, mappings: report.import.mappings })}</p>
        {#each report.import.conflicts as conflict}
          <p class="error"><code>{conflict.path}</code> · {$i18n.t('ui:rehearsal.importConflict')}</p>
        {/each}
      {/if}
      {#if report.remoteProgress}
        {@const progress = report.remoteProgress}
        <p role="status">{$i18n.t('ui:rehearsal.progress', { checked: progress.checked, total: progress.total, failed: progress.failed })}</p>
        <div class="workspace-actions">
          {#if progress.nextCursor}
            {@const cursor = progress.nextCursor}
            <button disabled={!!active} onclick={() => resume(cursor)}>{$i18n.t('ui:rehearsal.next')}</button>
            <button disabled={!!active} onclick={() => resume(cursor, true)}>{$i18n.t('ui:rehearsal.all')}</button>
          {:else if progress.retryCursor}
            {@const retry = progress.retryCursor}
            <button disabled={!!active} onclick={() => resume(retry, true)}>{$i18n.t('ui:rehearsal.retry')}</button>
          {/if}
        </div>
      {/if}
      <ul class="rehearsal-projects">
        {#each report.projects as project (project.repositoryId)}
          <li>
            <strong>{project.path}</strong> · {$i18n.t(`ui:rehearsal.action.${project.action}`)}
            {#if project.checkout}
              <p><code>{project.checkout}</code>{#if project.branch} · <code>{project.branch}</code>{/if}
                {#if project.dirty} · {$i18n.t('ui:rehearsal.dirty')}{/if}</p>
            {/if}
            {#if project.requiredRevision}
              <p>{$i18n.t('ui:rehearsal.pin')} <code>{project.requiredRevision}</code></p>
            {/if}
            {#if project.reason === 'pinned-revision'}<p>{$i18n.t('ui:rehearsal.pinReview')}</p>{/if}
            {#if project.problem}<p class="error">{project.problem.message}</p>{/if}
            <p>{#if project.remote}<code>{project.remote}</code> ({project.transport.toUpperCase()}) · {/if}
              {$i18n.t(project.remoteAccess === 'not-checked' ? 'ui:readiness.remoteUnverified' : `ui:readiness.remote.${project.remoteAccess}`)}
            </p>
            {#if project.environment}<ProjectToolEvidence environment={project.environment} />{/if}
          </li>
        {/each}
      </ul>
      {#if result.bundle}
        {@const reviewed = result.bundle}
        <button type="button" onclick={() => onimport(reviewed)}>{$i18n.t('ui:rehearsal.continueImport')}</button>
      {:else if result.alternate || report.rootState !== 'available'}
        <a href="#/workspaces">{$i18n.t('ui:readiness.checkRoot')}</a>
      {:else}
        <a href={'#/catalog-sync?restore&' + new URLSearchParams({ workspace: report.workspaceId })}>{$i18n.t('ui:readiness.reviewCheckout')}</a>
      {/if}
    </section>
  {/if}
</details>

<style>
  form { display: grid; gap: .65rem; max-width: 40rem; }
  .rehearsal { margin-block: 1rem; }
  section { margin-top: 1rem; }
  .checks { display: flex; gap: 1rem; flex-wrap: wrap; padding-left: 1.2rem; }
  .rehearsal-projects { padding-left: 1.2rem; }
  .rehearsal-projects > li { margin-block: .5rem; overflow-wrap: anywhere; }
</style>
