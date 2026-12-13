import assert from 'node:assert/strict';
import { test } from 'node:test';
import { execFile, execFileSync } from 'node:child_process';
import { copyFileSync, mkdirSync, readFileSync, writeFileSync, readdirSync, existsSync } from 'node:fs';
import path from 'node:path';
import { randomUUID } from 'node:crypto';
import { binary, startRuntime } from './support/runtime.mjs';
import { validateContract } from '../scripts/contract-validator.mjs';

const id = () => `req_${randomUUID()}`;
const cli = (runtime, args) =>
  new Promise((resolve, reject) => {
    execFile(
      binary,
      [...args, '--json', '--non-interactive'],
      { env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory } },
      (error, stdout) => {
        try {
          const result = JSON.parse(stdout);
          assert.deepEqual(validateContract('result', result), []);
          resolve({ code: error?.code ?? 0, ...result });
        } catch (cause) {
          reject(cause);
        }
      }
    );
  });
async function session(runtime) {
  const url = runtime.result.data.url;
  const token = new URLSearchParams(new URL(runtime.launchURL).hash.slice(1)).get('bootstrap');
  const response = await fetch(`${url}/api/v1/session/bootstrap`, {
    method: 'POST',
    headers: { Origin: url, 'Content-Type': 'application/json' },
    body: JSON.stringify({ token })
  });
  const envelope = await response.json();
  const headers = {
    Origin: url,
    'Content-Type': 'application/json',
    Cookie: response.headers.get('set-cookie').split(';')[0],
    'X-Warigari-CSRF': envelope.data.csrfToken
  };
  const post = async (body) => {
    const response = await fetch(`${url}/api/v1/commands`, {
      method: 'POST',
      headers,
      body: typeof body === 'string' ? body : JSON.stringify(body)
    });
    return { http: response.status, ...(await response.json()) };
  };
  return {
    post,
    command: (command, args = {}, workspaceId, mode = 'execute') =>
      post({
        apiVersion: 1,
        requestId: id(),
        command,
        mode,
        arguments: args,
        ...(workspaceId ? { workspaceId } : {})
      })
  };
}

