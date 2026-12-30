import { invalidatesWorkbench, refreshWorkbench, type WorkbenchRevisions } from './changes';
export interface Envelope<T> {
  apiVersion: number;
  requestId: string;
  ok: boolean;
  status: string;
  data: T;
  errors: { code: string; message: string }[];
}

export interface Version {
  version: string;
  phase: number;
  packaged?: boolean;
  archiveUpdates?: boolean;
  platform: string;
  architecture: string;
  implementedCommands: string[];
}

export interface Doctor {
  ready: boolean;
  checks: { name: string; status: string; path?: string; message: string }[];
  directories: Record<string, string>;
}

export interface Workspace {
  id: string;
  name: string;
  root: string;
  categoryCount: number;
  repositoryCount: number;
  bindingCount: number;
  hasUnapplied: boolean;
}

export interface WorkspaceListing {
  activeWorkspaceId: string | null;
  workspaces: Workspace[];
}

export interface PendingPlacement {
  workspaceId: string;
  entityId: string;
  kind: 'category' | 'repository';
  desiredPath: string;
  action: 'category.place' | 'repo.place' | 'repo.clone' | 'local-binding';
  state: 'pending' | 'recorded' | 'verified' | 'needs-verification';
  batchable: boolean;
}

export interface SyncStatus {
  connected: boolean;
  configuration: {
    repository: { owner: string; name: string };
    branch: string;
    transport: string;
    remoteRevision: string | null;
  } | null;
  catalogRevision: string;
  localRevision: string;
  pending: number;
  recorded: number;
  pendingCategories: number;
  workspaces: { id: string; name: string; pending: number; recorded: number }[];
  unconfiguredWorkspaces: { id: string; name: string }[];
  orphanBindings: {
    workspaceId: string;
    root: string;
    binding: { entityId: string; actualRelativePath: string };
  }[];
}

export interface PlacementPage {
  page: number;
  pageCount: number;
  pageSize: number;
  total: number;
  rows: PendingPlacement[];
}

export interface SyncPlacements {
  summary: SyncStatus;
  page?: PlacementPage;
  requested: PendingPlacement[];
}

export interface AutoSyncCheck {
  trigger?: CheckSource | 'retry';
  connection?: string;
  startedAt: string;
  finishedAt: string;
  state: 'unconfigured' | 'no-catalog' | 'current' | 'applied' | 'conflict' | 'failed' | 'waiting' | 'blocked';
  commit?: string;
  instanceId: string;
  source?: CheckSource;
  errorCode?: string;
}

export interface CatalogAutoUploadSetting {
  connection: string;
  enabled: boolean;
  hasBaseline: boolean;
}

export interface CatalogTransferRecovery {
  phase: 'before-remote' | 'awaiting-local-acceptance' | 'remote-unconfirmed' | 'remote-confirmed' | 'local-accepted';
  nextAction: 'none' | 'wait-or-stop' | 'fresh-review' | 'verify-and-resume';
  inspectionError?: { code?: string; message: string };
}

export interface CatalogAutomationIssue {
  errorCode?: string;
  operationId?: string;
  recovery?: CatalogTransferRecovery;
}

export interface CatalogAutoUploadActivity extends CatalogAutoUploadSetting, CatalogAutomationIssue {
  state: 'off' | 'paused' | 'baseline-required' | 'idle' | 'waiting' | 'uploading' | 'uploaded' | 'current' | 'conflict' | 'failed' | 'blocked';
  nextAttemptAt?: string;
  commit?: string;
}

export interface AutoSyncActivity extends CatalogAutomationIssue {
  upload?: CatalogAutoUploadActivity;
  state: 'disabled' | 'waiting' | AutoSyncCheck['state'];
  appliedDownloads: number;
  instanceId: string;
  checking?: boolean;
  nextCheckAt?: string;
  nextRegularAt?: string;
  nextRetryAt?: string;
  connection?: string;
  lastAttempt?: AutoSyncCheck;
  lastSuccess?: AutoSyncCheck;
  checks?: AutoSyncCheck[];
  revisions?: WorkbenchRevisions;
  historyWriteFailed?: boolean;
}

