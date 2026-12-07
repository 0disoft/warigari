import type { SyncStatus } from './api';

export const restoreStages = ['account', 'connection', 'download', 'roots', 'projects'] as const;
export const offlineStages = ['roots', 'projects'] as const;
export const restoreStageLabels = {
  account: 'ui:restore.account',
  connection: 'ui:restore.connection',
  download: 'ui:restore.download',
  roots: 'ui:restore.roots',
  projects: 'ui:restore.projects'
} as const;

export function createRestoreFlow(inputs: {
  restoring: () => boolean;
  offlineRestore: () => boolean;
  status: () => SyncStatus | null;
  connected: () => SyncStatus['configuration'] | null;
  targetWorkspaceId: () => string | null;
}) {
  let restoreAccountReady = $state(false);
  const stage = $derived.by(() => {
    const status = inputs.status();
    if (inputs.offlineRestore()) {
      if (!status) return null;
      return status.unconfiguredWorkspaces.some(ws => ws.id === inputs.targetWorkspaceId()) ? 'roots' : 'done';
    }
    if (!restoreAccountReady) return 'account';
    if (!status) return null;
    const connected = inputs.connected();
    if (!connected) return 'connection';
    if (!connected.remoteRevision) return 'download';
    return status.unconfiguredWorkspaces.length ? 'roots' : 'done';
  });
  const index = $derived(stage === 'done' ? restoreStages.indexOf('projects')
    : stage === null ? 1 : restoreStages.indexOf(stage));
  let lastRestoreStage: typeof stage = null;

  $effect(() => {
    if (!inputs.restoring()) {
      lastRestoreStage = null;
      restoreAccountReady = false;
      return;
    }
    if (!stage || stage === lastRestoreStage) return;
    const previous = lastRestoreStage;
    lastRestoreStage = stage;
    if (previous === null) return;
    const frame = requestAnimationFrame(() => {
      document.getElementById('restore-step-title')?.focus();
    });
    return () => cancelAnimationFrame(frame);
  });

  return {
    get stage() { return stage; },
    get index() { return index; },
    accountReady(value: boolean) { restoreAccountReady = value; }
  };
}
