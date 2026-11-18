<script lang="ts">
  import { onMount } from 'svelte';
  import { watchChanges } from './changes';
  import { command } from './api';
  import ProjectTree from './ProjectTree.svelte';
  interface Category { id: string; name: string; parentId: string | null; desiredPath: string; actualPath: string | null; identityVerified: boolean; unapplied: boolean }
  interface Repository { id: string; directoryName: string; categoryId: string | null; desiredPath: string; actualPath: string | null; identityVerified: boolean; unapplied: boolean }
  interface Catalog { name: string; categories: Category[]; repositories: Repository[] }
  interface Conflict { id: string; code: string; message: string; choices: string[] }
  interface Preview { command: string; willChangeProjectFiles: boolean; plan: { id: string; state: string; actions: { kind: string; from?: string; to?: string; path?: string }[]; conflicts: Conflict[] } }
  let { workspaceId, onchanged }: { workspaceId: string; onchanged: () => Promise<void> } = $props();
  let catalog = $state<Catalog | null>(null);
  let busy = $state(false); let error = $state(''); let message = $state('');
  let mode = $state('category.add'); let selected = $state(''); let name = $state(''); let parent = $state('root'); let relative = $state('');
  let policy = $state('keep-files'); let risk = $state(false); let preview = $state<Preview | null>(null); let resolutionName = $state(''); let resolutionChoice = $state('choose-placement');
  const describe = (cause: unknown) => cause instanceof Error ? cause.message : 'The file operation could not complete. Inspect operation history.';
  async function refresh(resetPlans = true) { if (resetPlans) { busy = true; error = ''; } if (resetPlans) preview = null; try { catalog = await command<Catalog>('category.list', {}, workspaceId); } catch (cause) { error = describe(cause); } finally { if (resetPlans) busy = false; } }
  function reset() { if (mode.endsWith('.add') || mode === 'workspace.remove') { selected = ''; name = ''; parent = 'root'; relative = ''; } risk = false; preview = null; message = ''; }
  function edit(kind: string, item: Category | Repository) { mode = `${kind}.edit`; selected = item.id; name = 'name' in item ? item.name : item.directoryName; parent = ('parentId' in item ? item.parentId : item.categoryId) ?? 'root'; relative = item.actualPath ?? ''; preview = null; message = ''; }
  function remove(kind: string, item: Category | Repository) { mode = `${kind}.remove`; selected = item.id; name = 'name' in item ? item.name : item.directoryName; policy = 'keep-files'; risk = false; preview = null; message = ''; }
  function bind(item: Repository) { mode = 'repo.bind'; selected = item.id; relative = item.actualPath ?? item.desiredPath; preview = null; }
  async function prepare(event: SubmitEvent) {
    event.preventDefault(); busy = true; error = ''; message = ''; preview = null;
    const args: Record<string, unknown> = {};
    if (mode.startsWith('category.') && mode !== 'category.add') args.categoryId = selected;
    if (mode.startsWith('repo.') && mode !== 'repo.add') args.repositoryId = selected;
    if (mode.endsWith('.remove')) { args.removalPolicy = policy; args.acknowledgeRisk = risk; }
    else if (mode === 'repo.bind') args.relativePath = relative;
    else { args[mode.startsWith('category.') ? 'name' : 'directoryName'] = name; args[mode.startsWith('category.') ? 'parentId' : 'categoryId'] = parent === 'root' ? null : parent; if (mode === 'repo.add') { args.relativePath = relative; if (!name) delete args.directoryName; } }
    try { preview = await command<Preview>(mode, args, workspaceId, 'plan'); resolutionName = name; }
    catch (cause) { error = describe(cause); } finally { busy = false; }
  }
  async function resolve() {
    if (!preview?.plan.conflicts[0]) return;
    busy = true; error = '';
    const decision: Record<string, unknown> = { conflictId: preview.plan.conflicts[0].id, choice: resolutionChoice };
    if (resolutionChoice === 'choose-placement') { if (resolutionName) decision.name = resolutionName; decision.parentId = parent === 'root' ? null : parent; if (mode === 'repo.bind') decision.relativePath = relative; }
    try { preview = await command<Preview>('plan.resolve', { planId: preview.plan.id, resolutions: [decision] }); }
    catch (cause) { error = describe(cause); } finally { busy = false; }
  }
  async function apply() {
    if (!preview) return;
    busy = true; error = '';
    try { await command('plan.apply', { planId: preview.plan.id }, workspaceId); preview = null; await refresh(); await onchanged(); message = 'Change applied. Review the updated actual paths below.'; }
    catch (cause) { preview = null; error = describe(cause) + ' Check operation history if work was interrupted.'; } finally { busy = false; }
  }
  async function cancel() { if (!preview) return; busy = true; try { await command('plan.cancel', { planId: preview.plan.id }); preview = null; } catch (cause) { error = describe(cause); } finally { busy = false; } }
  onMount(() => { void refresh(); });
  onMount(() => watchChanges(() => refresh(false), () => busy));