export type CheckSource = 'startup' | 'interval' | 'manual' | 'unknown';
export interface CheckRecord {
  startedAt: string;
  finishedAt: string;
  state: string;
  source: CheckSource;
  instanceId: string;
  commit?: string;
  version?: string;
  errorCode?: string;
  errorMessage?: string;
}
export interface CheckHistory {
  catalog: CheckRecord[];
  archive: CheckRecord[];
}

let csrf = '';

export type VaultEntryChange = 'unchanged' | 'added' | 'updated' | 'deleted';
export type VaultMergeSide = 'local' | 'remote';

export interface VaultMergePreview {
  review: string;
  available: boolean;
  entries?: { name: string; local: VaultEntryChange; remote: VaultEntryChange; conflict: boolean }[];
}

export interface VaultStatus {
  scope: string;
  initialized: boolean;
  localChanges: boolean;
  remembered: boolean;
  canRemember: boolean;
  revision?: string;
  entryNames?: string[];
  namedEntryFormat?: boolean;
  outcome: string;
  encryptedBackup?: string;
  merge?: VaultMergePreview;
}

export type VaultAction =
  | { action: 'list' | 'unlock' | 'lock' | 'download' | 'merge-preview' }
  | { action: 'download'; confirmed: true; keepBackup: true; review: string }
  | { action: 'merge'; confirmed: true; review: string; choices: Record<string, VaultMergeSide> }
  | { action: 'upload'; confirmed: true; revision: string }
  | { action: 'add'; name: string; value: string; revision: string }
  | { action: 'update'; name: string; newName?: string; value?: string; revision: string }
  | { action: 'remove'; name: string; revision: string; confirmed: true };

async function read<T>(response: Response): Promise<T> {
  const result = (await response.json()) as Envelope<T>;
  if (!response.ok || !result.ok)
    throw Object.assign(new Error(
      result.errors?.[0]?.message ?? 'The local service could not complete this request.'
    ), { code: result.errors?.[0]?.code });
  return result.data;
}

export interface WorkspaceTransferDocument {
  format: string;
  schemaVersion: number;
  catalog: { sources?: { id: string; origin: { provider: string; project: string } | null }[]; workspaces: {
    id: string; name: string;
    categories: { id: string; name: string; parentId: string | null }[];
    repositories?: { id: string; directoryName: string; categoryId: string | null; github: object | null }[];
    placements?: { id: string; directoryName: string; categoryId: string | null; sourceId: string }[];
  }[] };
}

export interface WorkspaceImportReview {
  review: string;
  workspaceId: string;
  workspaceName: string;
  created: boolean;
  categories: number;
  repositories: number;
  conflicts: { code: 'id' | 'path' | 'workspace-name'; entityId: string; path: string; existingId?: string }[];
  applied: boolean;
}

export async function exportWorkspace(workspace: string, category = '', signal?: AbortSignal): Promise<WorkspaceTransferDocument> {
  const query = new URLSearchParams({ workspaceId: workspace });
  if (category) query.set('categoryId', category);
  return read(await fetch('/api/v1/workspace-transfer?' + query, { credentials: 'same-origin', signal }));
}

export async function importWorkspace(file: File, review?: string, signal?: AbortSignal): Promise<WorkspaceImportReview> {
  return read(await fetch('/api/v1/workspace-transfer', {
    method: 'POST', credentials: 'same-origin', signal, body: file,
    headers: { 'Content-Type': 'application/json', 'X-Warigari-CSRF': csrf, ...(review ? { 'X-Warigari-Import-Review': review } : {}) },
  }));
}

export type WorkspaceBundleReview = WorkspaceImportReview & { pins: number; mappings: number };

export async function exportWorkspaceBundle(options: {
  workspaceId: string; categoryId?: string; repositoryIds: string[]; gitLabRepositoryIds: string[]; transport?: 'https' | 'ssh';
}, signal?: AbortSignal): Promise<unknown> {
  return read(await fetch('/api/v1/workspace-bundle?phase=export', {
    method: 'POST', credentials: 'same-origin', signal, body: JSON.stringify(options),
    headers: { 'Content-Type': 'application/json', 'X-Warigari-CSRF': csrf }
  }));
}

