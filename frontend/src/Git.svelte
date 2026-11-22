<script lang="ts">
  import { watchChanges } from './changes';
  import { onMount } from 'svelte';
  import { command, commandOutcome } from './api';
  let { workspace }: { workspace: { id: string; name: string } } = $props();
  interface Status { repositoryId: string; branch: string | null; upstream: string | null; incoming: number | null; outgoing: number | null; state: string; fetchedAt: string | null; observedAt?: string; dirty: boolean; error: { message: string } | null }
  interface Repository { id: string; directoryName: string; desiredPath: string; actualPath: string | null }
  interface Plan { plan: { id: string }; targets: { repository: Repository; path: string; status: Status; error: { message: string } | null }[] }
  interface Batch { id: string; state: string; items: { entityId: string; status: string; error: { message: string } | null }[] }
  let repositories = $state<Repository[]>([]); let selected = $state<string[]>([]); let statuses = $state<Status[]>([]); let busy = $state(false); let error = $state(''); let preview = $state<Plan | null>(null); let batch = $state<Batch | null>(null); let verb = $state('fetch'); let source = $state(''); let cloneName = $state(''); let category = $state('root'); let transport = $state('https'); let concurrency = $state(4); let abort: AbortController | null = null;
  let refreshRequest = 0;
  async function refresh(silent = false, showCache = false) {
    const request = ++refreshRequest;
    if (!silent) { busy = true; error = ''; preview = null; }
    try {
      const list = await command<{ repositories: Repository[] }>('repo.list', {}, workspace.id);
      if (request !== refreshRequest) return;
      repositories = list.repositories;
      selected = selected.filter(id => repositories.some(r => r.id === id));
      if (showCache) {
        const cached = await command<{ repositories: Status[] }>('repo.status', { cached: true }, workspace.id).catch(() => null);
        if (request !== refreshRequest) return;
        if (cached) statuses = cached.repositories;
      }
      const next = await command<{ repositories: Status[] }>('repo.status', {}, workspace.id);
      if (request === refreshRequest) statuses = next.repositories;
    } catch (cause) {
      if (request === refreshRequest) error = cause instanceof Error ? cause.message : 'Git status could not be read.';
    } finally { if (!silent) busy = false; }
  }
  async function prepare(clone = false) { busy = true; error = ''; preview = null; batch = null; try { const args: Record<string, unknown> = clone ? { github: source, categoryId: category === 'root' ? null : category, transport, ...(cloneName ? { directoryName: cloneName } : {}) } : { repositoryIds: selected, concurrency }; preview = await command<Plan>(`repo.${clone ? 'clone' : verb}`, args, workspace.id, 'plan'); } catch (cause) { error = cause instanceof Error ? cause.message : 'Git work could not be planned.'; } finally { busy = false; } }
  async function apply() { if (!preview) return; busy = true; error = ''; abort = new AbortController(); try { const result = await commandOutcome<Batch>('plan.apply', { planId: preview.plan.id }, workspace.id, 'execute', abort.signal); if (result.data?.id) batch = result.data; if (!result.ok) error = result.errors.map(e => e.message).join(' '); if (result.ok) preview = null; } catch (cause) { error = cause instanceof Error ? cause.message : 'Git execution stopped. Inspect Git operation history before retrying.'; } finally { abort = null; busy = false; } }
  onMount(() => { void refresh(false, true); return () => abort?.abort(); });
  onMount(() => watchChanges(() => refresh(true), () => busy));
