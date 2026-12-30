<script lang="ts">
  import { onMount, tick, untrack, type Snippet } from 'svelte';
  import { i18n } from './i18n';
  import { feedback, label, renderFeedback, type Feedback } from './ui-text';
  import { watchChanges } from './changes';
  import { command, commandOutcome, readGitProgress } from './api';
  import { useToasts } from './toasts';
  import CloneCompletion from './CloneCompletion.svelte';
  import GitLabProjectPicker from './GitLabProjectPicker.svelte';
  import { gitLabCloneIdentity, githubCloneIdentity, localPath, type CloneResult } from './project-paths';
  import type { Category, Repository, GitStatus } from './ProjectTree.svelte';

  interface Plan {
    command: `repo.${'clone' | 'fetch' | 'pull' | 'push'}`;
    plan: { id: string };
    arguments?: { branch?: string };
    retry?: true;
    targets: {
      repository: { id: string; directoryName: string }; path: string; gitlab?: string; createParents?: string[]; error: { message: string } | null;
      checkoutRoute?: { readRepository: string; readRemote: string; pushRepository?: string; pushRemote?: string; pushRef?: string };
    }[];
  }
  interface Batch extends CloneResult {
    id: string;
    state: string;
    items: { entityId: string; status: string; error: { message: string } | null }[];
    plan?: NonNullable<CloneResult["plan"]> & { plan: { id: string }; targets: Plan["targets"] };
  }
  let {
    workspaceId, workspaceRoot, repositories, categories, cloning, gitLab, paused, onlink, busy = $bindable(false),
    statuses = $bindable([]), selected: selection = $bindable([]), visibleGitIds, selectedLinked, repositoryCount, linkedCount,
    onclose, actions, refreshPaths, children
  }: {
    workspaceId: string;
    workspaceRoot: string | null;
    onlink: (repository: Repository, trigger: HTMLButtonElement) => void;
    repositories: Repository[];
    categories: Category[];
    cloning: boolean;
    gitLab: boolean;
    paused: boolean;
    busy?: boolean;
    statuses?: GitStatus[];
    visibleGitIds: string[];
    selected?: string[];
    selectedLinked: string[];
    repositoryCount: number;
    linkedCount: number;
    onclose: () => void;
    actions: Snippet;
    refreshPaths: Snippet;
    children: Snippet<[string[], (ids: string[]) => void, (id: string, trigger: HTMLButtonElement) => void, (id: string) => void]>;
  } = $props();
  const toasts = useToasts();

  let statusBusy = $state(false);
  let error = $state<Feedback>('');
  let statusError = $state<Feedback>('');
  const totals = $derived.by(() => {
    let incomingKnown = 0;
    let outgoingKnown = 0;
    let known = 0;
    for (const status of statuses) {
      if (status.incoming !== null && status.outgoing !== null) {
        incomingKnown += status.incoming;
        outgoingKnown += status.outgoing;
        known++;
      }
    }
    return { repositoryCount, incomingKnown, outgoingKnown, unknownCount: Math.max(0, repositoryCount - known) };
  });
  const latestGitObservation = $derived(statuses.reduce((latest, status) => {
    const at = status.observedAt ?? '';
    return at && (!latest || Date.parse(at) > Date.parse(latest)) ? at : latest;
  }, ''));
  const observationTime = $derived(new Intl.DateTimeFormat($i18n.locale, { dateStyle: 'short', timeStyle: 'medium' }));
  let preview = $state<Plan | null>(null);
  let batch = $state<Batch | null>(null);
  let fetchSummary = $state<{ total: number; completed: number; succeeded: number; failed: number; cancelled: number } | null>(null);
  let progress = $state<Batch | null>(null);
  let cancelling = $state(false);
  const failedIds = $derived(batch?.items.filter(item => item.status === 'failed').map(item => item.entityId) ?? []);
  const ended = new Set(['succeeded', 'failed', 'cancelled', 'interrupted']);
  const completedCount = $derived(progress?.items.filter(item => ended.has(item.status) || item.status === 'skipped').length ?? 0);
  let verb = $state('fetch');
  let source = $state('');
  let gitLabInput = $state('');
  let branch = $state('');
  let separateClone = $state(false);
  let existingId = $state('');
  let placements = $state<{ project: string; matches: { repository: Repository; problem?: { message: string } }[] } | null>(null);
  let placementsError = $state<Feedback>('');
  const githubSource = $derived(githubCloneIdentity(source));
  const gitLabSource = $derived(gitLabCloneIdentity(gitLabInput));
  const cloneSource = $derived(gitLab ? gitLabSource : githubSource);
  const currentPlacements = $derived(placements && placements.project === gitLabSource?.identity ? placements : null);
  const placementProblems = $derived(new Map(currentPlacements?.matches.map(row => [row.repository.id, row.problem?.message])));
  const matchingRepositories = $derived(gitLab
    ? currentPlacements?.matches.map(row => row.repository) ?? []
    : repositories.filter(repo => githubSource && repo.github?.host.toLowerCase() === 'github.com' &&
      (repo.github.owner + '/' + repo.github.name).toLowerCase() === githubSource.identity.toLowerCase()));
  const canCreateClone = $derived(!!cloneSource && (!gitLab || !!currentPlacements) && (!matchingRepositories.length || separateClone));
  const reusable = $derived(matchingRepositories.filter(repo => repo.actualPath === null && (!gitLab || !placementProblems.get(repo.id))));

  $effect(() => {
    const project = gitLabSource?.identity;
    if (!cloning || !gitLab || !project) return;
    const workspace = workspaceId;
    placements = null;
    placementsError = '';
    const controller = new AbortController();
    const timer = setTimeout(async () => {
      try {
        const result = await command<NonNullable<typeof placements>>('gitlab.placements', { project }, workspace, 'execute', controller.signal);
        if (!controller.signal.aborted) placements = result;
      } catch (cause) {
        if (!controller.signal.aborted) placementsError = feedback('ui:gitlab.placementError', cause);
      }
    }, 220);
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  });

  $effect(() => {
    void gitLab;
    separateClone = false;
    existingId = '';
  });

  function changeSource() {
    preview = null;
    separateClone = false;
    existingId = '';
  }

  function selectGitLab(value: string) {
    if (gitLabInput === value) return;
    gitLabInput = value;
    branch = '';
    placements = null;
    placementsError = '';
    changeSource();
  }

  function selectBranch(value: string) {
    branch = value;
    preview = null;
  }
  const existing = $derived(reusable.find(repo => repo.id === existingId) ?? reusable[0]);
  const cloneDestination = $derived.by(() => {
    if (!workspaceRoot || !cloneSource) return '';
    if (!canCreateClone) return existing ? localPath(workspaceRoot, existing.desiredPath) : '';
    const parent = categories.find(item => item.id === category)?.desiredPath;
    return localPath(workspaceRoot, [parent, cloneName.trim() || cloneSource.name].filter(Boolean).join('/'));
  });
  let cloneName = $state('');
  let category = $state('root');
  const savedTransport = typeof localStorage !== 'undefined' ? localStorage.getItem('warigari.cloneTransport') : null;
  const savedConcurrency = typeof localStorage !== 'undefined' ? Number(localStorage.getItem('warigari.gitConcurrency')) : NaN;
  let transport = $state(savedTransport === 'ssh' ? 'ssh' : 'https');
  let concurrency = $state<number | undefined>(
    Number.isInteger(savedConcurrency) && savedConcurrency >= 1 && savedConcurrency <= 16 ? savedConcurrency : 4
  );
  $effect(() => {
    try { localStorage.setItem('warigari.cloneTransport', transport); } catch {}
  });
  $effect(() => {
    if (concurrency !== undefined && Number.isInteger(concurrency) && concurrency >= 1 && concurrency <= 16) {
      try { localStorage.setItem('warigari.gitConcurrency', String(concurrency)); } catch {}
    }
  });
  let abort = $state<AbortController | null>(null);
  let request = 0;
  let statusRequest: AbortController | undefined;
  const inspected = new Set<string>();
  let reviewSection = $state<HTMLElement>();
  let reviewTrigger: HTMLElement | null = null;

  const batchLimit = 128;
  const scopedIds = $derived([...new Set([...visibleGitIds, ...selectedLinked])].slice(0, batchLimit));
  const canPreview = $derived(
    selection.length > 0 && selection.length <= batchLimit &&
    concurrency !== undefined && Number.isInteger(concurrency) && concurrency >= 1 && concurrency <= 16
  );

  $effect(() => {
    // Plans belong to the action that opened them.
    void cloning;
    void paused;
    void gitLab;
    preview = null;
    batch = null;
    fetchSummary = null;
    error = '';
  });

  function mergeStatuses(next: GitStatus[]) {
    const merged = new Map(statuses.map(status => [status.repositoryId, status]));
    for (const status of next) {
      const before = merged.get(status.repositoryId);
      // An unchanged cache sample must not relabel an observation made here.
      if (status.state === 'stale' && before?.state === 'fresh' && before.observedAt === status.observedAt) continue;
      merged.set(status.repositoryId, status);
    }
    statuses = [...merged.values()];
  }

  async function refreshStatus(repositoryIds: string[] | null, mode: 'live' | 'initial' | 'cached' | 'placements' = 'live') {
    if (repositoryIds?.length === 0 && mode !== 'placements') return;
    for (const id of repositoryIds ?? []) inspected.add(id);
    const current = ++request;
    statusRequest?.abort();
    const controller = new AbortController();
    statusRequest = controller;
    statusBusy = true;
    try {
      if (mode === 'placements' && repositoryIds !== null) {
        const linked = await command<{ repositoryIds: string[] }>(
          'workspace.project-tree', { view: 'linked' }, workspaceId, 'execute', controller.signal
        );
        if (current !== request) return;
        const ids = new Set(linked.repositoryIds);
        statuses = statuses.filter(status => ids.has(status.repositoryId));
        for (const id of inspected) if (!ids.has(id)) inspected.delete(id);
        repositoryIds = repositoryIds.filter(id => ids.has(id));
        if (!repositoryIds.length) {
          statusError = '';
          return;
        }
      }
      const args = repositoryIds === null ? { all: true } : { repositoryIds };
      if (mode === 'initial' || mode === 'cached') {
        const cached = await command<{ repositories: GitStatus[] }>('repo.status', { ...args, cached: true }, workspaceId, 'execute', controller.signal).catch(() => null);
        if (current !== request) return;
        if (cached) mergeStatuses(cached.repositories);
        if (mode === 'cached') return;
      }
      const next = await command<{ repositories: GitStatus[] }>('repo.status', args, workspaceId, 'execute', controller.signal);
      if (current === request) {
        if (repositoryIds === null) statuses = next.repositories;
        else mergeStatuses(next.repositories);
        for (const status of next.repositories) inspected.add(status.repositoryId);
        statusError = '';
      }
    } catch (cause) {
      if (current === request && !controller.signal.aborted) statusError = feedback('ui:git.statusError', cause);
    } finally {
      if (current === request) statusBusy = false;
    }
  }

  function refreshVisible() {
    for (const id of scopedIds) inspected.delete(id);
    return refreshStatus(scopedIds);
  }

  $effect(() => {
    const scope = scopedIds;
    if (statusBusy || busy || paused) return;
    const missing = scope.filter(id => !inspected.has(id));
    if (missing.length) untrack(() => { void refreshStatus(missing, 'initial'); });
  });

  async function quickFetch(selectedTargets: string[] | null) {
    if (busy || paused) return;
    busy = true;
    error = '';
    preview = null;
    batch = null;
    fetchSummary = null;
    const finish = toasts.start('repo.fetch');
    const controller = new AbortController();
    abort = controller;
    try {
      const workspace = workspaceId;
      const targetIds = selectedTargets ?? (await command<{ repositoryIds: string[] }>(
        'workspace.project-tree', { view: 'linked' }, workspace, 'execute', controller.signal
      )).repositoryIds;
      if (targetIds.length === 0) {
        finish('completed');
        return;
      }
      const bulk = targetIds.length > batchLimit;
      if (bulk) fetchSummary = { total: targetIds.length, completed: 0, succeeded: 0, failed: 0, cancelled: 0 };
      const parallel = concurrency ?? 4;
      for (let start = 0; start < targetIds.length; start += batchLimit) {
        controller.signal.throwIfAborted();
        const result = await commandOutcome<Batch>(
          'repo.fetch',
          { repositoryIds: targetIds.slice(start, start + batchLimit), concurrency: parallel },
          workspace,
          'execute',
          controller.signal
        );
        if (!result.ok) error = feedback('ui:status.commandFailed', result.errors.map(item => item.message).join(' '));
        if (!bulk) {
          finish(result);
          if (result.data?.id) batch = result.data;
          break;
        }
        if (fetchSummary && result.data?.id) {
          for (const item of result.data.items) {
            if (ended.has(item.status) || item.status === 'skipped') fetchSummary.completed++;
            if (item.status === 'succeeded') fetchSummary.succeeded++;
            if (item.status === 'failed' || item.status === 'skipped') fetchSummary.failed++;
            if (item.status === 'cancelled') fetchSummary.cancelled++;
          }
        }
        // Failed items have durable outcomes. An interrupted or unconfirmed
        // batch cannot authorize submitting more work.
        if (!result.data?.id || result.status === 'interrupted' || result.status === 'cancelled') {
          finish(result);
          break;
        }
      }
      if (fetchSummary?.completed === targetIds.length) {
        finish(fetchSummary.failed ? (fetchSummary.succeeded ? 'partial' : 'failed') : 'completed');
      }
      await refreshVisible();
    } catch (cause) {
      finish('unconfirmed');
      error = feedback('ui:git.applyError', cause);
    } finally {
      abort = null;
      busy = false;
    }
  }

  function select(ids: string[]) {
    selection = ids;
    preview = null;
  }

  async function prepare(event: SubmitEvent, clone = false) {
    event.preventDefault();
    if (event.submitter instanceof HTMLElement) reviewTrigger = event.submitter;
    if (busy || (clone ? !cloneSource || (!canCreateClone && !existing) : !canPreview)) return;
    busy = true;
    error = '';
    preview = null;
    batch = null;
    try {
      // Unicode whitespace can be part of a literal Git branch name.
      const cloneBranch = branch.replace(/^[ \t\r\n\v\f]+|[ \t\r\n\v\f]+$/g, '');
      const args = !clone
        ? { repositoryIds: selection, concurrency }
        : {
            transport,
            ...(gitLab && cloneBranch ? { branch: cloneBranch } : {}),
            ...(canCreateClone
              ? {
                  [gitLab ? 'gitlab' : 'github']: cloneSource?.identity,
                  categoryId: category === 'root' ? null : category,
                  ...(cloneName.trim() ? { directoryName: cloneName.trim() } : {})
                }
              : {
                  repositoryIds: [existing?.id],
                  ...(gitLab ? { expectedRemote: 'gitlab.com/' + cloneSource?.identity } : {})
                })
          };
      preview = await command<Plan>(`repo.${clone ? 'clone' : verb}`, args, workspaceId, 'plan');
      await focusReview();
    } catch (cause) {
      error = feedback('ui:git.planError', cause);
    } finally {
      busy = false;
    }
  }

  function canApply(plan: Plan) {
    return plan.command !== 'repo.clone' || plan.targets.some(target => !target.error);
  }

  async function focusReview() {
    await tick();
    reviewSection?.focus();
  }

  async function prepareRepositoryClone(id: string, trigger: HTMLButtonElement) {
    if (busy || paused) return;
    busy = true;
    error = '';
    batch = null;
    preview = null;
    reviewTrigger = trigger;
    try {
      preview = await command<Plan>('repo.clone', { repositoryIds: [id] }, workspaceId, 'plan');
      await focusReview();
    } catch (cause) {
      error = feedback('ui:git.planError', cause);
    } finally {
      busy = false;
    }
  }

  async function closeReview() {
    preview = null;
    await tick();
    if (reviewTrigger?.isConnected) reviewTrigger.focus();
    reviewTrigger = null;
  }

  async function prepareFailedRetry(trigger: HTMLButtonElement) {
    if (!batch || busy || failedIds.length === 0) return;
    reviewTrigger = trigger;
    busy = true;
    error = '';
    try {
      const next = await command<Plan>('operation.retry', { operationId: batch.id, repositoryIds: failedIds }, undefined, 'plan');
      preview = { ...next, retry: true };
      await focusReview();
    } catch (cause) {
      error = feedback('ui:gitHistory.retryError', cause);
    } finally {
      busy = false;
    }
  }

  async function monitor(planId: string, signal: AbortSignal) {
    let timer: ReturnType<typeof setTimeout>;
    signal.addEventListener('abort', () => clearTimeout(timer), { once: true });
    async function observe() {
      try {
        const { progress: current } = await readGitProgress(planId, signal);
        if (!signal.aborted && current && progress) progress = { ...progress, ...current };
      } catch {
        // Loss of a progress sample does not determine the operation outcome.
      }
      if (!signal.aborted) timer = setTimeout(observe, 1000);
    }
    await observe();
  }

  async function stop() {
    if (cancelling) return;
    if (!progress?.id) {
      abort?.abort();
      return;
    }
    cancelling = true;
    try {
      await command('operation.cancel', { operationId: progress.id });
    } catch (cause) {
      error = feedback('ui:gitHistory.stopError', cause);
      cancelling = false;
    }
  }

  async function apply() {
    if (!preview || busy || !canApply(preview)) return;
    busy = true;
    error = '';
    const reviewed = preview;
    batch = null;
    fetchSummary = null;
    const finish = toasts.start(reviewed.retry ? 'operation.retry' : reviewed.command);
    const controller = new AbortController();
    const polling = new AbortController();
    progress = {
      id: '', state: 'running',
      items: reviewed.targets.map(target => ({ entityId: target.repository.id, status: 'pending', error: null })),
      plan: { plan: reviewed.plan, targets: reviewed.targets }
    };
    abort = controller;
    controller.signal.addEventListener('abort', () => polling.abort(), { once: true });
    void monitor(reviewed.plan.id, polling.signal);
    try {
      const result = await commandOutcome<Batch>('plan.apply', { planId: reviewed.plan.id }, workspaceId, 'execute', controller.signal);
      finish(result);
      if (result.data?.id) batch = result.data;
      else if (progress?.id) batch = progress;
      if (!result.ok) error = feedback('ui:status.commandFailed', result.errors.map(item => item.message).join(' '));
    } catch (cause) {
      finish('unconfirmed');
      if (progress?.id) batch = progress;
      error = feedback('ui:git.applyError', cause);
    } finally {
      polling.abort();
      preview = null;
      progress = null;
      cancelling = false;
      abort = null;
      busy = false;
    }
  }

  onMount(() => {
    const stop = watchChanges(scopes => {
      if (!scopes || scopes.includes('placements')) return refreshStatus(scopedIds, 'placements');
      if (scopes.includes('gitStatus')) return refreshStatus(scopedIds, 'cached');
    }, () => busy || statusBusy || paused, undefined, ['placements', 'gitStatus']);
    return () => {
      stop();
      abort?.abort();
      statusRequest?.abort();
    };
  });