export async function importWorkspaceBundle<T>(file: File, phase: 'structure' | 'mappings' | 'checkouts' | 'checkout-overview',
  review?: string, approved: string[] = [], signal?: AbortSignal): Promise<T> {
  const query = new URLSearchParams({ phase });
  if (phase === 'checkout-overview') query.set('includeCheckoutHeads', 'true');
  for (const id of approved) query.append('approve', id);
  return read(await fetch('/api/v1/workspace-bundle?' + query, {
    method: 'POST', credentials: 'same-origin', signal, body: file,
    headers: { 'Content-Type': 'application/json', 'X-Warigari-CSRF': csrf, ...(review ? { 'X-Warigari-Import-Review': review } : {}) }
  }));
}

export interface RehearsalOptions {
  root?: string;
  repositoryIds?: string[];
  credentialNames?: string[];
  checkRemotes: boolean;
  remoteCursor?: string;
  transport?: 'https' | 'ssh';
}

export async function rehearseBundle<T>(file: File, options: RehearsalOptions, signal?: AbortSignal): Promise<T> {
  const query = new URLSearchParams({ phase: 'rehearse', checkRemotes: String(options.checkRemotes) });
  if (options.root) query.set('root', options.root);
  if (options.remoteCursor) query.set('remoteCursor', options.remoteCursor);
  if (options.transport) query.set('transport', options.transport);
  for (const name of options.credentialNames ?? []) query.append('credentialName', name);
  for (const id of options.repositoryIds ?? []) query.append('repositoryId', id);
  return read(await fetch('/api/v1/workspace-bundle?' + query, {
    method: 'POST', credentials: 'same-origin', signal, body: file,
    headers: { 'Content-Type': 'application/json', 'X-Warigari-CSRF': csrf }
  }));
}

export interface RestoreSelectionEntry {
  id: string;
  previousPath: string;
  desiredPath?: string;
  actualPath?: string;
  state: 'pending' | 'connected' | 'conflict' | 'missing' | 'unconfirmed' | 'local-only';
  moved: boolean;
}

export interface RestoreSelection {
  workspaceId: string;
  revision: string;
  limit: number;
  entries: RestoreSelectionEntry[];
}

export async function readRestoreSelection(workspace: string, signal?: AbortSignal): Promise<RestoreSelection> {
  return read(await fetch('/api/v1/restore-selection?' + new URLSearchParams({ workspaceId: workspace, view: 'metadata' }), {
    credentials: 'same-origin', signal,
  }));
}

export async function saveRestoreSelection(workspace: string, revision: string, repositoryIds: string[]): Promise<RestoreSelection> {
  return read(await fetch('/api/v1/restore-selection', {
    method: 'POST', credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json', 'X-Warigari-CSRF': csrf },
    body: JSON.stringify({ workspaceId: workspace, expectedRevision: revision, repositoryIds, metadataOnly: true }),
  }));
}

export interface RestoreProject {
  id: string;
  actualPath: string | null;
  desiredPath: string;
  identityVerified: boolean;
  clonable: boolean;
  canSetGitLab?: boolean;
  state: Exclude<RestoreSelectionEntry['state'], 'missing'>;
}

export interface RestoreInventoryPage {
  workspaceId: string;
  root: string;
  catalogRevision: string;
  localRevision: string;
  page: number;
  pageCount: number;
  total: number;
  repositories: RestoreProject[];
}

export interface RestoreOutcome {
  workspaceId: string;
  root: string;
  catalogRevision: string;
  localRevision: string;
  clone: {
    planId: string;
    operationId: string;
    state: string;
    items: {
      repositoryId: string;
      path: string;
      state: 'connected' | 'failed' | 'cancelled' | 'unconfirmed';
      journalState: string;
    }[];
  } | null;
}

export async function readRestoreInventory(workspace: string, search: string, page: number,
  onlySelected: boolean, repositoryIds: string[], signal: AbortSignal): Promise<RestoreInventoryPage> {
  return read(await fetch('/api/v1/restore-inventory', {
    method: 'POST', credentials: 'same-origin', signal,
    headers: { 'Content-Type': 'application/json', 'X-Warigari-CSRF': csrf },
    body: JSON.stringify({ workspaceId: workspace, search, page, onlySelected, repositoryIds }),
  }));
}

export interface SavedRestoreCheckout {
  relativePath: string;
  directoryIdentity: string;
  branch: string | null;
  dirty: boolean | null;
}

export interface SavedRestoreReviewRow extends RestoreSelectionEntry {
  action: 'connected' | 'existing' | 'clone' | 'attention';
  reason?: 'missing' | 'local-only' | 'incomplete' | 'ambiguous' | 'conflict' | 'unconfirmed' | 'pending';
  checkoutGroup?: string;
  problem?: { code: string; message: string };
}