test('CLI and HTTP share durable workspaces, concurrent writes, stale plans, and explicit recovery', async () => {
  const runtime = await startRuntime();
  try {
    const api = await session(runtime);
    const fresh = await api.command('workspace.list');
    assert.equal(fresh.data.initialized, false);
    assert.equal(existsSync(runtime.dataDirectory), false);
    const dry = await cli(runtime, [
      'workspace',
      'create',
      '--root',
      runtime.workspaceRoot,
      '--dry-run'
    ]);
    assert.equal(dry.status, 'planned');
    assert.equal(dry.data.persisted, false);
    assert.equal(existsSync(runtime.dataDirectory), false);
    assert.equal(
      (await cli(runtime, ['workspace', 'create', '--root', runtime.workspaceRoot])).errors[0].code,
      'USER_SELECTION_REQUIRED'
    );
    const request = id();
    const args = [
      'workspace',
      'create',
      '--root',
      runtime.workspaceRoot,
      '--yes',
      '--request-id',
      request
    ];
    const created = await cli(runtime, args);
    assert.equal(created.code, 0);
    assert.deepEqual((await cli(runtime, args)).data.receipt, created.data.receipt);
    assert.equal(
      (await cli(runtime, [...args, '--name', 'Different'])).errors[0].code,
      'REQUEST_ID_REUSED'
    );
    const workspaceId = created.data.receipt.workspaceId;
    const otherRoot = path.join(runtime.directory, 'new-root');
    mkdirSync(otherRoot);
    writeFileSync(path.join(runtime.workspaceRoot, 'uncommitted.txt'), 'keep me');
    const planned = await api.command(
      'workspace.set-root',
      { root: otherRoot },
      workspaceId,
      'plan'
    );
    assert.equal(planned.status, 'planned');
    const jobs = Array.from({ length: 10 }, (_, index) => {
      const root = path.join(runtime.directory, `parallel-${index}`);
      mkdirSync(root);
      return index % 2
        ? api.command('workspace.create', { name: `HTTP ${index}`, root })
        : cli(runtime, ['workspace', 'create', '--name', `CLI ${index}`, '--root', root, '--yes']);
    });
    const results = await Promise.all(jobs);
    results.forEach((result) => assert.equal(result.ok, true, JSON.stringify(result)));
    const all = await api.command('workspace.list');
    assert.deepEqual(validateContract('workspace-list', all.data), []);
    assert.equal(all.data.workspaces.length, 11);
    assert.equal(all.data.activeWorkspaceId, workspaceId);
    assert.equal(
      (await api.command('plan.apply', { planId: planned.data.plan.id })).errors[0].code,
      'PLAN_STALE'
    );
    const next = await api.command('workspace.set-root', { root: otherRoot }, workspaceId, 'plan');
    assert.equal((await cli(runtime, ['plan', 'apply', next.data.plan.id])).code, 0);
    assert.equal(
      readFileSync(path.join(runtime.workspaceRoot, 'uncommitted.txt'), 'utf8'),
      'keep me'
    );
    assert.deepEqual(readdirSync(otherRoot), []);
    const roots = await cli(runtime, ['workspace', 'list']);
    assert.equal(roots.data.workspaces.find((w) => w.id === workspaceId).root, otherRoot);
    const pick = roots.data.workspaces.find((w) => w.id !== workspaceId).id;
    assert.equal(
      (await cli(runtime, ['workspace', 'select', '--workspace', pick, '--yes'])).ok,
      true
    );
    assert.equal((await api.command('workspace.list')).data.activeWorkspaceId, pick);
    const snapshotFile = path.join(runtime.dataDirectory, 'state.json');
    const backups = await api.command('storage.backups');
    assert.ok(backups.data.backups.length >= 12);
    writeFileSync(snapshotFile, '{corrupt');
    assert.equal((await api.command('workspace.list')).ok, false);
    assert.equal(
      (await cli(runtime, ['workspace', 'select', '--workspace', pick, '--yes'])).ok,
      false
    );
    assert.equal(readFileSync(snapshotFile, 'utf8'), '{corrupt');
    const backupId = backups.data.backups.find((b) => b.workspaces === 11).id;
    const recovery = await api.command('storage.restore', { backupId }, undefined, 'dry-run');
    assert.equal(recovery.ok, true);
    assert.equal(
      (await api.command('storage.restore', { backupId })).errors[0].code,
      'USER_SELECTION_REQUIRED'
    );
    const restored = await api.command('storage.restore', {
      backupId,
      expectedCurrentDigest: recovery.data.currentDigest
    });
    assert.equal(restored.data.restored, true);
    assert.equal((await api.command('workspace.list')).data.workspaces.length, 11);
    assert.ok(readdirSync(path.join(runtime.dataDirectory, 'preserved')).length >= 2);
  } finally {
    await runtime.stop();
  }
});

test('HTTP rejects extra, duplicate, malformed, or unscoped input before writing metadata', async () => {
  const runtime = await startRuntime();
  try {
    const api = await session(runtime);
    const base = {
      apiVersion: 1,
      requestId: id(),
      command: 'workspace.create',
      mode: 'execute',
      arguments: { name: 'Default', root: runtime.workspaceRoot }
    };
    for (const body of [
      { ...base, surprise: true },
      { ...base, arguments: { ...base.arguments, surprise: true } },
      { ...base, command: 'workspace.set-root', arguments: { root: runtime.workspaceRoot } },
      { ...base, requestId: 'bad' },
      { ...base, workspaceId: null },
      JSON.stringify(base).replace('"name":"Default"', '"name":"Default","name":"Other"')
    ]) {
      const result = await api.post(body);
      assert.equal(result.http, 400, JSON.stringify(result));
      assert.equal(result.ok, false);
      assert.deepEqual(
        validateContract('result', {
          apiVersion: result.apiVersion,
          requestId: result.requestId,
          ok: result.ok,
          status: result.status,
          data: result.data,
          errors: result.errors
        }),
        []
      );
    }
    assert.equal(existsSync(runtime.dataDirectory), false);
  } finally {
    await runtime.stop();
  }
});

