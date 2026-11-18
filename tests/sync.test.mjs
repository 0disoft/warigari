import assert from 'node:assert/strict';
import { test } from 'node:test';
import { spawnSync } from 'node:child_process';
import { existsSync } from 'node:fs';
import { binary, startRuntime } from './support/runtime.mjs';
import { validateContract } from '../scripts/contract-validator.mjs';
test('the sync CLI exposes empty local state and refuses implicit or unconfigured writes', async () => {
  const runtime = await startRuntime();
  try {
    const run = (args) => {
      const p = spawnSync(binary, [...args, '--json', '--non-interactive'], {
        encoding: 'utf8',
        env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory }
      });
      const r = JSON.parse(p.stdout);
      assert.deepEqual(validateContract('result', r), []);
      return r;
    };
    const status = run(['sync', 'status']);
    assert.equal(status.ok, true);
    assert.equal(status.data.connected, false);
    assert.equal(status.data.automaticSync, false);
    assert.deepEqual(status.data.orphanBindings, []);
    assert.equal(run(['sync', 'download']).errors[0].code, 'USER_SELECTION_REQUIRED');
    assert.equal(run(['sync', 'upload', '--plan']).errors[0].code, 'USER_SELECTION_REQUIRED');
    assert.equal(
      run(['sync', 'connect', '--repository', 'developer/catalog', '--plan']).errors[0].code,
      'USER_SELECTION_REQUIRED'
    );
    assert.equal(existsSync(`${runtime.dataDirectory}/state.json`), false);
    const schema = run(['schema']);
    for (const id of [
      'sync.connect',
      'sync.upload',
      'sync.download',
      'category.place',
      'repo.place',
      'workspace.attach',
      'orphan.remove'
    ])
      assert.ok(schema.data.implementedCommands.includes(id));
  } finally {
    await runtime.stop();
  }
});