</script>
<section class="discovery-panel" aria-labelledby="git-title"><div class="section-heading"><div><p class="eyebrow">GIT WORK</p><h2 id="git-title">Branches and upstream commits</h2></div><button onclick={() => refresh()} disabled={busy}>Refresh Git status</button></div><p class="section-copy">Counts compare the current branch with its configured upstream. Refresh reads local tracking refs; Fetch checks the remote. Unknown counts are never zero. Pull requires a clean worktree and only fast-forwards.</p>
{#if error}<p class="error" role="alert">{error}</p>{/if}
{#if statuses.length}<p>Repositories: {statuses.length} · Incoming known: {statuses.reduce((n, s) => n + (s.incoming ?? 0), 0)} · Outgoing known: {statuses.reduce((n, s) => n + (s.outgoing ?? 0), 0)} · Unknown: {statuses.filter(s => s.incoming === null).length}</p>{/if}
{#each repositories as repository}{@const status = statuses.find(s => s.repositoryId === repository.id)}<div class="git-repository"><label class="risk-option"><input type="checkbox" value={repository.id} bind:group={selected} onchange={() => preview = null} disabled={busy} /><strong>{repository.desiredPath}</strong></label><p class="root-path">{repository.id}</p><small>Actual: {repository.actualPath ?? 'Not cloned or bound on this computer'}</small>{#if status}<p>{status.branch ?? 'No branch'} → {status.upstream ?? 'No upstream'} · Incoming {status.incoming ?? 'unknown'} · Outgoing {status.outgoing ?? 'unknown'} · {status.state === 'unavailable' ? 'Worktree unknown' : status.dirty ? 'Local changes' : 'Worktree checked'} · {status.state}</p><small>Last inspected: {status.observedAt ?? 'Not recorded'} · Last fetched: {status.fetchedAt ?? 'Not observed by Warigari'}</small>{#if status.error}<p class="error">{status.error.message}</p>{/if}{/if}</div>{/each}
<div class="workspace-form"><label for="git-operation">Selected Git operation</label><select id="git-operation" bind:value={verb} onchange={() => preview = null} disabled={busy}><option value="clone">Clone selected missing repositories</option><option value="fetch">Fetch</option><option value="pull">Pull (fast-forward only)</option><option value="push">Push (ordinary upstream push)</option></select><label for="git-concurrency">Parallel repositories</label><input id="git-concurrency" type="number" min="1" max="16" bind:value={concurrency} onchange={() => preview = null} disabled={busy} /><button onclick={() => prepare()} disabled={busy || !selected.length}>Preview selected Git work</button></div>
<details><summary>Clone a GitHub repository</summary><form class="workspace-form" onsubmit={event => { event.preventDefault(); void prepare(true); }}><label for="clone-source">GitHub owner/repository</label><input id="clone-source" bind:value={source} oninput={() => preview = null} required disabled={busy} placeholder="owner/repository" /><label for="clone-directory">Optional directory name</label><input id="clone-directory" bind:value={cloneName} oninput={() => preview = null} disabled={busy} /><label for="clone-category">Parent category ID or root</label><input id="clone-category" bind:value={category} oninput={() => preview = null} disabled={busy} /><label for="clone-transport">Clone transport</label><select id="clone-transport" bind:value={transport} onchange={() => preview = null} disabled={busy}><option value="https">HTTPS</option><option value="ssh">SSH agent</option></select><button disabled={busy}>Preview clone</button></form></details>
{#if preview}<div class="plan-preview"><h3>Review Git work</h3>{#each preview.targets as target}<p class="root-path">{target.path} · {target.repository.id}</p>{#if target.error}<p class="error">This selected item cannot run: {target.error.message}</p>{/if}{/each}<p>Only this captured selection runs. Independent items may succeed even if another fails. Completed work is preserved on cancellation.</p><button class="primary-button" onclick={apply} disabled={busy}>Apply Git plan</button>{#if busy}<button onclick={() => abort?.abort()}>Cancel current Git request</button>{/if}</div>{/if}
{#if batch}<div class="plan-preview"><h3>Git result: {batch.state}</h3><p class="root-path">{batch.id}</p>{#each batch.items as item}<p class="root-path">{item.entityId}: {item.status}</p>{#if item.error}<p class="error">{item.error.message}</p>{/if}{/each}<p>Refresh Git status to see the latest counts. Use Git operation history for explicit selective retry.</p></div>{/if}
</section>