test('readiness reads only the selected projects and credential names through CLI and HTTP', async () => {
  const runtime = await startRuntime();
  try {
    const api = await session(runtime);
    const workspace = await cli(runtime, ['workspace', 'create', '--root', runtime.workspaceRoot, '--yes']);
    assert.equal(workspace.ok, true);
    const workspaceId = workspace.data.receipt.workspaceId;
    const folder = path.join(runtime.workspaceRoot, 'chosen');
    mkdirSync(folder);
    execFileSync('git', ['init', '--quiet', folder]);
    writeFileSync(path.join(folder, '.tool-versions'), 'nodejs 24\n');
    writeFileSync(path.join(folder, 'mise.toml'), '[tools]\nruby = "3.4"\n[env]\nTOKEN = "private-config-value"\n');
    const listed = await api.command('repo.add', { relativePath: 'chosen', categoryId: null }, workspaceId, 'plan');
    assert.equal(listed.ok, true, JSON.stringify(listed));
    assert.equal((await api.command('plan.apply', { planId: listed.data.plan.id })).ok, true);
    const catalog = await api.command('repo.list', {}, workspaceId);
    const project = catalog.data.repositories[0].id;
    const planned = await cli(runtime, ['setup', 'plan', '--workspace', workspaceId, '--repo', project, '--credential', 'PROJECT_TOKEN']);
    assert.equal(planned.ok, true, JSON.stringify(planned));
    assert.deepEqual(validateContract('setup', planned.data), []);
    assert.equal(planned.data.ready, false);
    assert.equal(planned.data.mode, 'selected');
    const { setupId } = planned.data;
    const inspection = await api.command('setup.inspect', {});
    assert.ok(inspection.data.setups.some(row => row.setupId === setupId));
    const verified = await api.command('setup.verify', { setupId });
    assert.equal(verified.data.stage, planned.data.stage);
    assert.equal((await cli(runtime, ['setup', 'cancel', setupId, '--yes'])).data.cancelled, true);
    assert.equal((await api.command('setup.resume', { setupId })).data.stage, 'cancelled');
    const healthArgs = ['workspace', 'health', '--workspace', workspaceId, '--repo', project];
    const recorded = await cli(runtime, healthArgs);
    assert.equal(recorded.ok, true, JSON.stringify(recorded));
    assert.deepEqual(validateContract('workspace-health', recorded.data), []);
    assert.equal(recorded.data.counts.unchecked, 1);
    assert.deepEqual((await api.command('workspace.health', { repositoryIds: [project] }, workspaceId)).data, recorded.data);
    const live = await cli(runtime, [...healthArgs, '--inspect', '--credential', 'PROJECT_TOKEN']);
    assert.equal(live.ok, true, JSON.stringify(live));
    assert.deepEqual(validateContract('workspace-health', live.data), []);
    assert.ok(live.data.checkedAt);
    assert.ok(live.data.projects[0].check.issues.includes('credential'));
    assert.equal(live.data.projects[0].next, 'review-git');
    const flags = ['--workspace', workspaceId, '--repository', project, '--credential', 'PROJECT_TOKEN'];
    const result = await cli(runtime, ['workspace', 'readiness', ...flags]);
    assert.equal(result.ok, true, JSON.stringify(result));
    assert.deepEqual(validateContract('workspace-readiness', result.data), []);
    const http = await api.command('workspace.readiness', { repositoryIds: [project], credentialNames: ['PROJECT_TOKEN'] }, workspaceId);
    assert.deepEqual(http.data, result.data);
    assert.deepEqual(result.data.projects, [{ id: project, path: 'chosen', state: 'ready', remoteAccess: 'unverified' }]);
    assert.deepEqual(result.data.credentials, [{ name: 'PROJECT_TOKEN', state: 'unavailable' }]);
    const detail = await cli(runtime, ['workspace', 'readiness', ...flags, '--project-tools']);
    assert.equal(detail.ok, true, JSON.stringify(detail));
    assert.deepEqual(validateContract('workspace-readiness', detail.data), []);
    const detailHTTP = await api.command('workspace.readiness', {
      repositoryIds: [project], credentialNames: ['PROJECT_TOKEN'], projectTools: true
    }, workspaceId);
    assert.deepEqual(detailHTTP.data, detail.data);
    const environment = detail.data.projects[0].environment;
    assert.equal(environment.state, 'inspected');
    assert.deepEqual(environment.sources.map(source => ({
      path: source.path, state: source.state, tools: source.tools.map(({ name, versions }) => ({ name, versions }))
    })), [
      { path: '.tool-versions', state: 'declared', tools: [{ name: 'nodejs', versions: ['24'] }] },
      { path: 'mise.toml', state: 'declared', tools: [{ name: 'ruby', versions: ['3.4'] }] }
    ]);
    assert.equal(JSON.stringify(detail).includes('private-config-value'), false);
    const empty = await api.command('workspace.readiness', {}, workspaceId);
    assert.deepEqual(empty.data.projects, []);
    assert.deepEqual(empty.data.credentials, []);
    const selection = await cli(runtime, ['workspace', 'restore-selection', ...flags.slice(0, 4), '--expect-revision=', '--yes']);
    assert.equal(selection.ok, true, JSON.stringify(selection));
    const saved = await api.command('workspace.readiness', {}, workspaceId);
    assert.deepEqual(saved.data.projects, result.data.projects);
  } finally {
    await runtime.stop();
  }
});

