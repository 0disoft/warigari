<script lang="ts">
  import { onDestroy } from 'svelte';
  import { offlinePackage } from './api';
  import { refreshWorkbench } from './changes';
  import { i18n } from './i18n';
  type Action = Parameters<typeof offlinePackage>[0];
  let file = $state<File>();
  let base = $state<File>();
  let pending = $state<{action: Action; review: string}>();
  let busy = $state(false);
  let report = $state.raw<Awaited<ReturnType<typeof offlinePackage>>['data']>();
  let error = $state('');
  let workspace = $state('');
  let approved = $state(false);
  const controller = new AbortController();
  onDestroy(() => controller.abort());
  function reset() {
    approved = false; pending = report = undefined; error = workspace = '';
  }
  async function run(action: Action, review = '') {
    if (!file || busy || (review && !approved)) return;
    reset();
    busy = true;
    try {
      const result = await offlinePackage(action, file, base, review, controller.signal);
      if (!result.ok) error = result.errors[0]?.message ?? $i18n.t('ui:health.failed');
      if (result.data) {
        report = result.data;
        workspace = result.data.workspaceId ?? '';
        if (result.ok && !review && result.data.review &&
          ((action === 'import' && !result.data.conflicts?.length) ||
           (action === 'restore' && result.data.projects?.some(p => p.action === 'clone')))) {
          pending = { action, review: result.data.review };
        }
      }
    } catch { error = $i18n.t('ui:health.failed'); }
    finally { busy = false; if (review) refreshWorkbench(); }
  }
</script>

<details>
  <summary>{$i18n.t('ui:setup.package')}</summary>
  <p>{$i18n.t('ui:setup.packageHint')}</p>
  <fieldset disabled={busy}>
    <label>{$i18n.t('ui:setup.package')} <input type="file" accept=".warigari" onchange={e => { reset(); file = e.currentTarget.files?.[0]; }} /></label>
    <label>{$i18n.t('ui:setup.base')} <input type="file" accept=".warigari" onchange={e => { reset(); base = e.currentTarget.files?.[0]; }} /></label>
    <div>
      <button disabled={!file} onclick={() => run('inspect')}>{$i18n.t('ui:setup.package')} · SHA256</button>
      <button disabled={!file} onclick={() => run('import')}>{$i18n.t('ui:setup.importReview')}</button>
      <a href={workspace ? '#/catalog-sync?' + new URLSearchParams({workspace, task:'root'}) : '#/workspaces'}>{$i18n.t('ui:setup.root')}</a>
      <button disabled={!file} onclick={() => run('restore')}>{$i18n.t('ui:setup.restoreReview')}</button>
      <button disabled={!file} onclick={() => run('compare')}>{$i18n.t('ui:setup.verify')}</button>
    </div>
    {#if busy}<progress></progress>{/if}
    {#if error}<p role="alert">{error}</p>{/if}
    {#if report}
      {#if report.pins}
        <strong>✓ SHA256 · {report.pins.entries.length} · {((file?.size ?? 0) / 1048576).toFixed(2)} MiB</strong>
        {#if report.base}<p>{$i18n.t('ui:setup.base')} · <code>{report.base}</code></p>{/if}
      {/if}
      {#if report.workspaceName}
        <p>{$i18n.t('ui:sync.workspaceCounts', {name:report.workspaceName, categories_length:report.categories ?? 0, repositories_length:report.repositories ?? 0})}</p>
        {#if report.applied}<p role="status">{$i18n.t('ui:transfer.imported')}</p>{/if}
      {/if}
      {#if report.projects}
        <ul>{#each report.projects as row}<li>{row.path} · {row.action}</li>{/each}</ul>
      {/if}
      {#if report.total !== undefined}
        <ul>
          <li>{$i18n.t('ui:setup.checkout')} · {report.placed} / {report.total}</li>
          <li>{$i18n.t('ui:environment.commit')} · {report.matchedCommits} / {report.total}</li>
          <li>{$i18n.t('ui:setup.runtime')} · {report.runtimeMatches} / {report.runtimeCount}</li>
          <li>{$i18n.t('ui:setup.credentials')} · {report.availableCredentials} / {report.requiredCredentials}</li>
          {#each report.rows ?? [] as row}
            {#if row.issues?.length}<li>{row.path} · {row.issues.join(', ')}</li>{/if}
          {/each}
        </ul>
      {/if}
      <details open={!!pending || !!report.conflicts?.length}><summary>JSON</summary><pre>{JSON.stringify(report, null, 2)}</pre></details>
    {/if}
    {#if pending}
      {@const step = pending}
      <label><input type="checkbox" bind:checked={approved} />{$i18n.t('ui:setup.confirm')} · {$i18n.t(step.action === 'import' ? 'ui:setup.importReview' : 'ui:setup.restoreReview')}</label>
      <button disabled={!approved} onclick={() => run(step.action, step.review)}>{$i18n.t('ui:setup.apply')}</button>
    {/if}
  </fieldset>
</details>
<style>
  fieldset { min-width: 0; display: grid; gap: .8rem; border: 0; }
  div { display: flex; flex-wrap: wrap; align-items: center; gap: .5rem; }
  ul { max-height: 20rem; overflow: auto; overflow-wrap: anywhere; }
  pre { max-height: 20rem; white-space: pre-wrap; overflow-wrap: anywhere; overflow: auto; }
</style>
