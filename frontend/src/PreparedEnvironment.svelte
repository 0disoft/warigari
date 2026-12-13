<script lang="ts">
  import { onMount } from 'svelte';
  import { accessRepositoryFolder, command } from './api';
  import { i18n } from './i18n';
  import ProjectToolEvidence, { type ProjectEnvironment } from './ProjectToolEvidence.svelte';

  type Preview = {
    canLaunch: boolean; directory: string; pathEntries: string[];
    report: { review: string; actions: { tool: string; state: string; version?: string; executable?: string }[];
      readiness: { projects: { environment?: ProjectEnvironment }[]; credentials: { name: string; state: string }[] };
      checks: { issues: ('checkout' | 'path' | 'identity' | 'git' | 'commit' | 'runtime' | 'credential')[] }[] };
  };
  type Inventory = { unusedBytes: number; entries: {tool: string; version: string; bytes: number; state: 'unused' | 'unknown' | 'referenced'}[] };
  let { workspaceId, repositoryId, close }: { workspaceId: string; repositoryId: string; close: () => void } = $props();
  let dialog: HTMLDialogElement;
  let data = $state.raw<Preview>();
  let inventory = $state.raw<Inventory>();
  let busy = $state(false);
  let error = $state('');
  let notice = $state<'handoff' | 'started' | 'saved'>();
  let versions = $state('');
  let names = $state('');
  const split = (s: string) => s.trim().split(/[\s,]+/).filter(Boolean);
  async function run(action: 'show' | 'save' | 'prepared-terminal' | 'prepared-editor' | 'inventory') {
    if (busy) return;
    busy = true;
    error = '';
    notice = undefined;
    try {
      if (action === 'inventory') {
        inventory = await command<Inventory>('environment.inventory');
      } else if (action === 'show' || action === 'save') {
        if (action === 'save') {
          await command('environment.save', { repositoryId, versions: split(versions).length ? split(versions) : undefined,
            credentialNames: split(names).length ? split(names) : undefined }, workspaceId);
          notice = 'saved';
          inventory = undefined;
        }
        data = await command<Preview>('environment.show', { repositoryId }, workspaceId);
      } else if (data?.canLaunch) {
        const result = await accessRepositoryFolder(workspaceId, repositoryId, action, data.report.review);
        notice = result.launcherExited ? 'handoff' : 'started';
      }
    } catch (cause) {
      error = cause instanceof Error ? cause.message : $i18n.t('ui:health.failed');
    } finally { busy = false; }
  }
  onMount(() => { dialog.showModal(); void run('show'); });
</script>

<dialog bind:this={dialog} onclose={close} aria-labelledby="activation-title">
  <h2 id="activation-title">{$i18n.t('ui:activation.preview')}</h2>
  <p>{$i18n.t('ui:activation.note')}</p>
  {#if busy}<progress></progress>{/if}
  {#if error}<p role="alert">{error}</p>{/if}
  {#if notice}<p role="status">{$i18n.t(`ui:activation.${notice}`)}</p>{/if}
  {#if data}
    <code>{data.directory}</code>
    {#each data.pathEntries as path}<p>PATH + <code>{path}</code></p>{/each}
    {#each data.report.actions as a}<p><strong>{a.tool} {a.version ?? ''}</strong> · {a.state} <code>{a.executable ?? ''}</code></p>{/each}
    {#each data.report.readiness.credentials as entry}<p>{entry.name} · {entry.state}</p>{/each}
    {#each data.report.checks as check}
      {#each check.issues as issue}<p>{$i18n.t(`ui:environment.${issue}`)}</p>{/each}
    {/each}
    {@const environment = data.report.readiness.projects[0]?.environment}
    {#if environment}<ProjectToolEvidence {environment} />{/if}
    <div>
      <button disabled={busy || !data.canLaunch} onclick={() => run('prepared-terminal')}>{$i18n.t('ui:projectTree.openTerminal')}</button>
      <button disabled={busy || !data.canLaunch} onclick={() => run('prepared-editor')}>{$i18n.t('ui:projectTree.openEditor')}</button>
    </div>
    {#if !environment?.sources.some(s => s.path === '.warigari-environment.json')}
      <details>
        <summary>{$i18n.t('ui:activation.save')}</summary>
        <label>{$i18n.t('ui:environment.versions')}<input bind:value={versions} placeholder="node@22.14.0" /></label>
        <label>{$i18n.t('ui:health.names')}<input bind:value={names} placeholder="API_KEY" /></label>
        <button disabled={busy || !split(names).length && !split(versions).length} onclick={() => run('save')}>{$i18n.t('ui:activation.save')}</button>
      </details>
    {/if}
  {/if}
  <div>
    <button disabled={busy} onclick={() => run('show')}>{$i18n.t('ui:environment.verify')}</button>
    <button disabled={busy} onclick={() => run('inventory')}>{$i18n.t('ui:activation.inventory')}</button>
    <button onclick={close}>{$i18n.t('ui:activation.close')}</button>
  </div>
  {#if inventory}
    <p>{$i18n.t('ui:activation.estimate')} · {inventory.unusedBytes}</p>
    {#each inventory.entries as entry}<p>{entry.tool}@{entry.version} · {$i18n.t(`ui:activation.${entry.state}`)} · {entry.bytes} B</p>{/each}
  {/if}
</dialog>

<style>
  dialog { width: min(44rem, 94vw); max-height: 88vh; overflow: auto; overflow-wrap: anywhere; border: 1px solid currentColor; border-radius: .75rem; }
  dialog::backdrop { background: #0007; }
  div, label { display: flex; flex-wrap: wrap; gap: .5rem; margin-block: 1rem; }
  input { max-width: 100%; }
  summary { cursor: pointer; }
</style>