</script>

<section class="discovery-panel" aria-labelledby="manage-title">
  <div class="section-heading"><div><p class="eyebrow">CLASSIFICATIONS AND FILES</p><h3 id="manage-title">Organize registered projects</h3></div><button onclick={() => refresh()} disabled={busy}>Refresh project paths</button></div>
  <p class="section-copy">Renaming or moving a registered folder also moves its contents, including local uncommitted files. Review each plan before applying it. Occupied destinations are preserved.</p>
  {#if error}<p class="error" role="alert">{error}</p>{/if}{#if message}<p class="success-message" role="status">{message}</p>{/if}
  {#if catalog}
    <ProjectTree categories={catalog.categories} repositories={catalog.repositories} {busy} onedit={edit} onremove={remove} onbind={bind} />
    <form class="workspace-form" onsubmit={prepare}>
      <label for="file-command">Change to prepare</label><select id="file-command" bind:value={mode} onchange={reset} disabled={busy}><option value="category.add">Add category</option><option value="repo.add">Add an existing repository</option>{#if selected}<option value="category.edit" disabled={!selected.startsWith('cat_')}>Edit selected category</option><option value="category.remove" disabled={!selected.startsWith('cat_')}>Remove selected category</option><option value="repo.edit" disabled={!selected.startsWith('repo_')}>Edit selected repository</option><option value="repo.bind" disabled={!selected.startsWith('repo_')}>Verify selected repository binding</option><option value="repo.remove" disabled={!selected.startsWith('repo_')}>Remove selected repository</option>{/if}<option value="workspace.remove">Remove workspace from the list</option></select>
      {#if mode.endsWith('.remove')}
        <p>{mode === 'workspace.remove' ? 'Remove this workspace’s catalog entries. The workspace root is always preserved.' : `Remove ${name} and its catalog subtree.`}</p><label for="removal-policy">What happens to local folders?</label><select id="removal-policy" bind:value={policy} onchange={() => preview = null} disabled={busy}><option value="keep-files">Keep folders; remove from the list only</option><option value="quarantine">Move folders to recoverable quarantine</option></select>
        {#if policy === 'quarantine'}<label class="risk-option"><input type="checkbox" bind:checked={risk} onchange={() => preview = null} disabled={busy} />I acknowledge that Git status may be unknown, including uncommitted or unpushed work. Files stay recoverable in quarantine.</label>{/if}
      {:else}
        {#if mode !== 'repo.bind'}<label for="file-name">Directory name</label><input id="file-name" bind:value={name} oninput={() => preview = null} required={mode !== 'repo.add'} disabled={busy} /><label for="file-parent">Parent category</label><select id="file-parent" bind:value={parent} onchange={() => preview = null} disabled={busy}><option value="root">Workspace root</option>{#each catalog.categories as item}<option value={item.id}>{item.desiredPath}</option>{/each}</select>{/if}
        {#if mode === 'repo.add' || mode === 'repo.bind'}<label for="existing-repo">Existing repository path, relative to the workspace</label><input id="existing-repo" bind:value={relative} oninput={() => preview = null} required disabled={busy} />{/if}
      {/if}
      <button type="submit" disabled={busy}>Preview file change</button>
    </form>
  {/if}
  {#if preview}
    <div class="plan-preview"><h3>Review file change</h3>
      {#if preview.plan.state === 'blocked'}<p>This plan is blocked. Choose an allowed resolution; no conflicting folder will be overwritten.</p>{#each preview.plan.conflicts as conflict}<p class="error">{conflict.message}</p>{/each}<label for="conflict-choice">Conflict decision</label><select id="conflict-choice" bind:value={resolutionChoice} disabled={busy}>{#each preview.plan.conflicts[0].choices as choice}<option value={choice}>{choice === 'skip' ? 'Skip this change' : choice === 'bind-existing' ? 'Explicitly adopt the existing category folder' : 'Choose another placement'}</option>{/each}</select>{#if resolutionChoice === 'choose-placement'}<label for="resolution-name">New directory name</label><input id="resolution-name" bind:value={resolutionName} disabled={busy} />{/if}<button onclick={resolve} disabled={busy}>Create resolved plan</button>
      {:else}<p>{preview.willChangeProjectFiles ? 'This plan changes actual local folders.' : 'This plan updates the list and verified bindings.'}</p><ul>{#each preview.plan.actions as action}<li class="root-path">{action.kind}{action.from ? `: ${action.from}` : ''}{action.to ? ` → ${action.to}` : ''}{action.path ? `: ${action.path}` : ''}</li>{/each}</ul><div class="workspace-actions"><button class="primary-button" onclick={apply} disabled={busy}>Apply file change</button><button onclick={cancel} disabled={busy}>Cancel file plan</button></div>{/if}
    </div>
  {/if}
</section>