export interface SavedRestoreReviewResult {
  workspaceId: string;
  selectionRevision: string;
  catalogRevision: string;
  localStateRevision: string;
  scanComplete: boolean | null;
  projects: SavedRestoreReviewRow[];
  checkouts: Record<string, SavedRestoreCheckout[]>;
  cloneGroups: string[][];
}

export interface RestoreProgress {
  workspaceId: string;
  selectionRevision: string;
  groups: {
    planId: string;
    operationId?: string;
    command: 'repo.bind' | 'repo.clone';
    state: 'complete' | 'partial' | 'running' | 'needs-review';
    observedAt: string;
    items: { repositoryId: string; path: string; state: 'complete' | 'remaining' | 'needs-review' }[];
  }[];
}

export interface RestoreNextAction {
  repositoryId: string;
  kind: 'connected' | 'choose-checkout' | 'preview-clone' | 'review-placement' | 'scan-incomplete' |
    'wait-for-restore' | 'review-recovery' | 'attention';
  alternativeClone?: boolean;
  operationId?: string;
}

export interface RestoreNext {
  review: SavedRestoreReviewResult;
  actions: RestoreNextAction[];
  cloneGroups: string[][];
}

export function readRestoreNext(
  workspaceId: string, selection: ({ selectionRevision: string } | { repositoryIds: string[] }) & { preferredOnly?: boolean }, signal?: AbortSignal
): Promise<RestoreNext> {
  return command<RestoreNext>('workspace.restore-next', selection, workspaceId, 'execute', signal);
}

export interface RestorePlacementAttempt {
  state: 'complete' | 'remaining' | 'running' | 'needs-review';
  path?: string;
  planId?: string;
  operationId?: string;
  jobId?: string;
}

export interface RestorePlacement {
  handoffState?: 'matched' | 'mismatched' | 'unlinked' | 'excluded' | 'unverified';
  checkoutHeads?: Record<string, string>;
  savedBranch?: string;
  comparison?: { relation: 'same' | 'ahead' | 'behind' | 'diverged' | 'unknown'; localOnly?: number; savedOnly?: number };
  key: string;
  repositoryId?: string;
  workspaceId?: string;
  path?: string;
  actualPath?: string;
  origin?: string;
  remote?: string;
  role?: 'origin' | 'upstream';
  revision?: string;
  currentHead?: string;
  transport?: 'https' | 'ssh';
  state: 'connected' | 'bind' | 'clone' | 'attention';
  reason?: string;
  problem?: { code: string; message: string };
  checkouts?: SavedRestoreCheckout[];
  canClone?: boolean;
  next: Omit<RestoreNextAction, 'repositoryId'>;
  previous?: RestorePlacementAttempt;
}

export interface RestoreOverview {
  rows: RestorePlacement[];
}

export interface WorkspaceRestoreOverview extends RestoreOverview {
  workspaceId: string;
  selectionRevision?: string;
  catalogRevision: string;
  localStateRevision: string;
  scanComplete?: boolean;
  cloneGroups?: string[][];
}

export interface ProfileRestoreOverview extends RestoreOverview {
  sessionProblem?: { code: string; message: string };
  profileId: string;
  profileRevision: string;
  review: string;
}

export async function readVault(signal?: AbortSignal): Promise<VaultStatus> {
  return read(await fetch('/api/v1/vault', { credentials: 'same-origin', signal }));
}

export interface GitProgress {
  id: string;
  state: string;
  items: { entityId: string; status: string; error: { message: string } | null }[];
}

export async function readGitProgress(planId: string, signal: AbortSignal) {
  const query = new URLSearchParams({ planId });
  return read<{ progress: GitProgress | null }>(
    await fetch(`/api/v1/git-progress?${query}`, { credentials: 'same-origin', signal })
  );
}

export async function readOperationHistory<T>(query: URLSearchParams) {
  return read<T>(await fetch(`/api/v1/operation-history?${query}`, { credentials: 'same-origin' }));
}

export async function readSyncTransferHistory<T>() {
  return read<T>(await fetch('/api/v1/sync-history', { credentials: 'same-origin' }));
}

