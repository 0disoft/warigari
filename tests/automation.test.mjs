import assert from 'node:assert/strict';
import { test, before, after } from 'node:test';
import { spawnSync } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import { mkdtempSync, mkdirSync, writeFileSync, readFileSync, existsSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import Ajv from 'ajv/dist/2020.js';
import addFormats from 'ajv-formats';
import { binary, root } from './support/runtime.mjs';
import { syncFixture } from './support/sync-fixture.mjs';

const evidence = { phase: 9, externalProcesses: true, checks: [], calls: [] };
let checkResult;
function invoke(executable, profile, args, input) {
  const processResult = spawnSync(executable, args, {
    input,
    encoding: 'utf8',
    timeout: 15000,
    env: { ...process.env, ...profile.environment, WARIGARI_DATA_DIR: profile.data }
  });
  assert.equal(processResult.error, undefined, 'A CLI invocation blocked or failed to start.');
  assert.equal(
    processResult.stderr,
    '',
    'JSON commands must keep diagnostics out of both payloads and ordinary stderr.'
  );
  assert.ok(processResult.stdout.endsWith('\n'));
  const result = JSON.parse(processResult.stdout); // Exactly one envelope, without scraping text.
  assert.equal(checkResult(result), true, JSON.stringify(checkResult.errors));
  const expected =
    result.status === 'partially-succeeded'
      ? 6
      : ['cancelled', 'interrupted'].includes(result.status)
        ? 130
        : result.ok
          ? 0
          : errorCodes.get(result.errors[0].code);
  assert.equal(processResult.status, expected, JSON.stringify(result.errors));
  evidence.calls.push({ command: args[0], status: result.status, exitCode: processResult.status });
  return { ...result, exit: processResult.status };
}
let metadata, ajv, errorCodes;
function bootstrap(profile) {
  // The bootstrap output schema is then compiled from the executable's advertised registry.
  const raw = spawnSync(binary, ['schema', '--json', '--non-interactive'], {
    encoding: 'utf8',
    env: { ...process.env, WARIGARI_DATA_DIR: profile.data }
  });
  assert.equal(raw.status, 0);
  assert.equal(raw.stderr, '');
  metadata = JSON.parse(raw.stdout).data;
  ajv = new Ajv({ allErrors: true, strict: true });
  addFormats(ajv);
  for (const schema of Object.values(metadata.schemas)) ajv.addSchema(schema);
  checkResult = ajv.getSchema(metadata.automation.resultSchema);
  errorCodes = new Map(metadata.errors.errors.map((e) => [e.code, e.exitCode]));
}
function validateData(command, mode, result) {
  const definition = metadata.commands.commands.find((c) => c.id === command);
  const uri =
    definition.resultDataSchemas?.[mode] ??
    (mode === 'execute' ? definition.resultDataSchema : undefined);
  if (result.ok && uri) {
    const validate = ajv.getSchema(uri);
    assert.ok(validate, uri);
    assert.equal(validate(result.data), true, `${command}: ${JSON.stringify(validate.errors)}`);
  }
}
function temporary() {
  const directory = mkdtempSync(path.join(tmpdir(), 'warigari-automation-'));
  const workspace = path.join(directory, 'projects');
  mkdirSync(workspace);
  return {
    directory,
    workspace,
    data: path.join(directory, 'data'),
    stop: () => rmSync(directory, { recursive: true, force: true })
  };
}
function flags(profile, args, options = {}) {
  const result = invoke(binary, profile, [...args, '--json', '--non-interactive'], options.input);
  if (options.ok !== undefined) assert.equal(result.ok, options.ok, JSON.stringify(result.errors));
  return result;
}
function requestClient(executable, profile) {
  return (command, args = {}, workspaceId, mode = 'execute', options = {}) => {
    const id = options.id ?? `req_${randomUUID()}`;
    const request = {
      apiVersion: 1,
      requestId: id,
      command,
      mode,
      arguments: args,
      ...(workspaceId ? { workspaceId } : {})
    };
    const input = JSON.stringify(request);
    const confirmed = options.confirm ?? definitionNeedsConfirmation(command, mode);
    const result = invoke(
      executable,
      profile,
      ['request', '--file', '-', '--json', '--non-interactive', ...(confirmed ? ['--yes'] : [])],
      input
    );
    assert.equal(result.requestId, id);
    if (options.ok !== undefined)
      assert.equal(result.ok, options.ok, JSON.stringify(result.errors));
    validateData(command, mode, result);
    evidence.calls.at(-1).requestCommand = command;
    evidence.calls.at(-1).mode = mode;
    return result;
  };
}
function definitionNeedsConfirmation(command, mode) {
  return (
    mode === 'execute' &&
    metadata.commands.commands.find((c) => c.id === command).executionConfirmation === 'required'
  );
}
function planned(client, command, args = {}, workspaceId) {
  const preview = client(command, args, workspaceId, 'plan', { ok: true });
  assert.equal(preview.data.plan.state, 'ready');
  return client('plan.apply', { planId: preview.data.plan.id }, undefined, 'execute', { ok: true });
}

before(() => {
  const profile = temporary();
  try {
    bootstrap(profile);
    assert.equal(typeof checkResult, 'function', metadata.automation.resultSchema);
  } finally {
    profile.stop();
  }
});

test('every advertised CLI command has clean help/errors and both aliases have completion scripts', () => {
  const profile = temporary();
  try {
    const version = flags(profile, ['version']);
    for (const id of version.data.implementedCommands) {
      const definition = metadata.commands.commands.find((c) => c.id === id);
      assert.ok(definition, id);
      const words = definition.words.split(' ');
      const requestId = `req_${randomUUID()}`;
      const help = invoke(binary, profile, [
        '--request-id',
        requestId,
        ...words,
        '--help',
        '--json'
      ]);
      assert.equal(help.ok, true);
      assert.equal(help.requestId, requestId);
      const invalid = invoke(binary, profile, [
        '--request-id',
        requestId,
        ...words,
        '--private-unknown=DO_NOT_ECHO_CANARY',
        '--json'
      ]);
      assert.equal(invalid.ok, false);
      assert.equal(invalid.exit, 2);
      assert.equal(invalid.requestId, requestId);
      assert.equal(JSON.stringify(invalid).includes('DO_NOT_ECHO_CANARY'), false);
    }
    for (const shell of ['bash', 'zsh', 'fish', 'powershell']) {
      const result = flags(profile, ['completion', shell]);
      assert.equal(result.ok, true);
      assert.equal(result.data.shell, shell);
      assert.ok(result.data.script.includes('warigari'));
      assert.ok(result.data.script.includes('wrgr'));
      if (shell === 'bash' && process.platform === 'linux')
        assert.equal(
          spawnSync('bash', ['-n'], { input: result.data.script, encoding: 'utf8' }).status,
          0
        );
    }
    const completion = spawnSync(binary, ['__complete', 'sync', ''], {
      encoding: 'utf8',
      env: { ...process.env, WARIGARI_DATA_DIR: profile.data }
    });
    assert.equal(completion.status, 0);
    assert.ok(completion.stdout.includes('upload'));
    assert.ok(completion.stdout.includes('download'));
    for (const args of [
      ['version', '--yes'],
      ['sync', 'status', '--workspace', `ws_${randomUUID()}`],
      ['repo', 'status', '--concurrency', '2'],
      ['repo', 'clone', '--repo', `repo_${randomUUID()}`, '--category', 'root', '--plan']
    ])
      assert.equal(flags(profile, args).ok, false);
    assert.equal(existsSync(path.join(profile.data, 'state.json')), false);
    evidence.checks.push(
      'All implemented command help/unknown-flag probes, redaction, raw completion queries, four scripts and both aliases'
    );
  } finally {
    profile.stop();
  }
});

test('strict request files/stdin keep identity, confirmation, bounds, and preview persistence explicit', () => {
  const profile = temporary();
  try {
    const call = requestClient(binary, profile);
    const args = { name: 'Default', root: profile.workspace };
    assert.equal(
      call('workspace.create', args, undefined, 'execute', { confirm: false }).errors[0].code,
      'USER_SELECTION_REQUIRED'
    );
    const dry = call('workspace.create', args, undefined, 'dry-run', { ok: true });
    assert.equal(dry.data.persisted, false);
    assert.equal(existsSync(path.join(profile.data, 'state.json')), false);
    assert.equal(existsSync(path.join(profile.data, 'plans')), false);
    for (const input of [
      '{"apiVersion":1,"apiVersion":1}',
      JSON.stringify({ apiVersion: 999 }),
      'x'.repeat(65537),
      JSON.stringify({
        apiVersion: 1,
        requestId: `req_${randomUUID()}`,
        command: 'workspace.list',
        mode: 'execute',
        arguments: {},
        unknown: 'DO_NOT_ECHO_CANARY'
      })
    ]) {
      const result = invoke(binary, profile, ['request', '--file', '-', '--json'], input);
      assert.equal(result.exit, 2);
      assert.equal(JSON.stringify(result).includes('DO_NOT_ECHO_CANARY'), false);
    }
    const id = `req_${randomUUID()}`;
    const file = path.join(profile.directory, 'request.json');
    writeFileSync(
      file,
      JSON.stringify({
        apiVersion: 1,
        requestId: id,
        command: 'workspace.list',
        mode: 'execute',
        arguments: {}
      })
    );
    assert.equal(invoke(binary, profile, ['request', '--file', file, '--json']).requestId, id);
    const created = planned(call, 'workspace.create', args);
    const ws = created.data.receipt.workspaceId;
    const directId = `req_${randomUUID()}`;
    const first = call('category.add', { name: 'Stable', parentId: null }, ws, 'execute', {
      id: directId,
      ok: true
    });
    const again = call('category.add', { name: 'Stable', parentId: null }, ws, 'execute', {
      id: directId,
      ok: true
    });
    assert.deepEqual(first.data, again.data);
    assert.equal(
      call('category.add', { name: 'Other', parentId: null }, ws, 'execute', { id: directId })
        .errors[0].code,
      'REQUEST_ID_REUSED'
    );
    const cat = call('category.list', {}, ws).data.categories[0];
    assert.equal(
      flags(profile, [
        'category',
        'remove',
        cat.id,
        '--workspace',
        ws,
        '--yes',
        '--non-interactive=false'
      ]).errors[0].code,
      'USER_SELECTION_REQUIRED'
    );
    const bad = call('category.remove', { categoryId: cat.id }, ws, 'execute', { confirm: true });
    assert.equal(bad.exit, 2);
    assert.ok(existsSync(path.join(profile.workspace, 'Stable')));
    evidence.checks.push(
      'Request stdin/file strictness, size/unknown/duplicate rejection, dry-run persistence, exact replay, changed request reuse, JSON removal policy'
    );
  } finally {
    profile.stop();
  }
});

test('strict request rejects duplicate keys and enforces command-specific byte limits', () => {
  const profile = temporary();
  try {
    const created = planned(requestClient(binary, profile), 'workspace.create', {
      name: 'Default',
      root: profile.workspace
    });
    const workspaceId = created.data.receipt.workspaceId;
    const submit = (input) => invoke(binary, profile, ['request', '--file', '-', '--json'], input);
    const reject = (input) => {
      const result = submit(input);
      assert.equal(result.ok, false);
      assert.equal(result.exit, 2);
      assert.equal(result.errors[0].code, 'SCHEMA_INVALID');
    };
    for (const [command, limit, scope] of [
      ['workspace.list', 65536, {}],
      ['workspace.handoff-check', 131072, { workspaceId }]
    ]) {
      const requestId = `req_${randomUUID()}`;
      const body = JSON.stringify({
        apiVersion: 1,
        requestId,
        command,
        mode: 'execute',
        arguments: {},
        ...scope
      });
      // Trailing JSON whitespace changes only the wire size, not the request.
      const exact = body + ' '.repeat(limit - Buffer.byteLength(body));
      const result = submit(exact);
      assert.equal(result.ok, true, JSON.stringify(result.errors));
      assert.equal(result.requestId, requestId);
      validateData(command, 'execute', result);
      reject(exact + ' ');
      reject('{"apiVersion":1,' + body.slice(1));
    }
  } finally {
    profile.stop();
  }
});

test('a flag-only external script resolves placement, rejects stale plans, and selectively retries a partial Git batch', () => {
  const profile = temporary();
  const fixture = syncFixture();
  try {
    const git = fixture.git;
    mkdirSync(path.join(profile.workspace, 'Work'));
    for (const name of ['healthy', 'dirty'])
      git(profile.workspace, 'clone', fixture.project, `Work/${name}`);
    const created = flags(profile, [
      'workspace',
      'create',
      '--name',
      'Default',
      '--root',
      profile.workspace,
      '--plan'
    ]);
    const ws = flags(profile, ['plan', 'apply', created.data.plan.id]).data.receipt.workspaceId;
    const run = (args) => flags(profile, [...args, '--workspace', ws]);
    const scan = run(['scan']);
    const candidates = scan.data.candidates.filter((c) => c.registerable).map((c) => c.id);
    const preview = run([
      'scan',
      'register',
      '--scan',
      scan.data.id,
      ...candidates.flatMap((id) => ['--candidate', id]),
      '--plan'
    ]);
    flags(profile, ['plan', 'apply', preview.data.plan.id]);
    const original = run(['category', 'list']).data;
    const category = original.categories[0];
    const stale = run(['category', 'rename', category.id, '--name', 'Stale', '--plan']);
    run(['category', 'add', '--name', 'New', '--yes']);
    assert.equal(
      flags(profile, ['plan', 'apply', stale.data.plan.id, '--yes']).errors[0].code,
      'PLAN_STALE'
    );
    mkdirSync(path.join(profile.workspace, 'Occupied'));
    writeFileSync(path.join(profile.workspace, 'Occupied', 'keep'), 'keep');
    const blocked = run(['category', 'rename', category.id, '--name', 'Occupied', '--plan']);
    assert.equal(blocked.ok, true);
    assert.equal(blocked.data.plan.state, 'blocked');
    assert.equal(
      flags(profile, ['plan', 'apply', blocked.data.plan.id, '--yes']).errors[0].code,
      'PLAN_BLOCKED'
    );
    const resolved = flags(profile, [
      'plan',
      'resolve',
      blocked.data.plan.id,
      '--conflict',
      blocked.data.plan.conflicts[0].id,
      '--choice',
      'choose-placement',
      '--name',
      'Moved'
    ]);
    flags(profile, ['plan', 'apply', resolved.data.plan.id]);
    const catalog = run(['repo', 'list']).data;
    assert.deepEqual(
      catalog.repositories.map((r) => r.id).sort(),
      original.repositories.map((r) => r.id).sort()
    );
    assert.equal(readFileSync(path.join(profile.workspace, 'Occupied', 'keep'), 'utf8'), 'keep');
    const seed = path.join(fixture.directory ?? path.dirname(fixture.project), 'seed');
    writeFileSync(path.join(seed, 'committed.txt'), 'remote advance');
    git(seed, 'add', '.');
    git(seed, 'commit', '-m', 'advance');
    git(seed, 'push');
    writeFileSync(path.join(profile.workspace, 'Moved/dirty', 'local.txt'), 'keep dirty work');
    const ids = catalog.repositories.map((r) => r.id);
    const pull = run(['repo', 'pull', ...ids.flatMap((id) => ['--repo', id]), '--plan']);
    const batch = flags(profile, ['plan', 'apply', pull.data.plan.id]);
    assert.equal(batch.exit, 6);
    assert.equal(batch.status, 'partially-succeeded');
    assert.equal(batch.errors[0].code, 'PARTIAL_FAILURE');
    assert.equal(ajv.getSchema('urn:warigari:schema:git-batch:1')(batch.data), true);
    assert.equal(batch.data.items.filter((i) => i.status === 'succeeded').length, 1);
    const failed = batch.data.items.find((i) => i.status === 'failed').entityId;
    const succeeded = batch.data.items.find((i) => i.status === 'succeeded').entityId;
    assert.equal(
      flags(profile, ['operation', 'retry', batch.data.id, '--repo', succeeded]).ok,
      false
    );
    rmSync(path.join(profile.workspace, 'Moved/dirty', 'local.txt'));
    const retry = flags(profile, ['operation', 'retry', batch.data.id, '--repo', failed]);
    assert.equal(retry.data.targets.length, 1);
    assert.equal(retry.data.targets[0].repository.id, failed);
    const retried = flags(profile, ['plan', 'apply', retry.data.plan.id]);
    assert.equal(retried.ok, true);
    const status = run(['repo', 'status']);
    validateData('repo.status', 'execute', status);
    assert.equal(status.data.totals.unknownCount, 0);
    evidence.checks.push(
      'Flag-only scan/registration, stable IDs, occupied conflict resolution, stale --yes rejection, true partial local pull, per-item errors and selective retry'
    );
  } finally {
    profile.stop();
    fixture.stop();
  }
});

test('a schema-driven JSON-only CLI client restores a second device and explicitly resolves catalog conflicts and orphans', () => {
  const fixture = syncFixture();
  const a = temporary(),
    b = temporary();
  a.environment = fixture.environment;
  b.environment = fixture.environment;
  try {
    // Fixture executable runs the production CLI/core with only external adapters replaced.
    const A = requestClient(fixture.executable, a),
      B = requestClient(fixture.executable, b);
    mkdirSync(path.join(a.workspace, 'Personal'));
    fixture.git(a.workspace, 'clone', fixture.project, 'Personal/project');
    fixture.git(
      path.join(a.workspace, 'Personal/project'),
      'remote',
      'set-url',
      'origin',
      'https://github.com/developer/project.git'
    );
    writeFileSync(path.join(a.workspace, 'Personal/project/a-only'), 'A only');
    const created = planned(A, 'workspace.create', { name: 'Default', root: a.workspace });
    const ws = created.data.receipt.workspaceId;
    const scan = A('scan', {}, ws);
    planned(
      A,
      'scan.register',
      {
        scanId: scan.data.id,
        candidateIds: scan.data.candidates.filter((c) => c.registerable).map((c) => c.id)
      },
      ws
    );
    const catalog = A('category.list', {}, ws).data;
    const category = catalog.categories[0].id,
      repo = catalog.repositories[0].id;
    const config = {
      repository: { host: 'github.com', owner: 'developer', name: 'catalog' },
      branch: 'main',
      transport: 'https'
    };
    for (const client of [A, B]) {
      client('auth.select', { account: 'developer' }, undefined, 'execute', { ok: true });
      planned(client, 'sync.connect', config);
    }
    planned(A, 'sync.upload');
    planned(B, 'sync.download');
    assert.equal(B('sync.status').data.unconfiguredWorkspaces[0].id, ws);
    assert.equal(existsSync(path.join(b.workspace, 'Personal')), false);
    planned(B, 'workspace.attach', { root: b.workspace }, ws);
    planned(B, 'category.place', { categoryId: category }, ws);
    planned(B, 'repo.clone', { repositoryIds: [repo] }, ws);
    assert.equal(existsSync(path.join(b.workspace, 'Personal/project/a-only')), false);
    writeFileSync(path.join(b.workspace, 'Personal/project/b-only'), 'B only');
    planned(A, 'category.rename', { categoryId: category, name: 'Alpha' }, ws);
    planned(B, 'category.rename', { categoryId: category, name: 'Beta' }, ws);
    planned(A, 'sync.upload');
    const conflict = B('sync.download', {}, undefined, 'plan', { ok: true });
    assert.equal(conflict.data.plan.state, 'blocked');
    assert.equal(
      B('plan.apply', { planId: conflict.data.plan.id }, undefined, 'execute', { confirm: true })
        .errors[0].code,
      'PLAN_BLOCKED'
    );
    const choice = conflict.data.plan.conflicts[0];
    assert.equal(
      B('plan.resolve', {
        planId: conflict.data.plan.id,
        resolutions: [
          { conflictId: choice.id, choice: 'use-remote' },
          { conflictId: choice.id, choice: 'keep-local' }
        ]
      }).errors[0].code,
      'INVALID_ARGUMENT'
    );
    assert.ok(choice.choices.includes('use-remote'));
    const resolved = B(
      'plan.resolve',
      {
        planId: conflict.data.plan.id,
        resolutions: [{ conflictId: choice.id, choice: 'use-remote' }]
      },
      undefined,
      'execute',
      { ok: true }
    );
    B('plan.apply', { planId: resolved.data.plan.id }, undefined, 'execute', { ok: true });
    assert.equal(existsSync(path.join(b.workspace, 'Beta/project/b-only')), true);
    planned(B, 'category.place', { categoryId: category }, ws);
    assert.equal(readFileSync(path.join(b.workspace, 'Alpha/project/b-only'), 'utf8'), 'B only');
    planned(A, 'repo.remove', { repositoryId: repo, removalPolicy: 'keep-files' }, ws);
    planned(A, 'sync.upload');
    planned(B, 'sync.download');
    assert.equal(B('sync.status').data.orphanBindings[0].binding.entityId, repo);
    planned(B, 'orphan.remove', { entityId: repo, removalPolicy: 'keep-files' }, ws);
    assert.equal(readFileSync(path.join(b.workspace, 'Alpha/project/b-only'), 'utf8'), 'B only');
    evidence.checks.push(
      'Advertised schemas drive stdin JSON CLI, two-device manual sync, root attachment, selected clone, explicit catalog conflict resolution and orphan keep-files'
    );
  } finally {
    a.stop();
    b.stop();
    fixture.stop();
  }
});
after(() => {
  mkdirSync(path.join(root, 'dist'), { recursive: true });
  evidence.completedChecks = evidence.checks.length;
  writeFileSync(
    path.join(root, 'dist/automation-smoke.json'),
    JSON.stringify(evidence, null, 2) + '\n'
  );
});

test('the documented dependency-free client preserves outcomes and never automatically confirms execution', async () => {
  const { WarigariClient } = await import('../examples/automation-client.mjs');
  const profile = temporary();
  try {
    const client = new WarigariClient({
      executable: binary,
      env: { ...process.env, WARIGARI_DATA_DIR: profile.data },
      timeoutMs: 15000
    });
    assert.equal(client.capabilities.automation.maxRequestBytes, 65536);
    const args = { name: 'Example', root: profile.workspace };
    const denied = client.request('workspace.create', { arguments: args });
    assert.equal(denied.exitCode, 3);
    assert.equal(existsSync(path.join(profile.data, 'state.json')), false);
    const preview = client.request('workspace.create', { arguments: args, mode: 'plan' });
    assert.equal(preview.result.status, 'planned');
    const applied = client.request('plan.apply', {
      arguments: { planId: preview.result.data.plan.id }
    });
    assert.equal(applied.result.ok, true);
    const id = `req_${randomUUID()}`;
    const listed = client.request('workspace.list', { requestId: id });
    assert.equal(listed.result.requestId, id);
    assert.equal(listed.result.data.workspaces.length, 1);
    evidence.checks.push(
      'Documented client uses only built-in Node modules, explicit confirmations and typed stdin requests; failures remain inspectable outcomes'
    );
  } finally {
    profile.stop();
  }
});
