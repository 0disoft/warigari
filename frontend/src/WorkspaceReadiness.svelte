<script lang="ts">
  import { command } from './api';
  import { feedback, renderFeedback, type Feedback } from './ui-text';
  import { i18n } from './i18n';

  type ProjectEnvironment = {
    state: 'inspected' | 'unavailable';
    sources: {path: string; state: 'declared' | 'empty' | 'review' | 'present' | 'unavailable';
      tools: {name: string; versions: string[]; command: 'found' | 'missing' | 'unverified';
        versionCheck?: {state: 'match' | 'mismatch' | 'missing' | 'review'; installed?: string}}[]}[];
  };
  type Report = {
    root: 'available' | 'unlinked' | 'unavailable';
    tools: Record<'git' | 'gh' | 'ssh', 'available' | 'missing'>;
    projects: {id: string; path: string; state: 'ready' | 'catalog-missing' | 'root-unavailable' | 'tool-missing' | 'checkout-review'; environment?: ProjectEnvironment}[];
    credentials: {name: string; state: 'available' | 'missing' | 'unavailable' | 'locked'}[];
  };
  type RemoteResult = {
    repositoryId: string;
    state: 'readable' | 'authentication-required' | 'connection-failed' | 'no-remote' | 'tool-missing' | 'unknown';
    observedAt: string;
    problem?: { message: string };
  };
  let { workspaceId, disabled = false, onreview }: {
    workspaceId: string;
    disabled?: boolean;
    onreview?: () => void;
  } = $props();
  let names = $state('');
  let projectTools = $state(false);
  let projectToolVersions = $state(false);
  let busy = $state(false);
  let report = $state<Report | null>(null);
  let error = $state<Feedback | null>(null);
  let transport = $state<'https' | 'ssh'>('https');
  let checking = $state('');
  let remote = $state<Record<string, RemoteResult>>({});
  let remoteError = $state<Feedback | null>(null);

  async function inspect(event: SubmitEvent) {
    event.preventDefault();
    const credentialNames = [...new Set(names.split(/[\s,]+/).filter(Boolean))];
    error = null;
    report = null;
    remote = {};
    remoteError = null;
    busy = true;
    try {
      report = await command<Report>('workspace.readiness', {
        ...(credentialNames.length ? { credentialNames } : {}),
        ...(projectTools ? { projectTools } : {}),
        ...(projectToolVersions ? { projectToolVersions } : {})
      }, workspaceId);
    } catch (cause) {
      error = feedback('ui:readiness.error', cause);
    } finally {
      busy = false;
    }
  }

  async function checkRemote(repositoryId: string) {
    if (checking) return;
    checking = repositoryId;
    remoteError = null;
    try {
      const result = await command<{ projects: RemoteResult[] }>('workspace.remote-access',
        { repositoryIds: [repositoryId], transport }, workspaceId);
      for (const project of result.projects) remote[project.repositoryId] = project;
    } catch (cause) {
      remoteError = feedback('ui:readiness.remoteError', cause);
    } finally {
      checking = '';
    }
  }
</script>

