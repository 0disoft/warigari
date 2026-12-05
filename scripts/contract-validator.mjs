// Development-only contract oracle. Runtime domain validation belongs in Go.
import { readdirSync, readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import Ajv2020 from 'ajv/dist/2020.js';
import addFormats from 'ajv-formats';
import { caseFold } from 'unicode-case-folding';

export const root = fileURLToPath(new URL('../', import.meta.url));
export const readJSON = (relative) => JSON.parse(readFileSync(path.join(root, relative), 'utf8'));
export const commands = readJSON('contracts/commands.json');
export const errors = readJSON('contracts/errors.json');
export const schemas = readdirSync(path.join(root, 'contracts/schemas'))
  .filter((name) => name.endsWith('.schema.json'))
  .sort()
  .map((name) => readJSON(`contracts/schemas/${name}`));

const ajv = new Ajv2020({ allErrors: true, strict: true });
addFormats(ajv);
for (const schema of schemas) ajv.addSchema(schema);
// Compile every schema eagerly, including schemas without a direct fixture.
for (const schema of schemas) ajv.getSchema(schema.$id);

const fold = (name) => caseFold(name.normalize('NFC')).normalize('NFC');
const problem = (code, message, instancePath = '') => ({ layer: 'semantic', code, message, instancePath });

export function portableNameProblems(name, instancePath = '') {
  const issues = [];
  if (!name.isWellFormed()) issues.push(problem('PATH_INVALID', 'A name must contain valid Unicode scalar values.', instancePath));
  if (name !== name.normalize('NFC')) issues.push(problem('PATH_INVALID', 'A portable name must be NFC-normalized.', instancePath));
  if (Buffer.byteLength(name, 'utf8') > 255 || name.length > 255) issues.push(problem('PATH_INVALID', 'A name exceeds the portable component limit.', instancePath));
  if (name === '.' || name === '..' || /[. ]$/.test(name)) issues.push(problem('PATH_INVALID', 'Dot segments and trailing spaces/dots are not portable.', instancePath));
  if (/^(con|prn|aux|nul|com[1-9¹²³]|lpt[1-9¹²³])(?:\.|$)/i.test(name) || ['.git', '.warigari'].includes(fold(name))) {
    issues.push(problem('PATH_INVALID', 'A reserved directory name cannot be cataloged.', instancePath));
  }
  return issues;
}

function unique(values, issues, label) {
  const seen = new Set();
  for (const value of values) {
    if (seen.has(value)) issues.push(problem('CATALOG_INVALID', `Duplicate ${label}: ${value}`));
    seen.add(value);
  }
}

function cycleCheck(ids, parentIds, issues, label) {
  const complete = new Set();
  for (const id of ids) {
    const chain = new Set();
    let current = id;
    while (current !== null && current !== undefined && !complete.has(current)) {
      if (chain.has(current)) {
        issues.push(problem('CATALOG_INVALID', `${label} contains a cycle.`));
        break;
      }
      chain.add(current);
      current = parentIds.get(current);
    }
    for (const member of chain) complete.add(member);
  }
}

function catalogProblems(catalog) {
  const issues = [];
  const allIds = [];
  for (const [wi, workspace] of catalog.workspaces.entries()) {
    allIds.push(workspace.id);
    if (!workspace.name.trim()) issues.push(problem('CATALOG_INVALID', 'A workspace name cannot consist only of whitespace.'));
    const categories = new Map(workspace.categories.map((entry) => [entry.id, entry]));
    const siblingNames = new Set();
    const reserve = (parentId, name, location) => {
      issues.push(...portableNameProblems(name, location));
      const key = `${parentId ?? 'root'}\0${fold(name)}`;
      if (siblingNames.has(key)) issues.push(problem('NAME_CONFLICT', 'Categories and repositories share a portable sibling namespace.', location));
      siblingNames.add(key);
    };
    for (const [ci, category] of workspace.categories.entries()) {
      allIds.push(category.id);
      if (category.parentId !== null && !categories.has(category.parentId)) issues.push(problem('CATALOG_INVALID', 'A category parent must belong to the same workspace.'));
      reserve(category.parentId, category.name, `/workspaces/${wi}/categories/${ci}/name`);
    }
    cycleCheck(categories.keys(), new Map(workspace.categories.map((entry) => [entry.id, entry.parentId])), issues, 'Category ancestry');
    for (const [ri, repository] of workspace.repositories.entries()) {
      allIds.push(repository.id);
      if (repository.categoryId !== null && !categories.has(repository.categoryId)) issues.push(problem('CATALOG_INVALID', 'A repository category must belong to the same workspace.'));
      reserve(repository.categoryId, repository.directoryName, `/workspaces/${wi}/repositories/${ri}/directoryName`);
    }
    for (const name of workspace.scan.defaultExclusionsDisabled) {
      if (['.git', '.warigari'].includes(fold(name))) issues.push(problem('PATH_INVALID', 'Internal exclusions cannot be disabled.'));
    }
  }
  unique(allIds, issues, 'entity ID');
  return issues;
}

function rootKey(value) {
  if (/^[A-Za-z]:[\\/]/.test(value) || value.startsWith('\\\\')) return `windows:${fold(path.win32.normalize(value).replaceAll('\\', '/').replace(/\/$/, ''))}`;
  return `posix:${path.posix.normalize(value).replace(/\/$/, '')}`;
}

function localProblems(state, catalog) {
  const issues = [];
  unique(state.workspaces.map((workspace) => workspace.workspaceId), issues, 'local workspace');
  if (state.activeWorkspaceId !== null && !state.workspaces.some((workspace) => workspace.workspaceId === state.activeWorkspaceId)) issues.push(problem('CATALOG_INVALID', 'The active workspace must have local settings.'));
  const keys = state.workspaces.map((workspace) => rootKey(workspace.root));
  for (let i = 0; i < keys.length; i++) for (let j = 0; j < i; j++) {
    if (keys[i] === keys[j] || keys[i].startsWith(`${keys[j]}/`) || keys[j].startsWith(`${keys[i]}/`)) issues.push(problem('PATH_CONFLICT', 'Local workspace roots must not overlap.'));
  }
  for (const workspace of state.workspaces) {
    unique(workspace.bindings.map((binding) => binding.entityId), issues, 'local binding');
    const paths = workspace.bindings.map((binding) => fold(binding.actualRelativePath));
    if (new Set(paths).size !== paths.length) issues.push(problem('PATH_CONFLICT', 'Two bindings cannot occupy the same portable path.'));
    const shared = catalog?.workspaces.find((entry) => entry.id === workspace.workspaceId);
    for (const binding of workspace.bindings) {
      const prefix = binding.kind === 'category' ? 'cat_' : 'repo_';
      if (!binding.entityId.startsWith(prefix)) issues.push(problem('CATALOG_INVALID', 'Binding kind must match its typed ID.'));
      if (catalog && !binding.orphaned) {
        const entities = binding.kind === 'category' ? shared?.categories : shared?.repositories;
        if (!entities?.some((entry) => entry.id === binding.entityId)) issues.push(problem('CATALOG_INVALID', 'A non-orphan binding must reference an entity in its workspace.'));
      }
    }
  }
  return issues;
}

function planProblems(plan) {
  const issues = [];
  unique(plan.actions.map((action) => action.id), issues, 'action ID');
  unique(plan.conflicts.map((conflict) => conflict.id), issues, 'conflict ID');
  const ids = new Set(plan.actions.map((action) => action.id));
  const visiting = new Set();
  const visited = new Set();
  const dependencies = new Map(plan.actions.map((action) => [action.id, action.dependsOn]));
  const visit = (id) => {
    if (visiting.has(id)) { issues.push(problem('CATALOG_INVALID', 'Action dependencies contain a cycle.')); return; }
    if (visited.has(id)) return;
    visiting.add(id);
    for (const dependency of dependencies.get(id) ?? []) {
      if (!ids.has(dependency)) issues.push(problem('CATALOG_INVALID', 'An action dependency does not exist.'));
      else visit(dependency);
    }
    visiting.delete(id); visited.add(id);
  };
  for (const id of ids) visit(id);
  for (const condition of plan.preconditions) if (!ids.has(condition.actionId)) issues.push(problem('CATALOG_INVALID', 'A precondition must refer to an action.'));
  for (const action of plan.actions) {
    if (action.kind === 'catalog-write' && action.targetRevision !== plan.targetCatalogRevision) issues.push(problem('PLAN_STALE', 'A catalog action must target the plan draft.'));
    if (action.kind === 'local-state-write' && action.targetStateRevision !== plan.targetLocalStateRevision) issues.push(problem('PLAN_STALE', 'A local settings action must target the plan local draft.'));
    const pathAction = ['mkdir', 'move', 'bind', 'quarantine', 'purge', 'clone', 'restore'].includes(action.kind);
    if (pathAction && plan.workspaceId === null) issues.push(problem('INVALID_ARGUMENT', 'Filesystem actions require a bound workspace.'));
    if (action.kind === 'move' && action.from === action.to) issues.push(problem('PATH_INVALID', 'A move must change the path.'));
    for (const field of ['path', 'from', 'to']) {
      if (typeof action[field] === 'string' && action[field].split('/').some((part) => ['.git', '.warigari'].includes(fold(part)))) issues.push(problem('PATH_INVALID', 'Caller-selected action paths cannot enter reserved administrative directories.'));
    }
    if (action.kind === 'quarantine' && plan.removal?.policy !== 'quarantine') issues.push(problem('USER_SELECTION_REQUIRED', 'Quarantine needs explicit local removal intent.'));
    if (action.kind === 'purge' && (plan.removal?.policy !== 'permanent-delete' || plan.removal?.acknowledgeRisk !== true)) {
      issues.push(problem('USER_SELECTION_REQUIRED', 'Permanent deletion requires explicit intent and risk acknowledgment.'));
    }
    const needed = {
      mkdir: ['destination-absent'], move: ['source-identity', 'destination-absent'],
      bind: ['source-identity'], quarantine: ['source-identity'],
      purge: ['source-identity', 'destination-absent'],
      clone: ['destination-absent'], restore: ['source-identity', 'destination-absent'],
      'git-pull': ['git-head'], 'git-push': ['git-head'],
      'sync-upload': ['remote-head'], 'sync-download': ['remote-head']
    }[action.kind] ?? [];
    for (const kind of needed) if (!plan.preconditions.some((condition) => condition.actionId === action.id && condition.kind === kind)) issues.push(problem('PRECONDITION_FAILED', `Action ${action.id} needs ${kind} evidence.`));
  }
  return issues;
}

function resultProblems(result) {
  const issues = [];
  unique((result.items ?? []).map((item) => item.entityId), issues, 'batch selection');
  if (result.ok && result.items?.some((item) => ['failed', 'cancelled'].includes(item.status))) issues.push(problem('PARTIAL_FAILURE', 'A successful envelope cannot hide unsuccessful items.'));
  if (result.status === 'partially-succeeded' && !result.errors.some((error) => error.code === 'PARTIAL_FAILURE')) issues.push(problem('PARTIAL_FAILURE', 'A mixed batch must carry PARTIAL_FAILURE.'));
  return issues;
}

function operationProblems(operation) {
  const issues = [];
  let sequence = 0;
  let observedAt = Date.parse(operation.startedAt);
  const lastStates = new Map();
  for (const entry of operation.entries) {
    if (entry.sequence <= sequence) issues.push(problem('CATALOG_INVALID', 'Journal sequences must strictly increase.'));
    if (Date.parse(entry.observedAt) < observedAt) issues.push(problem('CATALOG_INVALID', 'Journal observations cannot move backward in time.'));
    if (entry.state === 'failed' && !entry.error) issues.push(problem('CATALOG_INVALID', 'A failed journal entry needs an error.'));
    sequence = entry.sequence; observedAt = Date.parse(entry.observedAt);
    lastStates.set(entry.actionId, entry.state);
  }
  if (operation.finishedAt !== null && Date.parse(operation.finishedAt) < observedAt) issues.push(problem('CATALOG_INVALID', 'Completion cannot precede recorded work.'));
  if (operation.state === 'succeeded' && [...lastStates.values()].some((state) => !['succeeded', 'skipped'].includes(state))) issues.push(problem('CATALOG_INVALID', 'Successful operations cannot contain unfinished actions.'));
  if (operation.state !== 'running' && operation.state !== 'succeeded' && operation.errors.length === 0) issues.push(problem('CATALOG_INVALID', 'An unsuccessful terminal operation needs a diagnostic.'));
  return issues;
}

export function validateContract(name, value, { catalog } = {}) {
  const validator = ajv.getSchema(`urn:warigari:schema:${name}:1`);
  if (!validator) throw new Error(`Unknown contract: ${name}`);
  if (!validator(value)) return validator.errors.map((error) => ({
    layer: 'schema', code: error.keyword === 'additionalProperties' ? 'UNKNOWN_FIELD' : 'SCHEMA_INVALID',
    message: error.message, instancePath: error.instancePath
  }));
  if (name === 'request' && value.command === 'plan.resolve') { const ids = value.arguments.resolutions.map(r => r.conflictId); if (new Set(ids).size !== ids.length) return [problem('INVALID_ARGUMENT', 'Each conflict ID requires exactly one explicit decision.')]; }
  if (name === 'catalog') return catalogProblems(value);
  if (name === 'local-state') return localProblems(value, catalog);
  if (name === 'plan') return planProblems(value);
  if (name === 'result') return resultProblems(value);
  if (name === 'operation') return operationProblems(value);
  if (name === 'quarantine-receipt' && value.riskReasons.length > 0 && !value.riskAcknowledged) return [problem('USER_SELECTION_REQUIRED', 'Risky quarantine needs explicit acknowledgment.')];
  if (name === 'git-status' && ((value.incoming === null) !== (value.outgoing === null))) return [problem('CATALOG_INVALID', 'Commit counts must both be known or both unknown.')];
  return [];
}

export function catalogPaths(catalog, workspaceId) {
  const workspace = catalog.workspaces.find((entry) => entry.id === workspaceId);
  if (!workspace) throw new Error('Workspace not found.');
  const issues = validateContract('catalog', catalog);
  if (issues.length) throw new Error('Cannot derive paths from an invalid catalog.');
  const paths = new Map();
  const categories = new Map(workspace.categories.map((category) => [category.id, category]));
  const resolve = (id) => {
    if (id === null) return '';
    if (!paths.has(id)) {
      const category = categories.get(id);
      const parent = resolve(category.parentId);
      paths.set(id, parent ? `${parent}/${category.name}` : category.name);
    }
    return paths.get(id);
  };
  for (const category of workspace.categories) resolve(category.id);
  for (const repository of workspace.repositories) {
    const parent = resolve(repository.categoryId);
    paths.set(repository.id, parent ? `${parent}/${repository.directoryName}` : repository.directoryName);
  }
  return paths;
}

export function exitCode(result) {
  if (result.ok) return 0;
  if (result.status === 'partially-succeeded') return 6;
  if (['cancelled', 'interrupted'].includes(result.status)) return 130;
  return errors.errors.find((entry) => entry.code === result.errors[0]?.code)?.exitCode ?? 1;
}
