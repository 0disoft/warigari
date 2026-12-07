import assert from 'node:assert/strict';
import { test } from 'node:test';
import { spawnSync } from 'node:child_process';
import { mkdirSync, writeFileSync, readFileSync, readdirSync } from 'node:fs';
import { createHash, randomUUID } from 'node:crypto';
import path from 'node:path';
import { binary, startRuntime } from './support/runtime.mjs';
import { validateContract } from '../scripts/contract-validator.mjs';

function cli(runtime, args) {
  const processResult = spawnSync(binary, [...args, '--json', '--non-interactive'], {
    encoding: 'utf8',
    env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory }
  });
  assert.equal(processResult.error, undefined);
  const result = JSON.parse(processResult.stdout);
  assert.deepEqual(validateContract('result', result), []);
  return { ...result, exit: processResult.status };
}
function snapshot(root) {
  const hash = createHash('sha256');
  function walk(directory) {
    for (const entry of readdirSync(directory, { withFileTypes: true }).sort((a, b) =>
      a.name.localeCompare(b.name)
    )) {
      const file = path.join(directory, entry.name);
      hash.update(path.relative(root, file));
      if (entry.isDirectory()) walk(file);
      else if (entry.isFile()) hash.update(readFileSync(file));
    }
  }
  walk(root);
  return hash.digest('hex');
}

test('CLI discovery and HTTP selected registration preserve source files and stable bindings', async () => {
  const runtime = await startRuntime();
  try {
    const repo = path.join(runtime.workspaceRoot, 'personal', 'project');
    mkdirSync(repo, { recursive: true });
    const env = Object.fromEntries(
      Object.entries(process.env).filter(([key]) => !key.toUpperCase().startsWith('GIT_'))
    );
    const init = spawnSync('git', ['init', '--template=', '--initial-branch=main', repo], {
      env,
      encoding: 'utf8'
    });
    assert.equal(init.status, 0, init.stderr);
    writeFileSync(
      path.join(repo, '.git', 'config'),
      '[core]\n repositoryformatversion = 0\n bare = false\n[remote "origin"]\n url = https://fake:never-expose-this@github.com/example/project.git\n'
    );
    mkdirSync(path.join(repo, 'src', 'nested'), { recursive: true });
    mkdirSync(path.join(runtime.workspaceRoot, 'unselected'));
    mkdirSync(path.join(runtime.workspaceRoot, 'node_modules', 'ignored'), { recursive: true });
    writeFileSync(path.join(repo, 'uncommitted.txt'), 'keep these bytes');
    writeFileSync(
      path.join(runtime.workspaceRoot, '.warigariignore'),
      '# shared root policy\nunselected/\n'
    );
    const before = snapshot(runtime.workspaceRoot);
    const created = cli(runtime, ['workspace', 'create', '--root', runtime.workspaceRoot, '--yes']);
    assert.equal(created.ok, true);
    const workspaceId = created.data.receipt.workspaceId;
    assert.equal(cli(runtime, ['scan']).exit, 2);
    const scanned = cli(runtime, ['scan', '--workspace', workspaceId]);
    assert.equal(scanned.ok, true, JSON.stringify(scanned));
    assert.deepEqual(validateContract('scan', scanned.data), []);
    assert.equal(JSON.stringify(scanned).includes('never-expose-this'), false);
    assert.equal(
      scanned.data.candidates.some((c) => c.relativePath.includes('/src')),
      false
    );
    assert.equal(
      scanned.data.candidates.some((c) => c.relativePath.startsWith('node_modules')),
      false
    );
    const candidate = scanned.data.candidates.find((c) => c.relativePath === 'personal/project');
    assert.equal(candidate.structure, 'github');
    const url = runtime.result.data.url;
    const token = new URLSearchParams(new URL(runtime.launchURL).hash.slice(1)).get('bootstrap');
    const session = await fetch(`${url}/api/v1/session/bootstrap`, {
      method: 'POST',
      headers: { Origin: url, 'Content-Type': 'application/json' },
      body: JSON.stringify({ token })
    });
    const csrf = (await session.json()).data.csrfToken;
    const post = async (mode, selectedWorkspace = workspaceId) => {
      const response = await fetch(`${url}/api/v1/commands`, {
        method: 'POST',
        headers: {
          Origin: url,
          'Content-Type': 'application/json',
          Cookie: session.headers.get('set-cookie').split(';')[0],
          'X-Warigari-CSRF': csrf
        },
        body: JSON.stringify({
          apiVersion: 1,
          requestId: `req_${randomUUID()}`,
          command: 'scan.register',
          mode,
          workspaceId: selectedWorkspace,
          arguments: { scanId: scanned.data.id, candidateIds: [candidate.id] }
        })
      });
      return response.json();
    };
    const preview = await post('plan');
    assert.equal(preview.ok, true, JSON.stringify(preview));
    assert.deepEqual(preview.data.resultingPaths, ['personal', 'personal/project']);
    const wrong = cli(runtime, [
      'plan',
      'apply',
      preview.data.plan.id,
      '--workspace',
      `ws_${randomUUID()}`
    ]);
    assert.equal(wrong.errors[0].code, 'PLAN_BLOCKED');
    const requestId = `req_${randomUUID()}`;
    const apply = ['plan', 'apply', preview.data.plan.id, '--request-id', requestId];
    const committed = cli(runtime, apply);
    assert.equal(committed.ok, true, JSON.stringify(committed));
    assert.deepEqual(cli(runtime, apply).data.receipt, committed.data.receipt);
    const secondScan = cli(runtime, ['scan', '--workspace', workspaceId]);
    const repeated = secondScan.data.candidates.find((c) => c.relativePath === 'personal/project');
    assert.equal(repeated.existingEntityId, candidate.entityId);
    const again = cli(runtime, [
      'scan',
      'register',
      '--workspace',
      workspaceId,
      '--scan',
      secondScan.data.id,
      '--candidate',
      repeated.id,
      '--yes'
    ]);
    assert.equal(again.ok, true, JSON.stringify(again));
    const listing = cli(runtime, ['workspace', 'list']);
    assert.equal(listing.data.workspaces[0].categoryCount, 1);
    assert.equal(listing.data.workspaces[0].repositoryCount, 1);
    assert.equal(listing.data.workspaces[0].bindingCount, 2);
    assert.equal(listing.data.workspaces[0].hasUnapplied, false);
    assert.equal(snapshot(runtime.workspaceRoot), before);
  } finally {
    await runtime.stop();
  }
});

