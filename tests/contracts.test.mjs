import assert from 'node:assert/strict';
import { test } from 'node:test';
import { existsSync, readFileSync, readdirSync } from 'node:fs';
import path from 'node:path';
import { requestSchema } from '../scripts/request-schema.mjs';
import {
  root, readJSON, commands, errors, schemas, validateContract, catalogPaths,
  portableNameProblems, exitCode
} from '../scripts/contract-validator.mjs';

const corpus = readJSON('contracts/examples/cases.json');
const fixture = (name) => readJSON(`contracts/examples/${name}.json`);

for (const entry of corpus.cases) {
  test(`corpus: ${entry.name}`, () => {
    const value = readJSON(`contracts/examples/${entry.file}`);
    const catalog = entry.contextCatalog ? readJSON(`contracts/examples/${entry.contextCatalog}`) : undefined;
    const issues = validateContract(entry.schema, value, { catalog });
    if (entry.valid) assert.deepEqual(issues, [], JSON.stringify(issues));
    else {
      assert.ok(issues.length, 'An invalid example was accepted.');
      if (entry.expectedLayer) assert.ok(issues.some((issue) => issue.layer === entry.expectedLayer), JSON.stringify(issues));
      if (entry.expectedCode) assert.ok(issues.some((issue) => issue.code === entry.expectedCode), JSON.stringify(issues));
    }
  });
}

test('every example is listed once and every data schema has examples', () => {
  const names = corpus.cases.map((entry) => entry.name);
  assert.equal(new Set(names).size, names.length);
  const files = readdirSync(path.join(root, 'contracts/examples')).filter((name) => name !== 'cases.json').sort();
  assert.deepEqual(files, corpus.cases.map((entry) => entry.file).sort());
  const used = new Set(corpus.cases.map((entry) => entry.schema));
  for (const schema of schemas) {
    const name = schema.$id.split(':').at(-2);
    if (name !== 'common') assert.ok(used.has(name), `Missing fixture for ${name}`);
  }
});

test('two devices share desired paths while keeping actual roots and unapplied paths local', () => {
  const catalog = fixture('catalog-moved');
  const a = fixture('local-device-a');
  const b = fixture('local-device-b-pending-move');
  const workspaceId = catalog.workspaces[0].id;
  const repositoryId = catalog.workspaces[0].repositories[0].id;
  assert.notEqual(a.workspaces[0].root, b.workspaces[0].root);
  const relative = catalogPaths(catalog, workspaceId).get(repositoryId);
  assert.equal(relative, 'company/service/blog');
  assert.equal(path.posix.join(a.workspaces[0].root, relative), '/home/developer/workspace/company/service/blog');
  assert.equal(path.win32.join(b.workspaces[0].root, relative), 'D:\\workspace\\company\\service\\blog');
  assert.equal(b.workspaces[0].bindings[0].actualRelativePath, 'personal/blog');
  assert.notEqual(b.workspaces[0].bindings[0].appliedCatalogRevision, b.workspaces[0].targetCatalogRevision);
});

test('a remote deletion can retain an explicit device-local orphan', () => {
  const state = fixture('local-orphan-retained');
  const catalog = fixture('catalog-two-workspaces');
  assert.deepEqual(validateContract('local-state', state, { catalog }), []);
  assert.equal(state.workspaces[0].bindings[0].orphaned, true);
  assert.equal(state.workspaces[0].bindings[0].actualRelativePath, 'personal/blog');
});

test('ID, graph, and path policies do not mutate the supplied catalog', () => {
  const value = fixture('catalog-two-workspaces');
  const before = structuredClone(value);
  validateContract('catalog', value);
  catalogPaths(value, value.workspaces[0].id);
  assert.deepEqual(value, before);
});

test('additional traversal and Windows/Unicode name cases cannot enter the catalog', () => {
  for (const name of ['NUL', 'com1.txt', 'LPT².log', '.git', '.WARIGARI', '.', '..', 'ending ', 'ending.', '\ud800']) {
    assert.ok(portableNameProblems(name).length, name);
  }
  for (const name of ['개인 작업', 'Café', 'ordinary-name', '.config']) assert.deepEqual(portableNameProblems(name), [], name);
  const state = fixture('local-device-a');
  for (const relative of ['/outside', 'C:/outside', 'a/../outside', './a', 'a//b', 'a\\b']) {
    state.workspaces[0].bindings[0].actualRelativePath = relative;
    assert.ok(validateContract('local-state', state).length, relative);
  }
});

test('plans cannot address Git metadata or caller-selected quarantine internals', () => {
  for (const destination of ['.git/hooks', '.warigari/trash/example', 'nested/.GIT/config']) {
    const plan = fixture('plan-ready-move');
    plan.actions[0].to = destination;
    assert.ok(validateContract('plan', plan).some((issue) => issue.code === 'PATH_INVALID'), destination);
  }
});

test('action dependency cycles and dangling dependencies are rejected', () => {
  const plan = fixture('plan-ready-move');
  plan.actions[1].dependsOn = ['act_99'];
  assert.ok(validateContract('plan', plan).some((issue) => issue.code === 'CATALOG_INVALID'));
  plan.actions[1].dependsOn = ['act_2'];
  assert.ok(validateContract('plan', plan).some((issue) => issue.code === 'CATALOG_INVALID'));
});

test('known and unknown Git counts remain distinguishable', () => {
  const value = fixture('git-status-unknown');
  assert.equal(value.incoming, null);
  assert.equal(value.outgoing, null);
  value.state = 'fresh';
  assert.ok(validateContract('git-status', value).length);
});

