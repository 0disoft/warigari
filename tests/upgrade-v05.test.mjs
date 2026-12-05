import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, realpathSync, rmSync, writeFileSync, readFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { binary } from './support/runtime.mjs';

test('a v0.5.0 profile, its backups, and an unapplied v0.5.0 plan survive upgrade', () => {
  const previous = process.env.WARIGARI_V05_BINARY;
  assert.ok(previous && path.isAbsolute(previous), 'Set WARIGARI_V05_BINARY to an absolute v0.5.0 executable path.');
  const scratch = realpathSync.native(mkdtempSync(path.join(tmpdir(), 'warigari-v05-')));
  try {
    const data = path.join(scratch, 'data');
    const root = path.join(scratch, 'projects');
    mkdirSync(root);
    const env = { ...process.env, WARIGARI_DATA_DIR: data };
    const run = (executable, ...args) => {
      const result = JSON.parse(execFileSync(executable, [...args, '--non-interactive', '--json'], { env, encoding: 'utf8' }));
      assert.equal(result.ok, true, result.errors[0]?.message);
      return result.data;
    };
    const old = (...args) => run(previous, ...args);
    const next = (...args) => run(binary, ...args);

    assert.equal(old('version').version, '0.5.0');
    const { workspaceId } = old('workspace', 'create', '--name', 'Existing', '--root', root, '--yes').receipt;
    old('category', 'add', '--workspace', workspaceId, '--name', 'Before', '--yes');
    writeFileSync(path.join(root, 'Before', 'local.txt'), 'same file');
    const [category] = old('category', 'list', '--workspace', workspaceId).categories;
    const { plan } = old('category', 'rename', category.id, '--workspace', workspaceId, '--name', 'After', '--plan');
    const oldBackups = old('storage', 'backups').backups;
    assert.ok(oldBackups.length > 0);
    const original = readFileSync(path.join(data, 'state.json'));

    const version = next('version');
    assert.equal(version.apiVersion, 1);
    assert.equal(version.schemaVersion, 1);
    assert.ok(version.implementedCommands.includes('vault.add'));
    assert.equal(next('workspace', 'list').workspaces[0].id, workspaceId);
    assert.equal(next('plan', 'show', plan.id).plan.id, plan.id);
    const backupIDs = new Set(next('storage', 'backups').backups.map(backup => backup.id));
    assert.ok(oldBackups.every(backup => backupIDs.has(backup.id)));
    assert.deepEqual(readFileSync(path.join(data, 'state.json')), original);

    next('plan', 'apply', plan.id);
    const [after] = old('category', 'list', '--workspace', workspaceId).categories;
    assert.equal(after.id, category.id);
    assert.equal(after.name, 'After');
    assert.equal(existsSync(path.join(root, 'Before')), false);
    assert.equal(readFileSync(path.join(root, 'After', 'local.txt'), 'utf8'), 'same file');
  } finally {
    rmSync(scratch, { recursive: true, force: true });
  }
});
