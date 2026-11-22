<script lang="ts">
  import { latestRead, watchChanges } from './changes';
  import { onMount } from 'svelte';
  import { command } from './api';
  interface Receipt { operationId: string; workspaceId: string; entityId: string; originalRelativePath: string; state: string }
  interface Row { operation: { id: string; workspaceId: string; state: string; errors: { message: string }[] }; command: string; completedSteps: number; totalSteps: number; quarantine: Receipt[] }
  interface Plan { plan: { id: string; state: string; conflicts: { message: string }[] } }
  let rows = $state<Row[]>([]); let busy = $state(false); let error = $state(''); let destinations = $state<Record<string, string>>({}); let preview = $state<Plan | null>(null); let restoreWorkspace = $state('');
  const historyRead = latestRead(() => command<{ operations: Row[] }>('operation.list'), data => { rows = data.operations; });
  export async function refresh(silent = false) {
    if (!silent) { busy = true; error = ''; }
    try { await historyRead.refresh(); }
    catch (cause) { if (!silent || !busy) error = cause instanceof Error ? cause.message : 'Operation history is unavailable.'; }
    finally { if (!silent) busy = false; }
  }
  async function operate(id: string, action: string) { busy = true; error = ''; try { await command(`operation.${action}`, { operationId: id }); await refresh(); } catch (cause) { error = cause instanceof Error ? cause.message : 'The recorded operation could not continue.'; } finally { busy = false; } }
  async function restore(receipt: Receipt) { busy = true; error = ''; preview = null; const args: Record<string, unknown> = { operationId: receipt.operationId, entityId: receipt.entityId }; const destination = destinations[receipt.operationId + ':' + receipt.entityId]; if (destination) args.destination = destination; try { preview = await command<Plan>('trash.restore', args, receipt.workspaceId, 'plan'); restoreWorkspace = receipt.workspaceId; } catch (cause) { error = cause instanceof Error ? cause.message : 'Restoration could not be planned.'; } finally { busy = false; } }
  async function apply() { if (!preview) return; busy = true; error = ''; try { await command('plan.apply', { planId: preview.plan.id }, restoreWorkspace); preview = null; await refresh(); } catch (cause) { error = cause instanceof Error ? cause.message : 'Restoration stopped; inspect the recorded operation.'; } finally { busy = false; } }
  onMount(() => { void refresh(); });
  onMount(() => watchChanges(() => refresh(true), () => busy));
</script>
<section class="environment workspace-section" aria-labelledby="operations-title"><div class="section-heading"><div><p class="eyebrow">RECOVERY AND HISTORY</p><h2 id="operations-title">Local folder operations</h2></div><button onclick={() => refresh()} disabled={busy}>Refresh operation history</button></div><p class="section-copy">Interrupted work records actual completed moves. Resume checks the remaining work again. Stopping an operation keeps completed moves and leaves unapplied placements visible.</p>{#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if !rows.length}<p class="directory-note">No local file operations are recorded.</p>{/if}
  {#each rows as row (row.operation.id)}<div class="scan-candidate"><strong>{row.command} · {row.operation.state}</strong><p class="root-path">{row.operation.id}</p><small>{row.completedSteps} of {row.totalSteps} physical steps recorded</small>{#each row.operation.errors as problem}<p class="error">{problem.message}</p>{/each}{#if row.operation.state !== 'succeeded'}<div class="workspace-actions"><button onclick={() => operate(row.operation.id, 'resume')} disabled={busy}>Resume recorded work</button><button onclick={() => operate(row.operation.id, 'cancel')} disabled={busy}>Stop without rollback</button></div>{/if}
    {#each row.quarantine as receipt}<div class="plan-preview"><strong>Quarantine: {receipt.originalRelativePath}</strong><p>{receipt.state === 'restored' ? 'Restored' : 'Stored locally and available for recovery'}</p>{#if receipt.state !== 'restored'}<label for={`restore-${receipt.entityId}`}>Optional new relative destination</label><input id={`restore-${receipt.entityId}`} bind:value={destinations[receipt.operationId + ':' + receipt.entityId]} oninput={() => preview = null} disabled={busy} placeholder="Leave empty for the original placement" /><button onclick={() => restore(receipt)} disabled={busy}>Preview folder restore</button>{/if}</div>{/each}
  </div>{/each}
  {#if preview}<div class="plan-preview"><h3>Review folder restore</h3>{#if preview.plan.state === 'blocked'}{#each preview.plan.conflicts as conflict}<p class="error">{conflict.message}</p>{/each}<p>Choose a different registered destination and preview again. Occupied folders are preserved.</p>{:else}<p>Move this recorded subtree back to its absent destination and restore its catalog entries.</p><button class="primary-button" onclick={apply} disabled={busy}>Apply folder restore</button>{/if}</div>{/if}
</section>
