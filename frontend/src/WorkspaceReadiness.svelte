<script lang="ts">
  import { command } from './api';
  import { feedback, renderFeedback, type Feedback } from './ui-text';
  import { i18n } from './i18n';

  type Report = {
    root: 'available' | 'unlinked' | 'unavailable';
    tools: Record<'git' | 'gh' | 'ssh', 'available' | 'missing'>;
    projects: {id: string; path: string; state: 'ready' | 'catalog-missing' | 'root-unavailable' | 'tool-missing' | 'checkout-review'}[];
    credentials: {name: string; state: 'available' | 'missing' | 'unavailable' | 'locked'}[];
  };
  let { workspaceId, disabled = false }: { workspaceId: string; disabled?: boolean } = $props();
  let names = $state('');
  let busy = $state(false);
  let report = $state<Report | null>(null);
  let error = $state<Feedback | null>(null);

  async function inspect(event: SubmitEvent) {
    event.preventDefault();
    const credentialNames = [...new Set(names.split(/[\s,]+/).filter(Boolean))];
    error = null;
    report = null;
    busy = true;
    try {
      report = await command<Report>('workspace.readiness', credentialNames.length ? {credentialNames} : {}, workspaceId);
    } catch (cause) {
      error = feedback('ui:readiness.error', cause);
    } finally {
      busy = false;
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
    <button type="submit" disabled={disabled || busy}>{$i18n.t('ui:readiness.check')}</button>
  </form>
  {#if error}<p role="alert" class="error">{renderFeedback($i18n, error)}</p>{/if}
  {#if report}
    <div role="status">
      <p>{$i18n.t(`ui:readiness.root.${report.root}`)}</p>
      {#each Object.entries(report.tools) as [name, state] (name)}
        <p><code>{name}</code> · {$i18n.t(`ui:readiness.tool.${state}`)}</p>
      {/each}
      {#if report.projects.length}
        <ul>
          {#each report.projects as project (project.id)}
            <li><code>{project.path}</code> · {$i18n.t(`ui:readiness.project.${project.state}`)}</li>
          {/each}
        </ul>
        <p>{$i18n.t('ui:readiness.remoteUnverified')}</p>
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
</details>