export type PublicationMetadata =
  | { description: string; homepage: string; topics: string[]; skipMetadata?: false }
  | { skipMetadata: true };

export async function reviewPublication<T>(workspaceId: string, folder: PublicationMetadata & { relativePath: string; owner: string; name: string }) {
  return read<T>(await fetch('/api/v1/publication-preview', {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json', 'X-Warigari-CSRF': csrf },
    body: JSON.stringify({ workspaceId, ...folder })
  }));
}

export async function manageVault(action: VaultAction, recoveryCode?: string, signal?: AbortSignal): Promise<VaultStatus> {
  return read(await fetch('/api/v1/vault', {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json', 'X-Warigari-CSRF': csrf },
    body: JSON.stringify({ ...action, ...(recoveryCode ? { recoveryCode } : {}) }),
    signal
  }));
}

export async function readRepositoryArchives(workspaceId: string, signal: AbortSignal) {
  const query = new URLSearchParams({ workspaceId });
  const response = await fetch(`/api/v1/repository-archives?${query}`, { credentials: 'same-origin', signal });
  return read<{ archivedIds: string[]; partial: boolean }>(response);
}

export async function openRepositoryFolder(workspaceId: string, repositoryId: string) {
  await accessRepositoryFolder(workspaceId, repositoryId);
}

export async function accessRepositoryFolder(workspaceId: string, repositoryId: string, action?: 'terminal' | 'editor' | 'path' | 'prepared-terminal' | 'prepared-editor', review?: string) {
  const response = await fetch('/api/v1/repository-folder', {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json', 'X-Warigari-CSRF': csrf },
    body: JSON.stringify({ workspaceId, repositoryId, review, ...(action ? { action } : {}) })
  });
  return read<{ opened?: boolean; path?: string; launcherExited?: boolean }>(response);
}

export interface WorkspaceFolder {
  path: string;
  hasContents: boolean;
  writeAccess: 'writable' | 'not-writable' | 'unverified';
}

export async function requestWorkspaceFolder<T>(
  args: { action: 'choose' | 'inspect' | 'create'; path?: string; name?: string; workspaceId?: string },
  signal?: AbortSignal
): Promise<T> {
  const response = await fetch('/api/v1/workspace-folder', {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json', 'X-Warigari-CSRF': csrf },
    body: JSON.stringify(args),
    signal
  });
  return read<T>(response);
}

let observedRevision = '';
export async function readAutoSync(signal: AbortSignal, wait = false): Promise<AutoSyncActivity | null> {
  const response = await fetch('/api/v1/auto-sync', {
    credentials: 'same-origin', signal, headers: { 'X-Warigari-Check-Details': '1', 'X-Warigari-Observe': '1', 'X-Warigari-After': wait ? observedRevision : '' },
  });
  observedRevision = response.headers.get('X-Warigari-Revision') ?? '';
  return response.status === 401 ? null : read(response);
}

export async function saveCatalogAutoUpload(connection: string, enabled: boolean): Promise<CatalogAutoUploadSetting> {
  return read(await fetch('/api/v1/auto-upload', {
    method: 'PUT', credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json', 'X-Warigari-CSRF': csrf },
    body: JSON.stringify({ connection, enabled })
  }));
}

export interface ArchiveUpdateActivity {
  state: 'unsupported' | 'disabled' | 'waiting' | 'checking' | 'checked' | 'failed' | 'restart-required';
  lastCheckAt?: string;
  nextCheckAt?: string;
  installedVersion?: string;
  historyWriteFailed?: boolean;
}

export interface LoginStartupStatus {
  state: 'enabled' | 'disabled' | 'multiple' | 'not-found' | 'unavailable';
  source: 'windows-tasks' | '';
  entries?: { name: string; enabled: boolean }[];
  timeline?: {
    taskStartedAt?: string;
    runId?: string;
    stages?: LoginStartupStage[];
  };
}

export interface LoginStartupStage {
  kind: string;
  at: string;
  pid?: number;
  exitCode?: number;
  state?: string;
  commit?: string;
  errorCode?: string;
}

export interface ToolOption {
  id: string;
  label: string;
  available: boolean;
}

export interface ToolPreferences {
  terminal: string;
  editor: string;
  terminals: ToolOption[];
  editors: ToolOption[];
}

