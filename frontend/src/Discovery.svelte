<script lang="ts">
  import { command } from './api';
  import { onDestroy } from 'svelte';
  interface Diagnostic { path: string; code: string; message: string }
  interface Candidate { id: string; relativePath: string; kind: string; structure: string; github: { owner: string; name: string } | null; existingEntityId: string | null; registerable: boolean; diagnostics: Diagnostic[] }
  interface Scan { id: string; complete: boolean; visitedEntries: number; omittedDiagnostics: number; candidates: Candidate[]; diagnostics: Diagnostic[] }
  interface Plan { plan: { id: string; state: string }; resultingPaths: string[] }
  let { workspaceId, workspaceName, onregistered }: { workspaceId: string; workspaceName: string; onregistered: () => Promise<void> } = $props();
  let report = $state<Scan | null>(null);
  let selected = $state<string[]>([]);
  let busy = $state(false);
  let error = $state('');
  let message = $state('');
  let exclude = $state('');
  let includeDefaults = $state('');
  let preview = $state<Plan | null>(null);
  let controller = $state<AbortController | null>(null);
  onDestroy(() => controller?.abort());
  function invalidate() { report = null; preview = null; selected = []; }
  let scannedWorkspace = $state('');
  const describe = (cause: unknown) => cause instanceof Error ? cause.message : 'Discovery could not complete.';
  $effect(() => { if (workspaceId !== scannedWorkspace) { report = null; preview = null; selected = []; error = ''; message = ''; } });
  async function scan() {
    const id = workspaceId;
    busy = true; error = ''; message = ''; preview = null; report = null; selected = [];
    controller = new AbortController();
    try {
      const args: Record<string, unknown> = {};
      const excludes = exclude.split('\n').filter(line => line.length);
      const included = includeDefaults.split(',').map(line => line.trim()).filter(Boolean);
      if (excludes.length) args.exclude = excludes;
      if (included.length) args.includeDefaults = included;
      const next = await command<Scan>('scan', args, id, 'execute', controller.signal);
      if (id !== workspaceId) return;
      scannedWorkspace = id; report = next;
    } catch (cause) { if (id === workspaceId) error = describe(cause); }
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
    try {
      await command('plan.apply', { planId: preview.plan.id }, workspaceId);
      preview = null; report = null; selected = []; message = 'Selected folders registered. Project files stay in place.';
      await onregistered();
    } catch (cause) { preview = null; error = describe(cause); }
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

<section class="discovery-panel" aria-labelledby="discovery-title">
  <div class="section-heading"><div><p class="eyebrow">EXISTING FOLDERS</p><h3 id="discovery-title">Discover projects in {workspaceName}</h3></div><button onclick={scan} disabled={busy}>{busy ? 'Working…' : 'Scan folders'}</button></div>
  <p class="section-copy">Preview folders and repository roots before registering them. Scanning stops at Git repositories. Select up to 128 items; required parent categories are included automatically.</p>
  <details><summary>Scan exclusions</summary><label for="scan-exclude">Additional ignore patterns, one per line</label><textarea id="scan-exclude" bind:value={exclude} oninput={invalidate} disabled={busy} rows="3" placeholder="temporary/**"></textarea><label for="scan-defaults">Include default-excluded names, separated by commas</label><input id="scan-defaults" bind:value={includeDefaults} oninput={invalidate} disabled={busy} placeholder="node_modules, vendor" /><p class="directory-note">The root .warigariignore supplies shared patterns. Additional patterns here stay on this computer. Git metadata and Warigari internal folders are always excluded.</p></details>
  {#if busy && controller}<button onclick={() => controller?.abort()}>Cancel scan</button>{/if}
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if message}<p class="success-message" role="status">{message}</p>{/if}
  {#if report}
    <p role="status">{report.complete ? 'Discovery complete' : 'Discovery incomplete — review diagnostics'} · {report.visitedEntries} entries inspected · {report.candidates.length} candidates</p>
    <div class="scan-candidates">{#each report.candidates as candidate (candidate.id)}
      <div class="scan-candidate"><label><input type="checkbox" value={candidate.id} bind:group={selected} onchange={() => preview = null} disabled={busy || !candidate.registerable || (!selected.includes(candidate.id) && selected.length >= 128)} /><span><strong class="root-path">{candidate.relativePath}</strong><small>{candidate.kind} · {candidate.structure}{candidate.existingEntityId ? ' · Already registered' : ''}{candidate.github ? ` · ${candidate.github.owner}/${candidate.github.name}` : ''}</small></span></label>{#each candidate.diagnostics as diagnostic}<p class="directory-note">{diagnostic.message}</p>{/each}</div>
    {/each}</div>
    {#if !report.candidates.length}<p>No eligible folders were discovered. Review exclusions and diagnostics.</p>{/if}
    {#if report.diagnostics.length}<details><summary>Skipped entries and scan diagnostics ({report.diagnostics.length})</summary><ul class="scan-diagnostics">{#each report.diagnostics as diagnostic}<li><span class="root-path">{diagnostic.path}</span> · {diagnostic.message}</li>{/each}</ul>{#if report.omittedDiagnostics}<p>{report.omittedDiagnostics} additional diagnostics omitted by the output limit.</p>{/if}</details>{/if}
    <button onclick={prepare} disabled={busy || !selected.length}>Preview registration ({selected.length})</button>
    {#if preview}<div class="plan-preview"><h3>Review selected registration</h3><p>Register these projects, parent categories, and ignore settings. Existing files stay in place.</p><details open><summary>Resulting registered paths ({preview.resultingPaths.length})</summary><ul>{#each preview.resultingPaths as path}<li class="root-path">{path}</li>{/each}</ul></details><div class="workspace-actions"><button class="primary-button" onclick={apply} disabled={busy}>Apply registration</button><button onclick={cancelPlan} disabled={busy}>Cancel registration plan</button></div></div>{/if}
  {/if}
</section>