test('partial failures and cancellation have stable process exit statuses', () => {
  assert.equal(exitCode(fixture('result-success')), 0);
  assert.equal(exitCode(fixture('result-partial-batch')), 6);
  assert.equal(exitCode({ ok: false, status: 'failed', errors: [{ code: 'AUTH_REQUIRED' }] }), 4);
  assert.equal(exitCode({ ok: false, status: 'failed', errors: [{ code: 'PLAN_STALE' }] }), 3);
  assert.equal(exitCode({ ok: false, status: 'cancelled', errors: [{ code: 'CANCELLED' }] }), 130);
});

test('command IDs, typed argument schemas, HTTP allowlist, and scopes stay aligned', () => {
  const ids = commands.commands.map((command) => command.id);
  assert.equal(new Set(ids).size, ids.length);
  const request = schemas.find((schema) => schema.$id === 'urn:warigari:schema:request:1');
  assert.deepEqual(new Set(request.properties.command.enum), new Set(commands.commands.filter((command) => command.transports.includes('http')).map((command) => command.id)));
  for (const command of commands.commands.filter((command) => command.transports.includes('http'))) {
    const branch = request.oneOf.find((entry) => entry.properties.command.const === command.id);
    assert.ok(branch, command.id);
    assert.deepEqual(branch.properties.arguments, command.argumentsSchema, `Argument drift: ${command.id}`);
    assert.equal((branch.required ?? []).includes('workspaceId'), command.scope === 'workspace', command.id);
  }
  for (const command of ['ui', 'upgrade', 'completion']) assert.equal(request.properties.command.enum.includes(command), false);
});

test('the published request schema matches the generated command contract', () => {
  const checkedIn = schemas.find(schema => schema.$id === 'urn:warigari:schema:request:1');
  assert.deepEqual(checkedIn, requestSchema(commands), 'Run node scripts/request-schema.mjs to regenerate the request schema.');
});

test('error codes and schema enum stay aligned and every code has a documented exit class', () => {
  const ids = errors.errors.map((error) => error.code);
  assert.equal(new Set(ids).size, ids.length);
  assert.deepEqual(schemas.find((schema) => schema.$id === 'urn:warigari:schema:common:1').$defs.errorCode.enum, ids);
  for (const error of errors.errors) assert.ok([1, 2, 3, 4, 5, 6, 130].includes(error.exitCode), error.code);
});

test('every accepted requirement is assigned to concrete development phases', () => {
  const text = readFileSync(path.join(root, 'docs/requirements.md'), 'utf8');
  const ids = [...text.matchAll(/^\| (R-\d{3}) \|/gm)].map((match) => match[1]);
  const trace = readJSON('contracts/traceability.json');
  assert.equal(new Set(ids).size, ids.length);
  assert.deepEqual(trace.requirements.map((entry) => entry.id).sort(), ids.sort());
  for (const entry of trace.requirements) {
    assert.ok(entry.implementationPhases.length > 0, entry.id);
    assert.equal(new Set(entry.implementationPhases).size, entry.implementationPhases.length, entry.id);
    for (const phase of entry.implementationPhases) assert.ok(Number.isInteger(phase) && phase >= 1 && phase <= 10, entry.id);
  }
});

test('local Markdown links point to files in the repository', () => {
  const markdown = [];
  const walk = (directory) => {
    for (const entry of readdirSync(directory, { withFileTypes: true })) {
      if (['.git', 'node_modules', 'work', 'dist', 'test-results', 'playwright-report'].includes(entry.name)) continue;
      const filename = path.join(directory, entry.name);
      if (entry.isDirectory()) walk(filename);
      else if (entry.name.endsWith('.md')) markdown.push(filename);
    }
  };
  walk(root);
  for (const filename of markdown) {
    const source = readFileSync(filename, 'utf8');
    for (const match of source.matchAll(/\[[^\]]*\]\(([^)\s]+)\)/g)) {
      const href = match[1];
      if (/^(https?:|mailto:|#)/.test(href)) continue;
      const target = path.resolve(path.dirname(filename), decodeURIComponent(href.split('#')[0]));
      assert.ok(target.startsWith(root), `Outside link in ${filename}: ${href}`);
      assert.ok(existsSync(target), `Broken link in ${filename}: ${href}`);
    }
  }
});

test('automation capability modes, confirmation/replay policies, and output-schema references stay resolvable', () => {
  const request = schemas.find(s => s.$id === 'urn:warigari:schema:request:1');
  for (const command of commands.commands) {
    const branch = request.oneOf.find(b => b.properties.command.const === command.id);
    assert.deepEqual(command.requestModes, branch?.properties.mode.enum ?? [], command.id);
    assert.ok(['none','required','explicit-selection','embedded-command'].includes(command.executionConfirmation), command.id);
    assert.ok(command.replayPolicy, command.id);
    for (const uri of [command.resultDataSchema, ...Object.values(command.resultDataSchemas ?? {})].filter(Boolean)) {
      const [id, fragment] = uri.split('#');
      let schema = schemas.find(s => s.$id === id);assert.ok(schema, uri);
      if (fragment) for (const segment of fragment.split('/').slice(1)) { schema = schema[segment]; assert.ok(schema, uri); }
    }
  }
  assert.equal(request.properties.command.enum.includes('request'), false, 'The transport bridge cannot recurse through application requests.');
});
