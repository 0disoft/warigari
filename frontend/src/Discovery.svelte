<script lang="ts">
  import { i18n } from './i18n';
  import { feedback, label, renderFeedback, type Feedback } from './ui-text';
  import { command, commandOutcome } from './api';
  import { useToasts } from './toasts';
  import { onDestroy } from 'svelte';
  interface Diagnostic { path: string; code: string; message: string }
  interface Candidate { id: string; relativePath: string; kind: string; structure: string; github: { owner: string; name: string } | null; existingEntityId: string | null; registerable: boolean; diagnostics: Diagnostic[] }
  interface Scan { id: string; complete: boolean; visitedEntries: number; omittedDiagnostics: number; candidates: Candidate[]; diagnostics: Diagnostic[] }
  interface Plan { plan: { id: string; state: string }; resultingPaths: string[] }
  let { workspaceId, workspaceName, onregistered, onclose, busy = $bindable(false) }: {
    workspaceId: string;
    workspaceName: string;
    onregistered: () => Promise<void>;
    onclose: () => void;
    busy?: boolean;
  } = $props();
  const toasts = useToasts();
  let report = $state<Scan | null>(null);
  let selected = $state<string[]>([]);
  let error = $state<Feedback>('');
  let message = $state<Feedback>('');
  let exclude = $state('');
  let includeDefaults = $state('');
  let preview = $state<Plan | null>(null);
  let controller = $state<AbortController | null>(null);
  onDestroy(() => controller?.abort());
  function invalidate() { report = null; preview = null; selected = []; }
  let scannedWorkspace = $state('');
  const describe = (cause: unknown) => feedback('ui:discovery.error', cause);
  $effect(() => { if (workspaceId !== scannedWorkspace) { report = null; preview = null; selected = []; error = ''; message = ''; } });
  async function scan() {
    const id = workspaceId;
    busy = true; error = ''; message = ''; preview = null; report = null; selected = [];
    controller = new AbortController();
    const signal = controller.signal;
    const finish = toasts.start('scan');
    try {
      const args: Record<string, unknown> = {};
      const excludes = exclude.split('\n').filter(line => line.length);
      const included = includeDefaults.split(',').map(line => line.trim()).filter(Boolean);
      if (excludes.length) args.exclude = excludes;
      if (included.length) args.includeDefaults = included;
      const next = await command<Scan>('scan', args, id, 'execute', signal);
      finish(next.complete ? 'completed' : 'partial');
      if (id !== workspaceId) return;
      scannedWorkspace = id; report = next;
    } catch (cause) {
      finish(signal.aborted ? 'cancelled' : 'failed');
      if (id === workspaceId) error = describe(cause);
    }
    finally { busy = false; controller = null; }
  }
  async function prepare() {
    if (!report || !selected.length) return;
    busy = true; error = ''; message = ''; preview = null;
    try { preview = await command<Plan>('scan.register', { scanId: report.id, candidateIds: selected }, workspaceId, 'plan'); }
    catch (cause) { error = describe(cause); }
    finally { busy = false; }
  }
  async function apply() {
    if (!preview) return;
    busy = true; error = '';
    const finish = toasts.start('scan.register');
    try {
      const outcome = await commandOutcome('plan.apply', { planId: preview.plan.id }, workspaceId);
      finish(outcome);
      if (!outcome.ok) {
        preview = null;
        error = describe(outcome.errors?.[0]?.message ?? 'The local service could not complete this request.');
        return;
      }
      preview = null; report = null; selected = []; message = feedback('ui:discovery.registered');
      await onregistered();
    } catch (cause) {
      finish('unconfirmed');
      preview = null;
      error = describe(cause);
    }
    finally { busy = false; }
  }
  async function cancelPlan() {
    if (!preview) return;
    busy = true;
    try { await command('plan.cancel', { planId: preview.plan.id }); preview = null; }
    catch (cause) { error = describe(cause); }
    finally { busy = false; }
  }
</script>

