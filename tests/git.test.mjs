import assert from 'node:assert/strict';
import { test } from 'node:test';
import { spawnSync, execFileSync } from 'node:child_process';
import { writeFileSync, readFileSync } from 'node:fs';
import { fixture } from './support/git-fixture.mjs';
import path from 'node:path';
import { randomUUID } from 'node:crypto';
import { binary, startRuntime } from './support/runtime.mjs';
import { validateContract } from '../scripts/contract-validator.mjs';

test('Git CLI and HTTP share plans, fetch counts, dirty pull guards, and durable per-item results', async () => {
  const runtime = await startRuntime();
  try {
    const { cli, git, workspace, repository, directory } = fixture(runtime);
    const scoped = (args) => cli([...args, '--workspace', workspace]);
    let result = scoped(['repo', 'status']);
    assert.equal(result.ok, true);
    assert.equal(result.data.repositories[0].state, 'stale');
    assert.equal(result.data.repositories[0].incoming, 0);
    assert.deepEqual(validateContract('git-status', result.data.repositories[0]), []);
    const preview = scoped(['repo', 'fetch', '--repo', repository, '--plan']);
    assert.equal(preview.status, 'planned');
    assert.equal(git(directory, ['rev-parse', 'HEAD']), preview.data.targets[0].status.head);
    const token = new URLSearchParams(new URL(runtime.launchURL).hash.slice(1)).get('bootstrap');
    const bootstrap = await fetch(`${runtime.result.data.url}/api/v1/session/bootstrap`, {
      method: 'POST',
      headers: { Origin: runtime.result.data.url, 'Content-Type': 'application/json' },
      body: JSON.stringify({ token })
    });
    const session = await bootstrap.json();
    const cookie = bootstrap.headers.get('set-cookie').split(';')[0];
    const call = async (command, args) =>
      (
        await fetch(`${runtime.result.data.url}/api/v1/commands`, {
          method: 'POST',
          headers: {
            Origin: runtime.result.data.url,
            Cookie: cookie,
            'X-Warigari-CSRF': session.data.csrfToken,
            'Content-Type': 'application/json'
          },
          body: JSON.stringify({
            apiVersion: 1,
            requestId: `req_${randomUUID()}`,
            command,
            workspaceId: workspace,
            mode: 'execute',
            arguments: args
          })
        })
      ).json();
    result = await call('plan.apply', { planId: preview.data.plan.id });
    assert.equal(result.ok, true, JSON.stringify(result));
    assert.deepEqual(validateContract('git-batch', result.data), []);
    assert.equal(result.data.items[0].gitStatus.state, 'fresh');
    const operation = result.data.id;
    assert.equal(cli(['operation', 'show', operation]).data.id, operation);
    const history = cli(['operation', 'list']);
    assert.deepEqual(validateContract('operation-list', history.data), []);
    assert.equal(history.data.gitOperations.length, 1);
    writeFileSync(path.join(directory, 'untracked'), 'keep');
    result = scoped(['repo', 'pull', '--repo', repository, '--yes']);
    assert.equal(result.ok, false);
    assert.equal(result.errors[0].code, 'GIT_DIRTY');
    assert.equal(readFileSync(path.join(directory, 'untracked'), 'utf8'), 'keep');
    assert.equal(cli(['operation', 'retry', operation, '--repo', repository]).ok, false);
    result = cli(['auth', 'login']);
    assert.equal(result.errors[0].code, 'AUTH_REQUIRED');
  } finally {
    await runtime.stop();
  }
});