</script>

{#snippet batchItems(result: Batch)}
  <ul>
    {#each result.items as item (item.entityId)}
      {@const path = result.plan?.targets.find(target => target.repository.id === item.entityId)?.path}
      <li>
        <span class="root-path">{path ?? repositories.find(repo => repo.id === item.entityId)?.desiredPath ?? item.entityId}</span>
        · {label($i18n.t, item.status)}
        {#if item.error}<p class="error">{item.error.message}</p>{/if}
      </li>
    {/each}
  </ul>
{/snippet}

{#snippet outcome()}
  {#if error}<p class="error" role="alert">{renderFeedback($i18n, error)}</p>{/if}
  {#if preview}
    <section class="plan-preview git-preview" aria-label={$i18n.t('ui:git.reviewGit')} bind:this={reviewSection} tabindex="-1">
      <h3>{$i18n.t(preview.retry ? 'ui:git.retryFailed' : 'ui:git.reviewGit')}</h3>
      <ul>
        {#each preview.targets as target}
          <li>
            <span class="root-path">{target.path}</span>
            {#if target.gitlab}<p>{$i18n.t('ui:gitlab.project')} <code>{target.gitlab}</code></p>{/if}
            {#if preview.arguments?.branch}<p>{$i18n.t('ui:gitlab.branch')} <code>{preview.arguments.branch}</code></p>{/if}
            {#if target.error}
              <p class="error">{$i18n.t('ui:git.itemBlocked', { error_message: target.error.message })}</p>
            {:else if target.checkoutRoute}
              {@const route = target.checkoutRoute}
              <p>{$i18n.t('ui:git.checkoutReadRemote', { repository: route.readRepository, remote: route.readRemote })}</p>
              {#if route.pushRepository && route.pushRemote && route.pushRef}
                <p>{$i18n.t('ui:git.checkoutPushRemote', { repository: route.pushRepository, remote: route.pushRemote, ref: route.pushRef })}</p>
              {/if}
            {:else if target.createParents?.length}
              <p>{$i18n.t('ui:git.createParents')}</p>
              <ul>
                {#each target.createParents as folder (folder)}<li class="root-path">{folder}</li>{/each}
              </ul>
            {/if}
          </li>
        {/each}
      </ul>
      <p>{$i18n.t('ui:git.reviewHint')}</p>
      <div class="workspace-actions">
        <button class="primary-button" onclick={apply} disabled={busy || !canApply(preview)}>{$i18n.t('ui:git.applyGit')}</button>
        {#if abort}
          <button onclick={stop} disabled={cancelling}>{$i18n.t('ui:git.cancelGit')}</button>
        {:else}
          <button onclick={closeReview} disabled={busy}>{$i18n.t('ui:projects.closePreview')}</button>
        {/if}
      </div>
    </section>
  {/if}
  {#if progress}
    <section class="plan-preview git-preview" aria-label={$i18n.t('ui:git.batchProgress')}>
      <h3>{$i18n.t('ui:git.batchProgress')}</h3>
      <p role="status">{$i18n.t('ui:git.progressCount', { completed: completedCount, total: progress.items.length })}</p>
      <progress max={progress.items.length} value={completedCount} aria-label={$i18n.t('ui:git.batchProgress')}></progress>
      {@render batchItems(progress)}
    </section>
  {/if}
  {#if fetchSummary}
    <section class="plan-preview git-preview" aria-label={$i18n.t('ui:git.batchProgress')}>
      <p role="status">{$i18n.t('ui:git.progressCount', { completed: fetchSummary.completed, total: fetchSummary.total })}</p>
      <progress max={fetchSummary.total} value={fetchSummary.completed} aria-label={$i18n.t('ui:git.batchProgress')}></progress>
      <p>{$i18n.t('ui:git.batchCounts', fetchSummary)}</p>
      {#if !busy}<a href="#/history">{$i18n.t('ui:app.history')}</a>{/if}
    </section>
  {/if}
  {#if batch && !preview?.retry}
    <section class="plan-preview git-preview">
      <div class="section-heading">
        <h3>{$i18n.t('ui:git.gitResult', { state: label($i18n.t, batch.state) })}</h3>
        <button type="button" onclick={() => { batch = null; }} disabled={busy}>{$i18n.t('ui:git.dismissResult')}</button>
      </div>
      <p>{$i18n.t('ui:git.batchCounts', {
        succeeded: batch.items.filter(item => item.status === 'succeeded').length,
        failed: failedIds.length,
        cancelled: batch.items.filter(item => item.status === 'cancelled').length
      })}</p>
      {@render batchItems(batch)}
      {#key batch.id}<CloneCompletion result={batch} {workspaceId} dismiss={() => { batch = null; }} />{/key}
      <div class="workspace-actions">
        {#if failedIds.length > 0 && batch.state !== 'running' && batch.state !== 'interrupted'}
          <button onclick={event => prepareFailedRetry(event.currentTarget)} disabled={busy}>{$i18n.t('ui:git.retryFailed')}</button>
        {/if}
        <a href={'#/history?operation=' + encodeURIComponent(batch.id)}>{$i18n.t('ui:git.viewOperation')}</a>
      </div>
    </section>
  {/if}
{/snippet}

{#if cloning}
  <section class="project-tool-panel" id="project-clone" aria-labelledby="project-clone-title">
    <div class="section-heading">
      <h2 id="project-clone-title" tabindex="-1">{$i18n.t(gitLab ? 'ui:gitlab.clone' : 'ui:git.cloneGitHub')}</h2>
      <button onclick={onclose} disabled={busy}>{$i18n.t('ui:projects.closePanel')}</button>
    </div>
    <form class="project-git-form" onsubmit={event => prepare(event, true)}>
      {#if gitLab}
        <label class="form-field">
          <span>{$i18n.t('ui:gitlab.project')}</span>
          <input value={gitLabInput} oninput={event => selectGitLab(event.currentTarget.value)}
            required disabled={busy} placeholder="group/subgroup/project" />
        </label>
        <GitLabProjectPicker project={gitLabSource?.identity ?? ''} onproject={selectGitLab}
          {branch} onbranch={selectBranch} {transport} disabled={busy} />
        {#if placementsError}<p class="error" role="alert">{renderFeedback($i18n, placementsError)}</p>{/if}
      {:else}
        <label class="form-field">
          <span>{$i18n.t('ui:git.githubRepo')}</span>
          <input bind:value={source} oninput={changeSource} required disabled={busy} placeholder="owner/repository" />
        </label>
      {/if}
      {#if matchingRepositories.length}
        <fieldset class="matching-repositories">
          <legend>{$i18n.t('ui:git.matchingRepositories')}</legend>
          <ul>
            {#each matchingRepositories as repo (repo.id)}
              {@const placementProblem = gitLab ? placementProblems.get(repo.id) : undefined}
              <li>
                {#if repo.actualPath === null && !separateClone && !placementProblem}
                  <label>
                    <input type="radio" name="existing-clone" value={repo.id} checked={existing?.id === repo.id}
                      disabled={busy} onchange={() => { existingId = repo.id; preview = null; }} />
                    <code>{repo.desiredPath}</code>
                  </label>
                  <button type="button" disabled={busy} onclick={event => onlink(repo, event.currentTarget)}>{$i18n.t('ui:git.linkExistingFolder')}</button>
                {:else}
                  <code>{repo.desiredPath}</code>
                  {#if placementProblem}<p class="error">{placementProblem}</p>{/if}
                  {#if repo.actualPath !== null}
                    <a href={'#/projects?' + new URLSearchParams({ workspace: workspaceId, repository: repo.id })}>{$i18n.t('ui:git.viewClonedProject')}</a>
                  {/if}
                {/if}
              </li>
            {/each}
          </ul>
          <label><input type="checkbox" bind:checked={separateClone} disabled={busy} onchange={() => preview = null} /> {$i18n.t('ui:git.separateClone')}</label>
        </fieldset>
      {/if}
      {#if canCreateClone}
      <label class="form-field">
        <span>{$i18n.t('ui:git.optionalName')}</span>
        <input bind:value={cloneName} oninput={() => preview = null} disabled={busy} />
      </label>
      <label class="form-field">
        <span>{$i18n.t('ui:manage.parent')}</span>
        <select bind:value={category} onchange={() => preview = null} disabled={busy}>
          <option value="root">{$i18n.t('ui:manage.root')}</option>
          {#each categories as item (item.id)}<option value={item.id}>{item.desiredPath}</option>{/each}
        </select>
      </label>
      {/if}
      <label class="form-field">
        <span>{$i18n.t('ui:git.cloneTransport')}</span>
        <select bind:value={transport} onchange={() => preview = null} disabled={busy}>
          <option value="https">HTTPS</option>
          <option value="ssh">{$i18n.t('ui:git.sshAgent')}</option>
        </select>
      </label>
      {#if cloneDestination}<p class="clone-destination">{$i18n.t('ui:git.destination')} <code class="root-path">{cloneDestination}</code></p>{/if}
      <button class="primary-button" disabled={busy || (!canCreateClone && !existing)}>
        {$i18n.t(!canCreateClone && existing ? 'ui:git.previewExistingClone' : 'ui:git.previewClone')}
      </button>
    </form>
    {@render outcome()}
  </section>
{/if}

<section id="git-work" aria-label={$i18n.t('ui:app.projects')}>
  <div class="project-meta">
    <div>
      {#if latestGitObservation}
        <p class="directory-note">{$i18n.t('ui:git.statusObserved')}
          <time datetime={latestGitObservation}>{observationTime.format(new Date(latestGitObservation))}</time>
        </p>
      {/if}
      {#if totals?.repositoryCount}
        <p>{$i18n.t('ui:git.statusSummary', {
          length: totals.repositoryCount,
          value: totals.incomingKnown,
          value_3: totals.outgoingKnown,
          length_4: totals.unknownCount
        })}</p>
      {/if}
      <p>{$i18n.t('ui:projects.trackingHint')}</p>
    </div>
  </div>
  <div class="project-action-row" class:selecting={selection.length > 0}>
    <form class="batch-actions" onsubmit={prepare}>
      <strong aria-live="polite">{$i18n.t('ui:projects.selected', { count: selection.length })}</strong>
      {#if selection.length}
        <button type="button" onclick={() => select([])} disabled={busy || paused}>{$i18n.t('ui:projects.clearSelection')}</button>
      {/if}
      <label class="operation-select">
        <span>{$i18n.t('ui:git.selectedOperation')}</span>
        <select class="operation-picker" bind:value={verb} onchange={() => preview = null} disabled={busy || paused}>
          <option value="fetch">{$i18n.t('ui:git.fetch')}</option>
          <option value="pull">{$i18n.t('ui:projects.pull')}</option>
          <option value="push">{$i18n.t('ui:projects.push')}</option>
          <option value="clone">{$i18n.t('ui:projects.cloneSelected')}</option>
        </select>
      </label>
      <button class:primary-button={canPreview} disabled={busy || paused || !canPreview}>{$i18n.t('ui:git.previewSelected')}</button>
    </form>
    <div class="project-actions">
      {#if selection.length || linkedCount}
        <button type="button" onclick={() => quickFetch(selection.length ? selection : null)} disabled={busy || paused}>
          {$i18n.t(selection.length > 0 ? 'ui:git.fetchNow' : 'ui:git.fetchAll')}
        </button>
      {/if}
      {#if repositoryCount}
        <button onclick={() => { preview = null; void refreshStatus(null); }} disabled={busy || statusBusy || paused} title={$i18n.t('ui:git.refreshStatusHint')}>{$i18n.t('ui:git.refreshStatus')}</button>
      {/if}
      {@render actions()}
    </div>
  </div>
  {#if selection.length > batchLimit}
    <p>{$i18n.t('ui:projects.batchLimit', { count: batchLimit })}</p>
  {/if}
  {#if !cloning && !paused}{@render outcome()}{/if}
  {#if statusError}<p class="error" role="alert">{renderFeedback($i18n, statusError)}</p>{/if}
  {@render children(selection, select, prepareRepositoryClone, id => void quickFetch([id]))}
  <div class="project-git-settings">
    <label class="operation-select">
      <span>{$i18n.t('ui:git.parallel')}</span>
      <input type="number" min="1" max="16" bind:value={concurrency}
        oninput={() => preview = null} disabled={busy || paused} />
    </label>
    {@render refreshPaths()}
  </div>
</section>

<style>
  .matching-repositories, .clone-destination { grid-column: 1 / -1; min-width: 0; }
  .matching-repositories { border: 1px solid var(--line); border-radius: .45rem; padding: .6rem .8rem; }
  .project-git-form .matching-repositories label { display: flex; align-items: baseline; }
  .matching-repositories ul { padding-inline-start: .75rem; }
  .matching-repositories li { display: flex; flex-wrap: wrap; align-items: center; gap: .5rem; margin-block: .35rem; }
  .clone-destination code { display: block; overflow-wrap: anywhere; }
  .project-action-row, .project-actions, .batch-actions, .operation-select, .project-meta, .project-git-settings {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.625rem 1rem;
  }
  .project-action-row { justify-content: space-between; padding-block: 1.375rem; }
  .batch-actions strong { padding-inline-end: 1rem; border-inline-end: 1px solid var(--line); }
  .operation-select { gap: 0.5rem 0.625rem; }
  .operation-select input[type="number"] { width: 4.25rem; min-width: 0; }
  .operation-select select.operation-picker { width: 9.125rem; max-width: 100%; }
  .project-meta {
    justify-content: space-between;
    padding-block: 0.875rem 0;
    color: var(--text-muted);
    font-size: var(--text-secondary);
  }
  .project-meta p { margin: 0; }
  .project-meta p + p { margin-block-start: 0.1875rem; }
  .project-git-form { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 0.875rem; margin-block-start: 1rem; }
  .project-git-form label { display: grid; gap: 0.375rem; }
  .project-git-form button { justify-self: start; }
  .git-preview { margin-block: 0.75rem 1.25rem; }
  @media (max-width: 45rem) {
    .batch-actions strong { padding: 0; border: 0; }
    .project-git-form { grid-template-columns: minmax(0, 1fr); }
  }
</style>
