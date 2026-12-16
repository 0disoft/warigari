<script lang="ts">
  import { onDestroy } from 'svelte';
  import { accessRepositoryFolder, commandOutcome } from './api';
  import { i18n } from './i18n';
  import ProjectToolEvidence, { type ProjectEnvironment } from './ProjectToolEvidence.svelte';

  type Report = {
    readiness: {
      projects: {id: string; path: string; environment?: ProjectEnvironment}[];
      credentials: {name: string; state: 'available' | 'missing' | 'unavailable' | 'locked'}[];
    };
    groups: {tool: string; requirements: string[]; projects: string[]}[];
    actions: {tool: string; version?: string; executable?: string; state: 'available' | 'managed' | 'install' | 'manual' | 'conflict' | 'failed'}[];
    checks: {repositoryId: string; expected?: string; head?: string; dirty?: boolean;
      issues: ('checkout' | 'path' | 'identity' | 'git' | 'commit' | 'runtime' | 'credential')[]}[];
    manager?: string; destination?: string; review?: string; ready: number;
  };
  let { workspaceId, repositoryIds, profileId, disabled = false }: {
    workspaceId: string; repositoryIds?: string[]; profileId?: string; disabled?: boolean;
  } = $props();
  let names = $state('');
  let versions = $state('');
  let report = $state<Report>();
  let approval = $state('');
  let error = $state('');
  let busy = $state(false);
  let issuesOnly = $state(false);
  const projects = $derived(new Map(report?.readiness.projects.map(p => [p.id, p])));
  const controller = new AbortController();
  onDestroy(() => controller.abort());
  const split = (value: string) => [...new Set(value.split(/[\s,]+/).filter(Boolean))];

  function clear() {
    approval = '';
    report = undefined;
    error = '';
  }

  async function run(action: 'plan' | 'verify' | 'apply') {
    const review = approval;
    clear();
    busy = true;
    try {
      const result = await commandOutcome<Report>('environment.' + action, {
        repositoryIds, profileId,
        credentialNames: split(names).length ? split(names) : undefined,
        versions: split(versions).length ? split(versions) : undefined,
        review: action === 'apply' ? review : undefined
      }, workspaceId, 'execute', controller.signal);
      report = result.data ?? undefined;
      if (!result.ok) error = result.errors.map(e => e.message).join(' ');
      else if (action === 'plan' && report?.actions.some(a => a.state === 'install')) approval = report.review ?? '';
    } catch (cause) {
      error = cause instanceof Error ? cause.message : String(cause);
    } finally {
      busy = false;
    }
  }

  async function editor(id: string) {
    try { await accessRepositoryFolder(workspaceId, id, 'editor'); }
    catch (cause) { error = cause instanceof Error ? cause.message : String(cause); }
  }

  function download() {
    const link = document.createElement('a');
    link.href = URL.createObjectURL(new Blob([JSON.stringify(report, null, 2)], { type: 'application/json' }));
    link.download = 'warigari-environment.json';
    link.click();
    setTimeout(() => URL.revokeObjectURL(link.href), 1000);
  }
</script>

<details class="environment-panel">
  <summary>{$i18n.t('ui:environment.title')}</summary>
  <fieldset disabled={busy || disabled}>
    <label>{$i18n.t('ui:readiness.credentials')}<input bind:value={names} oninput={clear} /></label>
    <label>{$i18n.t('ui:environment.versions')}<input bind:value={versions} oninput={clear} placeholder="node@22.14.0" /></label>
    <button type="button" onclick={() => run('verify')}>{$i18n.t('ui:environment.verify')}</button>
    <button type="button" onclick={() => run('plan')}>{$i18n.t('ui:environment.plan')}</button>
  </fieldset>
  {#if busy}<progress></progress>{/if}
  {#if error}<p role="alert" class="error">{error}</p>{/if}
  {#if report}
    <strong>{$i18n.t('ui:environment.ready')} {report.ready} / {report.checks.length}</strong>
    <button type="button" onclick={download}>{$i18n.t('ui:environment.download')}</button>
    {#each report.readiness.credentials as entry}
      <p><code>{entry.name}</code> · {$i18n.t(`ui:readiness.credential.${entry.state}`)}</p>
    {/each}
    {#each report.actions as action, index}
      {@const group = report.groups[index]}
      <p><strong>{action.tool}</strong> {group?.requirements.join(', ')} · {group?.projects.map(id => projects.get(id)?.path ?? id).join(', ')} · {$i18n.t(`ui:environment.${action.state}`)}
        <code>{action.version ?? ''} {action.executable ?? ''}</code></p>
    {/each}
    {#if report.actions.some(a => a.state === 'install' || a.state === 'manual')}
      <p>{$i18n.t('ui:environment.isolation')}</p>
      {#if report.manager}<code>{report.manager} → {report.destination}</code>{/if}
    {/if}
    {#if approval}
      <button type="button" disabled={disabled || busy} onclick={() => run('apply')}>{$i18n.t('ui:environment.apply')}</button>
    {/if}
    <label><input type="checkbox" bind:checked={issuesOnly} />{$i18n.t('ui:environment.issuesOnly')} ({report.checks.filter(c => c.issues.length).length})</label>
    {#each report.checks.filter(c => !issuesOnly || c.issues.length) as check}
      {@const project = projects.get(check.repositoryId)}
      <details open={check.issues.length > 0}>
        <summary>{project?.path ?? check.repositoryId} · {check.issues.length ? check.issues.map(key => $i18n.t(`ui:environment.${key}`)).join(' · ') : $i18n.t('ui:environment.ready')}</summary>
        {#if check.expected}<p>Pin <code>{check.expected}</code></p>{/if}
        {#if check.head}<p>HEAD <code>{check.head}</code></p>{/if}
        {#if check.dirty}<p>{$i18n.t('ui:rehearsal.dirty')}</p>{/if}
        {#if project?.environment}
          <ProjectToolEvidence environment={project.environment} />
          {#if project.environment.sources.some(s => s.path.endsWith('devcontainer.json') && s.state === 'present')}
            <p>{$i18n.t('ui:environment.container')}</p>
            <button type="button" disabled={disabled || busy} onclick={() => editor(check.repositoryId)}>{$i18n.t('ui:projectTree.openEditor')}</button>
          {/if}
        {/if}
      </details>
    {/each}
  {/if}
</details>

<style>
  .environment-panel { margin-block: 1rem; overflow-wrap: anywhere; }
  fieldset { display: flex; flex-wrap: wrap; gap: .75rem; align-items: end; border: 0; padding: .75rem 0; min-width: 0; }
  label { display: grid; gap: .25rem; max-width: 100%; }
  input { min-width: 0; }
  details details { margin-block: .5rem; }
</style>