export async function readArchiveUpdate(signal: AbortSignal): Promise<ArchiveUpdateActivity> {
  return read(await fetch('/api/v1/archive-update', { credentials: 'same-origin', signal }));
}

export async function readLoginStartup(signal: AbortSignal): Promise<LoginStartupStatus> {
  return read(await fetch('/api/v1/login-startup', { credentials: 'same-origin', signal }));
}

export async function readToolPreferences(signal?: AbortSignal): Promise<ToolPreferences> {
  return read(await fetch('/api/v1/tool-preferences', { credentials: 'same-origin', signal }));
}

export async function saveToolPreferences(update: { terminal?: string; editor?: string }): Promise<ToolPreferences> {
  return read(
    await fetch('/api/v1/tool-preferences', {
      method: 'PUT',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-Warigari-CSRF': csrf },
      body: JSON.stringify(update)
    })
  );
}

export async function renewSession(signal: AbortSignal): Promise<boolean> {
  const response = await fetch('/api/v1/session/activity', {
    method: 'POST', credentials: 'same-origin', headers: { 'X-Warigari-CSRF': csrf }, signal
  });
  if (response.status === 401) return false;
  await read(response);
  return true;
}

interface SessionDetails { csrfToken: string; instanceId: string }

export async function connect(): Promise<string> {
  const token = new URLSearchParams(location.hash.slice(1)).get('bootstrap');
  if (token) history.replaceState(null, '', location.pathname);
  const session = token
    ? await read<SessionDetails>(
        await fetch('/api/v1/session/bootstrap', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ token }),
          credentials: 'same-origin'
        })
      )
    : await read<SessionDetails>(
        await fetch('/api/v1/session', { credentials: 'same-origin' })
      );
  csrf = session.csrfToken;
  return session.instanceId;
}

export async function command<T>(
  name: string,
  args: Record<string, unknown> = {},
  workspaceId?: string,
  mode = 'execute',
  signal?: AbortSignal
): Promise<T> {
  const result = await commandOutcome<T>(name, args, workspaceId, mode, signal);
  if (!result.ok)
    throw new Error(
      result.errors?.[0]?.message ?? 'The local service could not complete this request.'
    );
  return result.data;
}

export async function disconnect(): Promise<void> {
  await read(
    await fetch('/api/v1/session', {
      method: 'DELETE',
      credentials: 'same-origin',
      headers: { 'X-Warigari-CSRF': csrf }
    })
  );
  csrf = '';
  try { sessionStorage.removeItem('warigari.jobs'); } catch { /* Optional tab storage. */ }
}

import { writable } from 'svelte/store';

type JobNotice = { id: string; command: string; state: 'pending' | 'running' | 'unknown' | 'interrupted' | 'succeeded' | 'failed' };
export const jobNotices = writable<JobNotice[]>([]);
function notice(id: string, command: string, state: JobNotice['state']) {
  jobNotices.update(rows => {
    const next = [{ id, command, state }, ...rows.filter(row => row.id !== id)];
    const active = next.filter(r => ['running','pending','unknown'].includes(r.state)).slice(0, 32);
    try { sessionStorage.setItem('warigari.jobs', JSON.stringify(active.map(({ id, command }) => ({ id, command })))); } catch { /* Optional tab storage. */ }
    return [...active, ...next.filter(r => !['running','pending','unknown'].includes(r.state)).slice(0, 8)];
  });
}

interface ApprovedJob<T> {
  id: string;
  state: 'queued' | 'running' | 'completed' | 'interrupted';
  result?: Envelope<T>;
}

function openJobSession(signal?: AbortSignal) {
  return fetch('/api/v1/session/jobs', {
    method: 'POST', credentials: 'same-origin', signal,
    headers: { 'X-Warigari-CSRF': csrf }
  });
}

type JobAction =
  | { action: 'submit'; intent: { command: string; arguments: Record<string, unknown>; workspaceId?: string } }
  | { action: 'run' | 'show' };

function prepareJobRequest<T>(id: string, action: JobAction, signal?: AbortSignal) {
  const request = {
    method: 'POST', credentials: 'same-origin', signal,
    headers: { 'Content-Type': 'application/json', 'X-Warigari-CSRF': csrf },
    body: JSON.stringify({
      apiVersion: 2,
      requestId: action.action === 'submit' ? id : `req_${crypto.randomUUID()}`,
      action: action.action,
      ...(action.action === 'submit' ? { intent: action.intent } : { jobId: id })
    })
  } satisfies RequestInit;
  return async (): Promise<Envelope<ApprovedJob<T>>> => {
    const response = await fetch('/api/v2/jobs', request);
    return response.json();
  };
}