<section class="project-tool-panel" aria-labelledby="project-scan-title">
  <div class="section-heading">
    <h2 id="project-scan-title" tabindex="-1">{$i18n.t('ui:discovery.discoverIn', { workspaceName })}</h2>
    <button onclick={onclose} disabled={busy}>{$i18n.t('ui:projects.closePanel')}</button>
  </div>
  <p class="section-copy">{$i18n.t('ui:discovery.scanHint')}</p>
  <form class="scan-form" onsubmit={event => { event.preventDefault(); void scan(); }}>
    <label class="form-field">
      <span>{$i18n.t('ui:discovery.ignorePatterns')}</span>
      <textarea bind:value={exclude} oninput={invalidate} disabled={busy} rows="2" placeholder="temporary/**"></textarea>
    </label>
    <label class="form-field">
      <span>{$i18n.t('ui:discovery.includeDefaults')}</span>
      <input bind:value={includeDefaults} oninput={invalidate} disabled={busy} placeholder="node_modules, vendor" />
    </label>
    <p class="directory-note">{$i18n.t('ui:discovery.ignoreHint')}</p>
    <button class="primary-button" disabled={busy}>{busy ? $i18n.t('ui:discovery.working') : $i18n.t('ui:projects.startScan')}</button>
  </form>
  {#if busy && controller}<button onclick={() => controller?.abort()}>{$i18n.t('ui:discovery.cancelScan')}</button>{/if}
  {#if error}<p class="error" role="alert">{renderFeedback($i18n, error)}</p>{/if}
  {#if message}<p class="success-message" role="status">{renderFeedback($i18n, message)}</p>{/if}
  {#if report}
    <p role="status">{$i18n.t('ui:discovery.scanSummary', { value: report.complete ? $i18n.t('ui:discovery.complete') : $i18n.t('ui:discovery.incomplete'), visitedEntries: report.visitedEntries, candidates_length: report.candidates.length })}</p>
    <div class="scan-candidates">{#each report.candidates as candidate (candidate.id)}
      <div class="scan-candidate"><label><input type="checkbox" value={candidate.id} bind:group={selected} onchange={() => preview = null} disabled={busy || !candidate.registerable || (!selected.includes(candidate.id) && selected.length >= 128)} /><span><strong class="root-path">{candidate.relativePath}</strong><small>{label($i18n.t, candidate.kind)} · {label($i18n.t, candidate.structure)}{candidate.existingEntityId ? $i18n.t('ui:discovery.alreadyRegistered') : ''}{candidate.github ? ` · ${candidate.github.owner}/${candidate.github.name}` : ''}</small></span></label>{#each candidate.diagnostics as diagnostic}<p class="directory-note">{diagnostic.message}</p>{/each}</div>
    {/each}</div>
    {#if !report.candidates.length}<p>{$i18n.t('ui:discovery.noCandidates')}</p>{/if}
    {#if report.diagnostics.length}<section class="scan-notes"><h3>{$i18n.t('ui:discovery.scanDiagnostics', { diagnostics_length: report.diagnostics.length })}</h3><ul class="scan-diagnostics">{#each report.diagnostics as diagnostic}<li><span class="root-path">{diagnostic.path}</span> · {diagnostic.message}</li>{/each}</ul>{#if report.omittedDiagnostics}<p>{$i18n.t('ui:discovery.omittedDiagnostics', { omittedDiagnostics: report.omittedDiagnostics })}</p>{/if}</section>{/if}
    <button onclick={prepare} disabled={busy || !selected.length}>{$i18n.t('ui:discovery.previewRegistration', { length: selected.length })}</button>
    {#if preview}<div class="plan-preview"><h3>{$i18n.t('ui:discovery.reviewRegistration')}</h3><p>{$i18n.t('ui:discovery.reviewRegistrationHint')}</p><h4>{$i18n.t('ui:discovery.resultingPaths', { resultingPaths_length: preview.resultingPaths.length })}</h4><ul>{#each preview.resultingPaths as path}<li class="root-path">{path}</li>{/each}</ul><div class="workspace-actions"><button class="primary-button" onclick={apply} disabled={busy}>{$i18n.t('ui:discovery.applyRegistration')}</button><button onclick={cancelPlan} disabled={busy}>{$i18n.t('ui:discovery.cancelRegistration')}</button></div></div>{/if}
  {/if}
</section>

<style>
  h2 { font-size: 1.375rem; }
  .scan-form { display: grid; gap: 0.75rem; max-width: 46rem; }
  .scan-form label { display: grid; }
  .scan-form textarea, .scan-form p { margin: 0; }
  .scan-form button { justify-self: start; }
  .scan-notes { margin-block: 1rem; }
</style>
