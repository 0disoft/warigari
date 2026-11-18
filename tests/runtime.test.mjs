import assert from 'node:assert/strict';
import { test } from 'node:test';
import { spawnSync } from 'node:child_process';
import { existsSync, statSync } from 'node:fs';
import { binary, startRuntime } from './support/runtime.mjs';
import { validateContract, readJSON } from '../scripts/contract-validator.mjs';

function cli(args) {
  const process = spawnSync(binary, args, { encoding: 'utf8' });
  if (process.error) throw new Error('Build the binary first with bun run build.');
  const value = JSON.parse(process.stdout);
  assert.deepEqual(validateContract('result', value), []);
  return { code: process.status, value };
}

test('native version, diagnostics, schema, and argument failures obey the JSON contract', () => {
  const version = cli(['version', '--json']);
  assert.equal(version.code, 0);
  assert.equal(version.value.data.version, readJSON('package.json').version);
  assert.deepEqual(validateContract('version', version.value.data), []);
  assert.equal(cli(['--help', '--json']).value.data.phase, version.value.data.phase);
  const doctor = cli(['doctor', '--json']);
  assert.equal(doctor.code, 0);
  assert.equal(doctor.value.data.writesPerformed, false);
  assert.equal(doctor.value.data.authenticationInspected, false);
  assert.deepEqual(validateContract('doctor', doctor.value.data), []);
  assert.ok(cli(['schema', '--json']).value.data.schemas['urn:warigari:schema:catalog:1']);
  assert.equal(cli(['version', '--unknown', '--json']).code, 2);
  assert.equal(cli(['upgrade', '--json']).code, 3);
  assert.equal(cli(['ui', '--host', '0.0.0.0', '--json']).code, 2);
});

test('the foreground UI uses one secret-free readiness envelope and the same service version', async () => {
  const runtime = await startRuntime();
  const { url, launchFile } = runtime.result.data;
  try {
    assert.deepEqual(validateContract('result', runtime.result), []);
    assert.deepEqual(validateContract('ui-ready', runtime.result.data), []);
    assert.equal(runtime.result.status, 'accepted');
    assert.ok(url.startsWith('http://127.0.0.1:'));
    assert.equal(runtime.stdout().includes('bootstrap='), false);
    if (process.platform !== 'win32') assert.equal(statSync(launchFile).mode & 0o777, 0o600);
    assert.equal((await fetch(`${url}/api/v1/version`)).status, 401);
    const token = new URLSearchParams(new URL(runtime.launchURL).hash.slice(1)).get('bootstrap');
    const response = await fetch(`${url}/api/v1/session/bootstrap`, {
      method: 'POST',
      headers: { Origin: url, 'Content-Type': 'application/json' },
      body: JSON.stringify({ token })
    });
    assert.equal(response.status, 200);
    const cookie = response.headers.get('set-cookie').split(';')[0];
    const version = await (
      await fetch(`${url}/api/v1/version`, { headers: { Cookie: cookie } })
    ).json();
    assert.deepEqual(version.data, cli(['version', '--json']).value.data);
  } finally {
    const outcome = await runtime.stop();
    if (process.platform !== 'win32') {
      assert.equal(outcome.code, 130);
      assert.equal(existsSync(launchFile), false);
    }
  }
});