async function approvedCommand<T>(
  id: string, command: string, args: Record<string, unknown>, workspaceId?: string, signal?: AbortSignal,
  onAccepted?: (jobId: string) => void
): Promise<Envelope<T>> {
  async function job(action: 'submit' | 'run' | 'show') {
    const send = prepareJobRequest<T>(id, action === 'submit'
      ? { action, intent: { command, arguments: args, ...(workspaceId ? { workspaceId } : {}) } }
      : { action }, signal);
    for (let retries = 0; ; retries++) {
      const result = await send();
      if (result.ok && result.apiVersion === 2) return result.data;
      if (action !== 'show' || result.errors?.[0]?.code !== 'STATE_LOCKED' || retries >= 3) {
        throw new Error(result.errors?.[0]?.message ?? 'The approved job response is unavailable.');
      }
      // Reading the accepted job is safe to retry when its worker owns the store.
      await new Promise(resolve => setTimeout(resolve, 500));
      signal?.throwIfAborted();
    }
  }
  let accepted = false;
  let interrupted = false;
  try {
    const session = await openJobSession(signal);
    if (!session.ok) {
      const error = (await session.json()) as Envelope<unknown>;
      throw new Error(error.errors?.[0]?.message ?? 'The approved job session is unavailable.');
    }
    let state = await job('submit');
    accepted = true;
    notice(id, command, state.state === 'queued' ? 'pending' : 'running');
    onAccepted?.(state.id);
    if (state.state === 'queued') state = await job('run');
    if (state.state === 'running') notice(id, command, 'running');
    while (state.state === 'queued' || state.state === 'running') {
      await new Promise(resolve => setTimeout(resolve, 500));
      signal?.throwIfAborted();
      const previous = state.state;
      state = await job('show');
      if (previous === 'queued' && state.state === 'running') notice(id, command, 'running');
    }
    if (state.result) {
      notice(id, command, state.result.ok ? 'succeeded' : 'failed');
      return state.result;
    }
    interrupted = true;
    notice(id, command, 'interrupted');
    throw new Error('The job was interrupted. Inspect the underlying operation before retrying.');
  } catch (cause) {
    if (accepted && !interrupted && csrf) notice(id, command, 'unknown');
    if (signal?.aborted) throw cause;
    throw new Error(`${cause instanceof Error ? cause.message : String(cause)} (job ${id})`);
  }
}

export async function applySetup(review: string, onAccepted: (jobId: string) => void) {
  try {
    const result = await approvedCommand(`req_${crypto.randomUUID()}`, 'setup.apply', { review }, undefined, undefined, onAccepted);
    if (!result.ok) throw new Error(result.errors?.[0]?.message ?? 'Setup failed.');
  } finally {
    refreshWorkbench();
  }
}

export async function applyRestoreProfile<T>(
  profileId: string, review: string, onAccepted: (jobId: string) => void, signal?: AbortSignal, networkLimit = 2
): Promise<Envelope<T>> {
  try {
    return await approvedCommand<T>(`req_${crypto.randomUUID()}`, 'profile.apply', { profileId, review, networkLimit }, undefined, signal, onAccepted);
  } finally {
    refreshWorkbench();
  }
}