<details class="preview">
  <summary>{$i18n.t('ui:readiness.title')}</summary>
  <form onsubmit={inspect}>
    <label class="form-field">
      <span>{$i18n.t('ui:readiness.credentials')}</span>
      <input bind:value={names} maxlength="2080" autocomplete="off" spellcheck="false" disabled={busy} />
    </label>
    <p>{$i18n.t('ui:readiness.namesOnly')}</p>
    <label>
      <input type="checkbox" bind:checked={projectTools} disabled={busy} />
      {$i18n.t('ui:readiness.projectTools.check')}
    </label>
    <label>
      <input type="checkbox" bind:checked={projectToolVersions} disabled={busy} />
      {$i18n.t('ui:readiness.projectTools.compare')}
    </label>
    <button type="submit" disabled={disabled || busy || !!checking}>{$i18n.t('ui:readiness.check')}</button>
  </form>
  {#if error}<p role="alert" class="error">{renderFeedback($i18n, error)}</p>{/if}
  {#if report}
    <div role="status">
      <p>{$i18n.t(`ui:readiness.root.${report.root}`)}</p>
      {#each Object.entries(report.tools) as [name, state] (name)}
        <p><code>{name}</code> · {$i18n.t(`ui:readiness.tool.${state}`)}</p>
      {/each}
      {#if report.projects.length}
        <label class="form-field">
          <span>{$i18n.t('ui:readiness.remoteTransport')}</span>
          <select bind:value={transport} disabled={!!checking} onchange={() => { remote = {}; remoteError = null; }}>
            <option value="https">HTTPS</option>
            <option value="ssh">SSH</option>
          </select>
        </label>
        <ul>
          {#each report.projects as project (project.id)}
            {@const access = remote[project.id]}
            <li>
              <code>{project.path}</code> · {$i18n.t(`ui:readiness.project.${project.state}`)}
              {#if project.state === 'root-unavailable'}
                <a href={report.root === 'unlinked' ? '#/catalog-sync?' + new URLSearchParams({ workspace: workspaceId, task: 'root' }) : '#/workspaces'}>
                  {$i18n.t(report.root === 'unlinked' ? 'ui:readiness.linkRoot' : 'ui:readiness.checkRoot')}
                </a>
              {:else if project.state === 'checkout-review'}
                {#if onreview}
                  <button type="button" {disabled} onclick={onreview}>{$i18n.t('ui:readiness.reviewCheckout')}</button>
                {:else}
                  <a href={'#/catalog-sync?restore&' + new URLSearchParams({ workspace: workspaceId })}>{$i18n.t('ui:readiness.reviewCheckout')}</a>
                {/if}
              {:else if project.state === 'tool-missing'}
                <a href="#/environment">{$i18n.t('ui:readiness.checkTools')}</a>
              {/if}
              {#if project.state !== 'catalog-missing'}
                <button type="button" disabled={disabled || busy || !!checking} onclick={() => checkRemote(project.id)}>
                  {$i18n.t(checking === project.id ? 'ui:readiness.remoteChecking' : 'ui:readiness.remoteCheck')}
                </button>
              {/if}
              {#if project.environment}
                {#if project.environment.state === 'unavailable'}
                  <p>{$i18n.t('ui:readiness.projectTools.unavailable')}</p>
                {:else if !project.environment.sources.length}
                  <p>{$i18n.t('ui:readiness.projectTools.empty')}</p>
                {:else}
                  <ul>
                    {#each project.environment.sources as source (source.path)}
                      <li><code>{source.path}</code> · {$i18n.t(`ui:readiness.projectTools.source.${source.state}`)}
                        {#if source.tools.length}
                          <ul>
                            {#each source.tools as tool}
                              <li>
                                <code>{tool.name} {tool.versions.join(', ')}</code> ·
                                {#if tool.versionCheck}
                                  {$i18n.t(`ui:readiness.projectTools.version.${tool.versionCheck.state}`)}
                                  {#if tool.versionCheck.installed}<code>{tool.versionCheck.installed}</code>{/if}
                                {:else}
                                  {$i18n.t(`ui:readiness.projectTools.command.${tool.command}`)}
                                {/if}
                              </li>
                            {/each}
                          </ul>
                        {/if}
                      </li>
                    {/each}
                  </ul>
                {/if}
              {/if}
              {#if access}
                <p>{$i18n.t(`ui:readiness.remote.${access.state}`)}
                  · <time datetime={access.observedAt}>{new Date(access.observedAt).toLocaleString($i18n.locale)}</time>
                </p>
                {#if access.problem}<p class="error">{access.problem.message}</p>{/if}
              {/if}
            </li>
          {/each}
        </ul>
        {#if !Object.keys(remote).length}<p>{$i18n.t('ui:readiness.remoteUnverified')}</p>{/if}
      {:else}
        <p>{$i18n.t('ui:readiness.empty')}</p>
      {/if}
      {#if report.credentials.length}
        <ul>
          {#each report.credentials as entry (entry.name)}
            <li><code>{entry.name}</code> · {$i18n.t(`ui:readiness.credential.${entry.state}`)}</li>
          {/each}
        </ul>
      {/if}
    </div>
  {/if}
  {#if remoteError}<p role="alert" class="error">{renderFeedback($i18n, remoteError)}</p>{/if}
</details>
