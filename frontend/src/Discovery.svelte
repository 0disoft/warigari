<script lang="ts">
  import { i18n } from './i18n';
  import { feedback, label, renderFeedback, type Feedback } from './ui-text';
  import { command, commandOutcome } from './api';
  import { useToasts } from './toasts';
  import { onDestroy, tick } from 'svelte';
  interface Diagnostic { path: string; code: string; message: string }
  interface GitHubIdentity { owner: string; name: string }
  interface Candidate { id: string; relativePath: string; kind: string; structure: string; github: GitHubIdentity | null; githubRemotes?: { name: string; repository: GitHubIdentity }[]; gitLabProject?: string; gitLabRemotes?: { name: string; project: string }[]; existingEntityId: string | null; registerable: boolean; diagnostics: Diagnostic[] }
  interface Scan { id: string; complete: boolean; visitedEntries: number; omittedDiagnostics: number; candidates: Candidate[]; diagnostics: Diagnostic[] }
  interface Plan { plan: { id: string; state: string }; resultingPaths: string[] }
  let { workspaceId, workspaceName, workspaceRoot, onregistered, onclose, busy = $bindable(false) }: {
    workspaceId: string;
    workspaceName: string;
    workspaceRoot: string | null;
    onregistered: () => Promise<void>;
    onclose: () => void;
    busy?: boolean;
  } = $props();
  const toasts = useToasts();
  let report = $state<Scan | null>(null);
  let selected = $state<string[]>([]);
  let remoteChoices = $state<Record<string, string>>({});
  let error = $state<Feedback>('');
  let message = $state<Feedback>('');
  let exclude = $state('');
  let includeDefaults = $state('');
  let rulesDirty = $state(false);
  let exclusionsOpen = $state(false);
  let preview = $state<Plan | null>(null);
  let query = $state('');
  let kind = $state('');
  let registration = $state('');
  const selectionLimit = 128;
  let reviewPanel = $state<HTMLElement>();
  let registrationTrigger = $state<HTMLButtonElement>();
  const canChooseRemote = (candidate: Candidate) => !candidate.existingEntityId && !!(candidate.githubRemotes?.length || candidate.gitLabRemotes?.length) &&
    candidate.diagnostics.length === 1 && candidate.diagnostics[0].code === 'BINDING_AMBIGUOUS';
  const canRegister = (candidate: Candidate) => !candidate.existingEntityId &&
    (candidate.registerable || (canChooseRemote(candidate) && !!remoteChoices[candidate.id]));
  const visible = $derived.by(() => {
    const search = query.trim().toLocaleLowerCase().replaceAll('\\', '/');
    return (report?.candidates ?? []).filter(candidate =>
      (!kind || candidate.kind === kind) &&
      (!registration || (registration === 'existing' ? candidate.existingEntityId
        : registration === 'ready' ? canRegister(candidate) : !candidate.existingEntityId && !canRegister(candidate))) &&
      (!search || candidate.relativePath.toLocaleLowerCase().includes(search) ||
        (candidate.github && (candidate.github.owner + '/' + candidate.github.name).toLocaleLowerCase().includes(search)) ||
        candidate.githubRemotes?.some(({ repository }) => `${repository.owner}/${repository.name}`.toLocaleLowerCase().includes(search)) ||
        candidate.gitLabProject?.includes(search) ||
        candidate.gitLabRemotes?.some(({ project }) => project.includes(search)))
    );
  });
  const visibleIds = $derived(visible.filter(canRegister).map(candidate => candidate.id));
  const selectedVisible = $derived(visibleIds.filter(id => selected.includes(id)).length);
  const allVisible = $derived(visibleIds.length > 0 && selectedVisible === visibleIds.length);

  function chooseVisible(input: HTMLInputElement) {
    preview = null;
    if (allVisible || selected.length >= selectionLimit) {
      selected = selected.filter(id => !visibleIds.includes(id));
    } else {
      selected = [...new Set([...selected, ...visibleIds])].slice(0, selectionLimit);
    }
    input.checked = allVisible;
    input.indeterminate = selectedVisible > 0 && !allVisible;
  }

  function choose(id: string, checked: boolean) {
    preview = null;
    selected = checked ? [...selected, id].slice(0, selectionLimit) : selected.filter(value => value !== id);
  }
  let controller = $state<AbortController | null>(null);
  function chooseRemote(id: string, remote: string) {
    preview = null;
    if (remote) remoteChoices[id] = remote;
    else {
      delete remoteChoices[id];
      selected = selected.filter(item => item !== id);
    }
  }
  onDestroy(() => controller?.abort());
  function markRulesDirty() {
    if (report) rulesDirty = true;
    preview = null;
  }
  function excludePath(relativePath: string) {
    const lastRule = exclude.split('\n').filter(Boolean).at(-1);
    const pattern = '/' + relativePath.replace(/[\\*?\[]/g, '\\$&') + '/';
    if (lastRule !== pattern) {
      exclude += (exclude && !exclude.endsWith('\n') ? '\n' : '') + pattern;
    }
    selected = selected.filter(id => report?.candidates.find(c => c.id === id)?.relativePath !== relativePath);
    exclusionsOpen = true;
    markRulesDirty();
  }
  let scannedWorkspace = $state('');
  const describe = (cause: unknown) => feedback('ui:discovery.error', cause);
  $effect(() => { if (workspaceId !== scannedWorkspace) { report = null; preview = null; selected = []; rulesDirty = false; error = ''; message = ''; } });
  async function scan() {
    const id = workspaceId;
    busy = true; error = ''; message = ''; preview = null; report = null; selected = []; rulesDirty = false;
    query = ''; kind = ''; registration = ''; remoteChoices = {};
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
    try {
      const choices = Object.fromEntries(selected.filter(id => remoteChoices[id]).map(id => [id, remoteChoices[id]]));
      preview = await command<Plan>('scan.register', {
        scanId: report.id, candidateIds: selected,
        ...(Object.keys(choices).length ? { remoteChoices: choices } : {})
      }, workspaceId, 'plan');
      await tick();
      reviewPanel?.focus();
    } catch (cause) { error = describe(cause); }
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
    try {
      await command('plan.cancel', { planId: preview.plan.id });
      preview = null;
    } catch (cause) { error = describe(cause); }
    finally { busy = false; }
    if (!preview) {
      await tick();
      registrationTrigger?.focus();
    }
  }
</script>

<section class="project-tool-panel" aria-labelledby="project-scan-title">
  <div class="section-heading">
    <h2 id="project-scan-title" tabindex="-1">{$i18n.t('ui:discovery.discoverIn', { workspaceName })}</h2>
    <button onclick={onclose} disabled={busy}>{$i18n.t('ui:projects.closePanel')}</button>
  </div>
  <p class="section-copy">{$i18n.t('ui:discovery.scanHint')}</p>
  <form class="scan-form" onsubmit={event => { event.preventDefault(); void scan(); }}>
    {#if workspaceRoot}
      <p><strong>{$i18n.t('ui:discovery.scanRoot')}</strong> <code class="root-path">{workspaceRoot}</code></p>
    {/if}
    <button class="primary-button" disabled={busy}>{busy ? $i18n.t('ui:discovery.working') : $i18n.t('ui:projects.startScan')}</button>
    <details bind:open={exclusionsOpen}>
      <summary>{$i18n.t('ui:discovery.exclusions')}</summary>
      <label class="form-field">
        <span>{$i18n.t('ui:discovery.ignorePatterns')}</span>
        <textarea bind:value={exclude} oninput={markRulesDirty} disabled={busy} rows="2" placeholder="temporary/**"></textarea>
      </label>
      <label class="form-field">
        <span>{$i18n.t('ui:discovery.includeDefaults')}</span>
        <input bind:value={includeDefaults} oninput={markRulesDirty} disabled={busy} placeholder="node_modules, vendor" />
      </label>
      <p class="directory-note">{$i18n.t('ui:discovery.ignoreHint')}</p>
    </details>
    {#if rulesDirty}<p class="directory-note" role="status">{$i18n.t('ui:discovery.rulesChangedHint')}</p>{/if}
  </form>
  {#if busy && controller}<button onclick={() => controller?.abort()}>{$i18n.t('ui:discovery.cancelScan')}</button>{/if}
  {#if error}<p class="error" role="alert">{renderFeedback($i18n, error)}</p>{/if}
  {#if message}<p class="success-message" role="status">{renderFeedback($i18n, message)}</p>{/if}
  {#if report}
    <p role="status">{$i18n.t('ui:discovery.scanSummary', { value: report.complete ? $i18n.t('ui:discovery.complete') : $i18n.t('ui:discovery.incomplete'), visitedEntries: report.visitedEntries, candidates_length: report.candidates.length })}</p>
    {#if report.candidates.length}
      <div class="scan-filters" role="search" aria-label={$i18n.t('ui:discovery.searchResults')}>
        <label class="form-field">
          <span>{$i18n.t('ui:discovery.searchResults')}</span>
          <input type="search" bind:value={query} />
        </label>
        <label class="form-field">
          <span>{$i18n.t('ui:discovery.resultType')}</span>
          <select bind:value={kind}>
            <option value="">{$i18n.t('ui:discovery.allTypes')}</option>
            <option value="category">{$i18n.t('ui:discovery.foldersOnly')}</option>
            <option value="repository">{$i18n.t('ui:discovery.repositoriesOnly')}</option>
          </select>
        </label>
        <label class="form-field">
          <span>{$i18n.t('ui:discovery.resultStatus')}</span>
          <select bind:value={registration}>
            <option value="">{$i18n.t('ui:discovery.allStatuses')}</option>
            <option value="ready">{$i18n.t('ui:discovery.readyOnly')}</option>
            <option value="existing">{$i18n.t('ui:discovery.existingOnly')}</option>
            <option value="blocked">{$i18n.t('ui:discovery.blockedOnly')}</option>
          </select>
        </label>
      </div>
      <label class="scan-select"><input type="checkbox" checked={allVisible}
        indeterminate={selectedVisible > 0 && !allVisible} disabled={busy || !visibleIds.length || (!selectedVisible && selected.length >= selectionLimit)}
        onchange={event => chooseVisible(event.currentTarget)} /> {$i18n.t('ui:discovery.selectVisible')}</label>
      {#if selected.length >= selectionLimit}
        <p class="directory-note" role="status">{$i18n.t('ui:discovery.selectionLimitReached', { limit: selectionLimit })}</p>
      {/if}
      {#if !visible.length}<p role="status">{$i18n.t('ui:discovery.noFilteredResults')}</p>{/if}
    {/if}
    <div class="scan-candidates">
      {#each visible as candidate (candidate.id)}
        <div class="scan-candidate">
          <div class="scan-candidate-row">
            <label>
              <input type="checkbox" value={candidate.id} checked={selected.includes(candidate.id)}
                onchange={event => choose(candidate.id, event.currentTarget.checked)}
                disabled={busy || !canRegister(candidate) || (!selected.includes(candidate.id) && selected.length >= selectionLimit)} />
              <span>
                <strong class="root-path">{candidate.relativePath}</strong>
                <small>{label($i18n.t, candidate.kind)} · {candidate.gitLabProject ? `GitLab · ${candidate.gitLabProject}` : label($i18n.t, candidate.structure)}{candidate.github ? ` · ${candidate.github.owner}/${candidate.github.name}` : ''}</small>
                {#if candidate.existingEntityId}<small class="scan-existing">{$i18n.t('ui:discovery.alreadyRegistered')}</small>{/if}
              </span>
            </label>
            {#if !candidate.existingEntityId}
              <button type="button" class="scan-exclude-button" onclick={() => excludePath(candidate.relativePath)} disabled={busy}>
                {$i18n.t('ui:discovery.excludeCandidate')}
              </button>
            {/if}
          </div>
          {#if canChooseRemote(candidate)}
            <label class="form-field">
              <span>{$i18n.t('ui:discovery.catalogRemote', { path: candidate.relativePath })}</span>
              <select value={remoteChoices[candidate.id] ?? ''} disabled={busy} onchange={event => chooseRemote(candidate.id, event.currentTarget.value)}>
                <option value="">{$i18n.t('ui:discovery.chooseRemote')}</option>
                {#each candidate.githubRemotes ?? [] as remote (remote.name)}
                  <option value={remote.name}>{remote.name} · GitHub · {remote.repository.owner}/{remote.repository.name}</option>
                {/each}
                {#each candidate.gitLabRemotes ?? [] as remote (remote.name)}
                  <option value={remote.name}>{remote.name} · GitLab · {remote.project}</option>
                {/each}
              </select>
            </label>
          {/if}
          {#each candidate.diagnostics as diagnostic}<p class="directory-note">{diagnostic.message}</p>{/each}
        </div>
      {/each}
    </div>
    {#if !report.candidates.length}<p>{$i18n.t('ui:discovery.noCandidates')}</p>{/if}
    <div class="workspace-actions">
      <button bind:this={registrationTrigger} onclick={prepare} disabled={busy || !selected.length}>{$i18n.t('ui:discovery.previewRegistration', { length: selected.length })}</button>
    </div>
    {#if preview}<section class="plan-preview" aria-label={$i18n.t('ui:discovery.reviewRegistration')} bind:this={reviewPanel} tabindex="-1"><h3>{$i18n.t('ui:discovery.reviewRegistration')}</h3><p>{$i18n.t('ui:discovery.reviewRegistrationHint')}</p><h4>{$i18n.t('ui:discovery.resultingPaths', { resultingPaths_length: preview.resultingPaths.length })}</h4><ul>{#each preview.resultingPaths as path}<li class="root-path">{path}</li>{/each}</ul><div class="workspace-actions"><button class="primary-button" onclick={apply} disabled={busy}>{$i18n.t('ui:discovery.applyRegistration')}</button><button onclick={cancelPlan} disabled={busy}>{$i18n.t('ui:discovery.cancelRegistration')}</button></div></section>{/if}
    {#if report.diagnostics.length}<section class="scan-notes"><h3>{$i18n.t('ui:discovery.scanDiagnostics', { diagnostics_length: report.diagnostics.length })}</h3><ul class="scan-diagnostics">{#each report.diagnostics as diagnostic}<li><span class="root-path">{diagnostic.path}</span> · {diagnostic.message}</li>{/each}</ul>{#if report.omittedDiagnostics}<p>{$i18n.t('ui:discovery.omittedDiagnostics', { omittedDiagnostics: report.omittedDiagnostics })}</p>{/if}</section>{/if}
  {/if}
</section>

<style>
  h2 { font-size: 1.375rem; }
  .scan-form { display: grid; gap: 0.75rem; max-width: 46rem; }
  .scan-form label { display: grid; }
  .scan-form textarea, .scan-form p { margin: 0; }
  .scan-form button { justify-self: start; }
  .scan-notes { margin-block: 1rem; }
  details summary { cursor: pointer; }
  details .form-field, details .directory-note { margin-block-start: .65rem; }
  .scan-filters { display: flex; flex-wrap: wrap; gap: .75rem; margin-block: .75rem; }
  .scan-select { display: inline-flex; align-items: center; gap: .45rem; margin-block: .25rem; }
  .scan-existing { display: block; color: var(--text-muted); }
  .scan-candidate-row { display: flex; align-items: flex-start; justify-content: space-between; gap: 0.75rem; }
  .scan-candidate-row label { flex: 1; min-width: 0; }
  .scan-exclude-button { flex: none; min-height: 2rem; padding: 0.2rem 0.55rem; font-size: var(--text-small); }
</style>
