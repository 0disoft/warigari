import assert from 'node:assert/strict';
import { test } from 'node:test';
import { mkdtempSync, writeFileSync, mkdirSync, rmSync, cpSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { spawnSync } from 'node:child_process';
import { resolveBinary } from '../packages/launcher/lib/launcher.mjs';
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
  const result = spawnSync(
    process.execPath,
    [path.join(root, 'packages/launcher/bin/warigari.mjs'), 'version', '--json'],
    { encoding: 'utf8' }
  );
  assert.equal(result.status, 5);
  assert.deepEqual(validateContract('result', JSON.parse(result.stdout)), []);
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
