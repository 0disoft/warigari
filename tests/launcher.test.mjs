import assert from 'node:assert/strict';
import { test } from 'node:test';
import { mkdtempSync, writeFileSync, mkdirSync, rmSync, cpSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { spawnSync } from 'node:child_process';
import { resolveBinary } from '../packages/launcher/lib/launcher.mjs';
import { holdLease } from '../packages/launcher/lib/upgrade.mjs';
import { readJSON, root, validateContract } from '../scripts/contract-validator.mjs';

test('launcher selects only the exact supported package/version, with actionable failures', () => {
  const directory = mkdtempSync(path.join(tmpdir(), 'warigari-launcher-test-'));
  try {
    const manifest = readJSON('packages/launcher/package.json');
    assert.equal(manifest.version, readJSON('package.json').version);
    for (const target of readJSON('packages/targets.json')) {
      const name = `@warigari/cli-${target.os}-${target.cpu}`;
      assert.equal(manifest.optionalDependencies[name], manifest.version);
      const metadata = path.join(directory, 'package.json');
      const binary = path.join(
        directory,
        'bin',
        target.os === 'win32' ? 'warigari.exe' : 'warigari'
      );
      mkdirSync(path.dirname(binary), { recursive: true });
      writeFileSync(binary, 'fixture');
      writeFileSync(
        metadata,
        JSON.stringify({ name, version: manifest.version, os: [target.os], cpu: [target.cpu] })
      );
      assert.equal(
        resolveBinary({ os: target.os, cpu: target.cpu, resolve: () => metadata }),
        binary
      );
      writeFileSync(
        metadata,
        JSON.stringify({ name, version: '999.0.0', os: [target.os], cpu: [target.cpu] })
      );
      assert.throws(
        () => resolveBinary({ os: target.os, cpu: target.cpu, resolve: () => metadata }),
        { code: 'INSTALLATION_AMBIGUOUS' }
      );
    }
    assert.throws(() => resolveBinary({ os: 'unsupported', cpu: 'x64' }), {
      code: 'PLATFORM_UNSUPPORTED'
    });
    assert.throws(
      () =>
        resolveBinary({
          resolve: () => {
            throw new Error('missing');
          }
        }),
      { code: 'DEPENDENCY_MISSING' }
    );
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

test('a missing platform package still produces one valid JSON result', () => {
  const launcher = path.join(root, 'packages/launcher/bin/warigari.mjs');
  for (const flags of [['--json'], ['-j'], ['-j=true'], ['-j=invalid'], ['-j=false', '--json']]) {
    const result = spawnSync(process.execPath, [launcher, 'version', ...flags], { encoding: 'utf8' });
    assert.equal(result.status, 5, String(flags));
    assert.deepEqual(validateContract('result', JSON.parse(result.stdout)), []);
    assert.equal(result.stderr, '', String(flags));
  }
  for (const flags of [['-j=false'], ['--json', '-j=0'], ['--', '-j']]) {
    const result = spawnSync(process.execPath, [launcher, 'version', ...flags], { encoding: 'utf8' });
    assert.equal(result.status, 5, String(flags));
    assert.equal(result.stdout, '', String(flags));
    assert.match(result.stderr, /platform package is missing/);
  }
});

test('a present but unstartable platform binary produces a structured error', () => {
  const directory = mkdtempSync(path.join(tmpdir(), 'warigari-launch-error-'));
  try {
    cpSync(path.join(root, 'packages/launcher'), path.join(directory, 'launcher'), {
      recursive: true
    });
    const platformDirectory = path.join(
      directory,
      'launcher/node_modules/@warigari',
      `cli-${process.platform}-${process.arch}`
    );
    mkdirSync(path.join(platformDirectory, 'bin'), { recursive: true });
    writeFileSync(
      path.join(platformDirectory, 'package.json'),
      JSON.stringify({
        name: `@warigari/cli-${process.platform}-${process.arch}`,
        version: readJSON('package.json').version,
        os: [process.platform],
        cpu: [process.arch]
      })
    );
    writeFileSync(
      path.join(
        platformDirectory,
        'bin',
        process.platform === 'win32' ? 'warigari.exe' : 'warigari'
      ),
      'not an executable',
      { mode: 0o600 }
    );
    const result = spawnSync(
      process.execPath,
      [path.join(directory, 'launcher/bin/warigari.mjs'), 'version', '--json'],
      { encoding: 'utf8' }
    );
    assert.equal(result.status, 5);
    assert.deepEqual(validateContract('result', JSON.parse(result.stdout)), []);
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

test('an upgrade lease helper with no readiness reply times out and is stopped', { timeout: 10_000 }, async () => {
  const lease = holdLease(
    [process.execPath, '-e', 'setInterval(() => {}, 1000)', '--'],
    process.env,
    { startupMs: 100, shutdownMs: 200 }
  );
  try {
    await assert.rejects(lease.ready, { code: 'IO_FAILED', message: /did not respond in time/ });
  } finally {
    assert.equal(await lease.close(), true);
  }
});

test('an acknowledged upgrade lease helper is stopped if it ignores EOF', { timeout: 10_000 }, async () => {
  const reply = JSON.stringify({ ok: true, status: 'accepted', data: { backupId: null } });
  const lease = holdLease(
    [process.execPath, '-e', `console.log(${JSON.stringify(reply)}); setInterval(() => {}, 1000)`, '--'],
    process.env,
    { startupMs: 3_000, shutdownMs: 200 }
  );
  try {
    assert.deepEqual(await lease.ready, { backupId: null });
  } finally {
    assert.equal(await lease.close(), true);
  }
});