test('environment exec resolves managed Node in the checkout, preserves argv and leaves the parent untouched', async () => {
  const runtime = await startRuntime();
  try {
    const created = await cli(runtime, ['workspace', 'create', '--root', runtime.workspaceRoot, '--yes']);
    const workspace = created.data.receipt.workspaceId;
    const dir = path.join(runtime.workspaceRoot, 'app');
    mkdirSync(dir);
    const git = (...args) => execFileSync('git', args, { cwd: dir });
    git('init', '--quiet');
    git('-c', 'user.name=Test', '-c', 'user.email=test@example.invalid', 'commit', '--allow-empty', '-m', 'init');
    const add = await cli(runtime, ['repo', 'add', '--workspace', workspace, '--path', 'app', '--category', 'root', '--yes']);
    assert.equal(add.ok, true, JSON.stringify(add));
    const repo = (await cli(runtime, ['repo', 'list', '--workspace', workspace])).data.repositories[0].id;
    const flags = ['--workspace', workspace, '--repo', repo];
    const version = process.versions.node;
    const bin = path.join(runtime.dataDirectory, 'runtimes', 'installs', 'node', version, 'bin');
    mkdirSync(bin, { recursive: true });
    const node = path.join(bin, process.platform === 'win32' ? 'node.exe' : 'node');
    copyFileSync(process.execPath, node);
    const save = await cli(runtime, ['environment', 'save', ...flags, '--tool', 'node@' + version, '--yes']);
    assert.equal(save.ok, true, JSON.stringify(save));
    const shown = await cli(runtime, ['environment', 'show', ...flags]);
    assert.equal(shown.data?.canLaunch, true, JSON.stringify(shown));
    assert.deepEqual(validateContract('activation', shown.data), []);
    assert.deepEqual(shown.data.pathEntries, [bin]);
    const env = { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory };
    const parent = process.env.PATH;
    const run = (...args) => execFileSync(binary, ['environment', 'exec', ...flags, '--', 'node', ...args], { env, encoding: 'utf8' });
    const output = JSON.parse(run('-e', 'console.log(JSON.stringify([process.execPath, process.cwd(), process.argv[1],process.env.PATH]))', 'a b & c'));
    assert.deepEqual(output.slice(0, 3), [node, dir, 'a b & c']);
    assert.equal(output[3].split(path.delimiter)[0], bin);
    assert.equal(process.env.PATH, parent);
    assert.throws(() => run('-e', 'process.exit(17)'), { status: 17 });
    writeFileSync(path.join(dir, '.nvmrc'), '10.0.0');
    assert.equal((await cli(runtime, ['environment', 'show', ...flags])).data.canLaunch, false);
  } finally {
    await runtime.stop();
  }
});