test('CLI picks a named GitLab.com remote without exposing raw Git URLs', async () => {
  const runtime = await startRuntime();
  try {
    const dir = path.join(runtime.workspaceRoot, 'mixed');
    const init = spawnSync('git', ['init', '--template=', '--initial-branch=main', dir], { encoding: 'utf8' });
    assert.equal(init.status, 0, init.stderr);
    writeFileSync(path.join(dir, '.git', 'config'), [
      '[core]', ' repositoryformatversion = 0', ' bare = false',
      '[remote "origin"]', ' url = git@gitlab.com:team/subgroup/project.git',
      '[remote "upstream"]', ' url = https://fixture:redact-me@github.com/team/project.git', ''
    ].join('\n'));
    const created = cli(runtime, ['workspace', 'create', '--root', runtime.workspaceRoot, '--yes']);
    assert.equal(created.ok, true, JSON.stringify(created));
    const scope = ['--workspace', created.data.receipt.workspaceId];
    const scanned = cli(runtime, ['scan', ...scope]);
    assert.equal(scanned.ok, true, JSON.stringify(scanned));
    assert.deepEqual(validateContract('scan', scanned.data), []);
    const candidate = scanned.data.candidates.find(row => row.relativePath === 'mixed');
    assert.deepEqual(candidate.gitLabRemotes, [{ name: 'origin', project: 'team/subgroup/project' }]);
    assert.equal(JSON.stringify(scanned).includes('redact-me'), false);
    const command = ['scan', 'register', ...scope, '--scan', scanned.data.id, '--candidate', candidate.id];
    assert.equal(cli(runtime, [...command, '--plan']).errors[0].code, 'USER_SELECTION_REQUIRED');
    const preview = cli(runtime, [...command, '--remote', candidate.id + '=origin', '--plan']);
    assert.equal(preview.ok, true, JSON.stringify(preview));
    const applied = cli(runtime, ['plan', 'apply', preview.data.plan.id, ...scope]);
    assert.equal(applied.ok, true, JSON.stringify(applied));
    assert.equal(cli(runtime, ['repo', 'gitlab', candidate.entityId, ...scope]).data.project, 'team/subgroup/project');
  } finally {
    await runtime.stop();
  }
});