// Git batches retain item outcomes even when the overall command fails.
export async function commandOutcome<T>(
  name: string,
  args: Record<string, unknown> = {},
  workspaceId?: string,
  mode = 'execute',
  signal?: AbortSignal
): Promise<Envelope<T>> {
  try {
    const requestId = `req_${crypto.randomUUID()}`;
    const body = JSON.stringify({
      apiVersion: 1,
      requestId,
      command: name,
      mode,
      arguments: args,
      ...(workspaceId ? { workspaceId } : {})
    });
    const large = new TextEncoder().encode(body).length > 65536;
    const path = large && name === 'profile.restore-overview' ? '/api/v1/handoff-comparison'
      : large && name === 'workspace.project-tree' ? '/api/v1/project-tree'
      : large && (name === 'setup.plan' || name === 'workspace.handoff-check') ? '/api/v1/selection'
      : '/api/v1/commands';
    const response = await fetch(path, {
      method: 'POST',
      credentials: 'same-origin',
      signal,
      headers: { 'Content-Type': 'application/json', 'X-Warigari-CSRF': csrf },
      body
    });
    const result = (await response.json()) as Envelope<T>;
    if (result.apiVersion !== 1) throw new Error('The command response is unavailable.');
    if (mode === 'execute' && result.errors?.[0]?.code === 'JOB_REQUIRED' &&
        ['plan.apply', 'workspace.restore-apply', 'repo.publish'].includes(name)) {
      return await approvedCommand<T>(requestId, name, args, workspaceId, signal);
    }
    return result;
  } finally {
    if (name === 'workspace.update' && (args.action === 'plan' || args.action === 'apply' || args.action === 'retry-failed')) {
      refreshWorkbench(['git', 'gitStatus']);
    } else if (invalidatesWorkbench(name, mode)) {
      const gitOnly = name === 'repo.fetch' || name === 'repo.pull' || name === 'repo.push';
      refreshWorkbench(gitOnly ? ['git', 'gitStatus'] : undefined);
    }
  }
}

export async function offlinePackage(action: 'inspect' | 'compare' | 'restore' | 'import', file: File, base: File | undefined, review: string, signal: AbortSignal) {
  const body = new FormData();
  body.append('package', file);
  if (base) body.append('base', base);
  const response = await fetch('/api/v1/offline-package', {
    method: 'POST', credentials: 'same-origin', body, signal,
    headers: { 'X-Warigari-CSRF': csrf, 'X-Warigari-Action': action, 'X-Warigari-Review': review }
  });
  return await response.json() as Envelope<{
    review?: string; conflicts?: unknown[]; workspaceId?: string; projects?: {action: string; path: string}[];
    pins?: {entries: {path: string; revision: string}[]}; estimatedObjectBytes?: number; base?: string;
    workspaceName?: string; repositories?: number; categories?: number; applied?: boolean;
    total?: number; matchedCommits?: number; placed?: number; runtimeMatches?: number; runtimeCount?: number;
    availableCredentials?: number; requiredCredentials?: number; rows?: {path: string; issues: string[]}[];
  }>;
}

// Reconnect to known jobs in this tab. Never resubmit an intent or start a queued job.
export async function reconnectJobs(signal: AbortSignal) {
  let saved: {id: string; command: string}[];
  try {
    const raw: unknown = JSON.parse(sessionStorage.getItem('warigari.jobs') ?? '[]');
    if (!Array.isArray(raw)) return;
    saved = raw.filter(r => r && typeof r.id === 'string' && /^req_[a-f0-9-]{36}$/.test(r.id)
      && typeof r.command === 'string' && /^[a-z.-]{1,60}$/.test(r.command)).slice(0, 32);
  } catch { return; }
  if (!saved.length || signal.aborted) return;
  // Each notice persists all active jobs, including those not yet queried.
  jobNotices.update(rows => {
    const restored = [...rows];
    for (const { id, command } of saved) {
      if (!restored.some(row => row.id === id)) restored.push({ id, command, state: 'unknown' });
    }
    return restored;
  });
  try {
    const session = await openJobSession(signal);
    if (!session.ok) return;
    while (!signal.aborted && saved.length) {
      for (const row of [...saved]) {
        let result: Envelope<ApprovedJob<unknown>>;
        try {
          const show = prepareJobRequest<unknown>(row.id, { action: 'show' }, signal);
          result = await show();
        } catch {
          if (signal.aborted) return;
          notice(row.id, row.command, 'unknown');
          saved = saved.filter(s => s !== row);
          continue;
        }
        if (signal.aborted) return;
        const state = result.ok ? result.data.state : undefined;
        notice(row.id,row.command, state === 'completed' ? (result.data.result?.ok ? 'succeeded' : 'failed') :
          state === 'queued' ? 'pending' : state ?? 'unknown');
        if (state !== 'queued' && state !== 'running' && result.errors?.[0]?.code !== 'STATE_LOCKED') {
          saved = saved.filter(s => s !== row);
        }
      }
      if (saved.length) await new Promise(resolve => setTimeout(resolve, 2000));
    }
  } catch {
    if (!signal.aborted) for (const row of saved) notice(row.id,row.command,'unknown');
  }
}
