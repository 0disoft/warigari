import { createServer } from 'node:http';
import { mkdtempSync, mkdirSync, readFileSync, writeFileSync, existsSync, rmSync, statSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { spawn } from 'node:child_process';
import { createHash } from 'node:crypto';
import { upgradeFixture } from './upgrade-fixture.mjs';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { runCommand } from './commands.mjs';

const root = fileURLToPath(new URL('../', import.meta.url));
const artifactDir = path.join(root, 'dist/tarballs');
const index = JSON.parse(readFileSync(path.join(artifactDir, 'index.json'), 'utf8'));
const temporary = mkdtempSync(path.join(tmpdir(), 'warigari-package-smoke-'));
const report = {
  version: index.version,
  platform: process.platform,
  architecture: process.arch,
  managers: []
};
let registry;
let latest = index.version;
let incompatible = false;
const fixtureVersion = '99.0.0-test.1';
let next;
const entries = () => [
  ...index.packages.map((entry) => ({ ...entry, directory: artifactDir, version: index.version })),
  ...(next
    ? next.packages.map((entry) => ({ ...entry, directory: next.directory, version: next.version }))
    : [])
];
function registryRecord(item) {
  const { file, integrity, directory, ...metadata } = item;
  if (incompatible && metadata.name === 'warigari' && metadata.version === fixtureVersion) {
    metadata.warigariSchemaVersion = 999;
  }
  return { ...metadata, dist: { tarball: `${registry}/tarballs/${file}`, integrity } };
}
const server = createServer((request, response) => {
  const pathname = decodeURIComponent(new URL(request.url, 'http://localhost').pathname);
  const json = (value, status = 200) => {
    response.writeHead(status, { 'Content-Type': 'application/json' });
    response.end(JSON.stringify(value));
  };
  if (pathname === '/-/package/warigari/dist-tags') return json({ latest });
  if (pathname.startsWith('/tarballs/')) {
    const item = entries().find((entry) => pathname === '/tarballs/' + entry.file);
    if (item) {
      response.setHeader('Content-Type', 'application/octet-stream');
      response.end(readFileSync(path.join(item.directory, item.file)));
      return;
    }
    return json({}, 404);
  }
  const all = entries();
  const exact = all.find((entry) => pathname === '/' + entry.name + '/' + entry.version);
  if (exact) return json(registryRecord(exact));
  const versions = all.filter((entry) => pathname === '/' + entry.name);
  if (!versions.length) return json({}, 404);
  return json({
    name: versions[0].name,
    'dist-tags': {
      latest: versions.some((entry) => entry.version === latest) ? latest : index.version
    },
    versions: Object.fromEntries(versions.map((item) => [item.version, registryRecord(item)]))
  });
});
await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
registry = 'http://127.0.0.1:' + server.address().port;

function aliasCommand(directory, alias, args, powerShell) {
  let executable = path.join(directory, alias);
  if (process.platform !== 'win32') return [executable, args];
  if (powerShell) {
    return [
      path.join(process.env.SystemRoot, 'System32/WindowsPowerShell/v1.0/powershell.exe'),
      ['-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'RemoteSigned', '-File', executable + '.ps1', ...args]
    ];
  }
  if (existsSync(executable + '.exe')) return [executable + '.exe', args];
  executable += '.cmd';
  // These arguments and paths are supplied only by this isolated smoke fixture.
  const parts = [executable, ...args];
  if (parts.some((part) => /["%!^&|<>\r\n]/.test(part)))
    throw new Error('Unsafe fixture shim argument.');
  const quoted = parts.map((part) => '"' + part + '"').join(' ');
  return [process.env.ComSpec, ['/d', '/s', '/c', '"' + quoted + '"'], true];
}

async function invoke(directory, alias, flags, env, input, powerShell = false) {
  const [executable, args, windowsVerbatimArguments = false] = aliasCommand(directory, alias, flags, powerShell);
  return new Promise((resolve, reject) => {
    const child = spawn(executable, args, {
      cwd: temporary,
      env,
      shell: false,
      windowsVerbatimArguments,
      stdio: [input ? 'pipe' : 'ignore', 'pipe', 'pipe']
    });
    if (input) child.stdin.end(input);
    const timeout = setTimeout(() => child.kill(), 210000);
    let stdout = '',
      stderr = '';
    child.stdout.on('data', (chunk) => (stdout += chunk));
    child.stderr.on('data', (chunk) => (stderr += chunk));
    child.once('error', (error) => {
      clearTimeout(timeout);
      reject(error);
    });
    child.once('close', (code) => {
      clearTimeout(timeout);
      try {
        resolve({ code, data: JSON.parse(stdout), stderr });
      } catch {
        reject(new Error(
          `${alias} ${flags[0]} did not return one JSON envelope (exit ${code}).\n${stderr.trim()}`
        ));
      }
    });
  });
}

async function aliasVersion(directory, alias, version, structured = false) {
  const requestId = 'req_' + randomUUID();
  const args = structured
    ? ['request', '--file', '-', '--json', '--non-interactive']
    : ['version', '--json'];
  const body = structured
    ? JSON.stringify({
        apiVersion: 1,
        requestId,
        command: 'version',
        mode: 'execute',
        arguments: {}
      })
    : undefined;
  const { code, data, stderr } = await invoke(
    directory,
    alias,
    args,
    { ...process.env, PATH: path.dirname(process.execPath) },
    body
  );
  assert.equal(stderr, '');
  assert.equal(code, 0);
  assert.equal(data.ok, true);
  assert.equal(data.data.version, version);
  assert.equal(data.data.platform, process.platform === 'win32' ? 'windows' : process.platform);
  assert.equal(data.data.architecture, process.arch === 'x64' ? 'amd64' : process.arch);
  if (structured) assert.equal(data.requestId, requestId);
  return data.data.version;
}

async function verifyInstallation(manager, launcher) {
  console.log(`${manager}: verifying install and upgrade on ${process.platform}-${process.arch}.`);
  latest = index.version;
  const directory = path.join(temporary, manager);
  const prefix = path.join(directory, 'prefix');
  const bin =
    process.platform === 'win32' && manager === 'npm' ? prefix : path.join(prefix, 'bin');
  mkdirSync(bin, { recursive: true });
  const config = path.join(directory, 'empty.npmrc');
  const globalConfig = path.join(directory, 'global.npmrc');
  writeFileSync(config, '');
  writeFileSync(globalConfig, '');
  const env = {
    ...process.env,
    NPM_CONFIG_USERCONFIG: config,
    NPM_CONFIG_GLOBALCONFIG: globalConfig,
    NPM_CONFIG_CACHE: path.join(directory, 'cache'),
    PATH: `${bin}${path.delimiter}${process.env.PATH}`,
    PNPM_HOME: bin,
    WARIGARI_UPDATE_REGISTRY: registry,
    WARIGARI_DATA_DIR: path.join(directory, 'data')
  };
  if (manager === 'npm') {
    await runCommand(
      'npm',
      [
        'install',
        '--global',
        '--prefix',
        prefix,
        '--registry',
        registry,
        '--ignore-scripts',
        '--no-audit',
        '--no-fund',
        launcher
      ],
      { cwd: directory, env }
    );
  } else if (manager === 'pnpm') {
    env.PNPM_CONFIG_GLOBAL_DIR = path.join(directory, 'global');
    env.PNPM_CONFIG_GLOBAL_BIN_DIR = bin;
    env.PNPM_CONFIG_STORE_DIR = path.join(directory, 'store');
    env.PNPM_CONFIG_STATE_DIR = path.join(directory, 'state');
    await runCommand(
      'pnpm',
      ['add', '--global', '--registry', registry, '--ignore-scripts', launcher],
      { cwd: directory, env }
    );
  } else {
    env.BUN_INSTALL_GLOBAL_DIR = path.join(directory, 'global');
    env.BUN_INSTALL_BIN = bin;
    env.BUN_INSTALL_CACHE_DIR = path.join(directory, 'cache');
    const bunfig = path.join(directory, 'bunfig.toml');
    writeFileSync(
      bunfig,
      `[install]\nglobalDir = ${JSON.stringify(path.join(directory, 'global'))}\nglobalBinDir = ${JSON.stringify(bin)}\n`
    );
    await runCommand(
      'bun',
      [
        'add',
        '--global',
        `--config=${bunfig}`,
        '--registry',
        registry,
        '--ignore-scripts',
        '--no-env-file',
        launcher
      ],
      { cwd: directory, env: { ...env, BUN_INSTALL: prefix } }
    );
  }
  if (process.platform === 'win32' && manager === 'pnpm') {
    const listed = await runCommand(
      'pnpm', ['list', 'warigari', '--global', '--json', '--depth=0'], { cwd: temporary, env }
    );
    const installed = JSON.parse(listed.stdout)[0]?.dependencies?.warigari?.path;
    console.log('pnpm global listing path:', installed, installed && existsSync(installed));
    if (existsSync(path.join(bin, 'wrgr.cmd'))) {
      const targets = readFileSync(path.join(bin, 'wrgr.cmd'), 'utf8').split(/\r?\n/)
        .filter((line) => line.includes('warigari.mjs'));
      console.log('pnpm alias targets:', targets);
      const target = targets[0]?.match(/"%~dp0\\([^"]+warigari\.mjs)"/)?.[1];
      if (installed && target) {
        const shimPackage = path.resolve(bin, path.dirname(target), '..');
        const identity = (file) => {
          const info = statSync(file, { bigint: true });
          return [String(info.dev), String(info.ino)];
        };
        console.log('pnpm directory identities:', identity(installed), identity(shimPackage));
      }
    }
  }
  const aliases = {},
    structuredRequests = {};
  for (const alias of ['wrgr', 'warigari']) {
    aliases[alias] = await aliasVersion(bin, alias, index.version);
    structuredRequests[alias] = await aliasVersion(bin, alias, index.version, true);
  }
  const project = path.join(directory, 'projects');
  mkdirSync(project);
  writeFileSync(path.join(project, 'local.txt'), 'local data stays on this computer');
  const run = (args) => invoke(bin, 'wrgr', [...args, '--json', '--non-interactive'], env);
  const created = await run(['workspace', 'create', '--root', project, '--yes']);
  assert.equal(created.code, 0);
  const before = readFileSync(path.join(env.WARIGARI_DATA_DIR, 'state.json'));
  const digest = createHash('sha256').update(before).digest('hex');
  const backupId = 'snapshot-' + digest + '.json';
  latest = fixtureVersion;
  assert.equal((await run(['upgrade'])).data.errors[0].code, 'USER_SELECTION_REQUIRED');
  const check = await invoke(
    bin,
    'wrgr',
    ['upgrade', '--check=1', '--json=1', '--non-interactive'],
    env
  );
  assert.equal(check.code, 0, JSON.stringify(check.data));
  assert.equal(check.data.data.state, 'available');
  assert.equal(check.data.data.latestVersion, fixtureVersion);
  assert.equal(await aliasVersion(bin, 'wrgr', index.version), index.version);
  incompatible = true;
  assert.equal((await run(['upgrade', '--yes'])).data.errors[0].code, 'SCHEMA_UNSUPPORTED');
  incompatible = false;
  if (manager === 'npm') {
    const native = path.join(
      root,
      'dist',
      'platforms',
      process.platform + '-' + process.arch,
      process.platform === 'win32' ? 'warigari.exe' : 'warigari'
    );
    const ui = spawn(native, ['ui', '--no-open', '--json', '--non-interactive'], {
      cwd: temporary,
      env,
      stdio: ['ignore', 'pipe', 'ignore']
    });
    const uiExit = new Promise((resolve) => ui.once('close', resolve));
    let launchFile;
    try {
      const ready = await new Promise((resolve, reject) => {
        const timer = setTimeout(() => reject(new Error('UI did not report readiness.')), 12000);
        ui.stdout.once('data', (chunk) => {
          clearTimeout(timer);
          try {
            resolve(JSON.parse(chunk));
          } catch (error) {
            reject(error);
          }
        });
      });
      assert.equal(ready.ok, true);
      launchFile = ready.data.launchFile;
      const blocked = await run(['upgrade', '--yes']);
      assert.equal(blocked.data.errors[0].code, 'STATE_LOCKED', JSON.stringify(blocked.data));
    } finally {
      ui.kill();
      await uiExit;
      if (process.platform === 'win32' && launchFile)
        rmSync(path.dirname(launchFile), { recursive: true, force: true });
    }
    writeFileSync(
      path.join(env.WARIGARI_DATA_DIR, 'state.json'),
      JSON.stringify({ format: 'warigari.snapshot', schemaVersion: 999 })
    );
    const unsupported = await run(['upgrade', '--yes']);
    assert.equal(unsupported.code, 2, JSON.stringify(unsupported.data));
    writeFileSync(path.join(env.WARIGARI_DATA_DIR, 'state.json'), before);
  }
  assert.equal(
    (await run(['upgrade', '--yes', '--target', '1.0.0'])).data.errors[0].code,
    'PLAN_STALE'
  );
  const upgradeArgs = ['upgrade', '--yes', '--target', fixtureVersion, '--json', '--non-interactive'];
  const powerShell = process.platform === 'win32' && manager === 'pnpm';
  if (powerShell) {
    const blocked = await invoke(bin, 'wrgr', upgradeArgs, env);
    assert.equal(blocked.code, 3, JSON.stringify(blocked.data));
    assert.equal(blocked.data.errors[0].code, 'USER_SELECTION_REQUIRED');
    assert.equal(await aliasVersion(bin, 'wrgr', index.version), index.version);
  }
  const updated = await invoke(bin, 'wrgr', upgradeArgs, env, undefined, powerShell);
  assert.equal(updated.code, 0, JSON.stringify(updated.data));
  assert.equal(updated.data.data.state, 'upgraded', JSON.stringify(updated.data));
  assert.equal(updated.data.data.manager, manager);
  assert.equal(updated.data.data.backupId, backupId);
  assert.deepEqual(readFileSync(path.join(env.WARIGARI_DATA_DIR, 'backups', backupId)), before);
  assert.deepEqual(readFileSync(path.join(env.WARIGARI_DATA_DIR, 'state.json')), before);
  assert.equal(
    readFileSync(path.join(project, 'local.txt'), 'utf8'),
    'local data stays on this computer'
  );
  const updatedAliases = {};
  for (const alias of ['wrgr', 'warigari'])
    updatedAliases[alias] = await aliasVersion(bin, alias, fixtureVersion, true);
  assert.equal((await run(['upgrade', '--check'])).data.data.state, 'current');
  assert.equal((await run(['upgrade', '--yes'])).data.data.state, 'current');
  report.managers.push({
    manager,
    aliases,
    structuredRequests,
    updatedAliases,
    backupVerified: true,
    dataPreserved: true,
    passed: true
  });
  console.log(
    manager +
      ': both aliases, structured stdin, and verified upgrade with preserved metadata passed.'
  );
}

try {
  const launcher = path.join(
    artifactDir,
    index.packages.find((entry) => entry.name === 'warigari').file
  );
  next = await upgradeFixture(root, temporary, fixtureVersion);
  const failures = [];
  for (const manager of ['npm', 'pnpm', 'bun']) {
    try {
      await verifyInstallation(manager, launcher);
    } catch (error) {
      failures.push(error);
      report.managers.push({ manager, passed: false });
      console.error(`${manager}: ${error.message}`);
    }
    writeFileSync(path.join(root, 'dist/package-smoke.json'), `${JSON.stringify(report, null, 2)}\n`);
  }
  if (failures.length) throw new AggregateError(failures, 'Package verification failed.');
} finally {
  await new Promise((resolve) => server.close(resolve));
  rmSync(temporary, { recursive: true, force: true });
}
