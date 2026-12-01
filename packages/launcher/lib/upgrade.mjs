import { spawn, execFile } from 'node:child_process';
import { promisify } from 'node:util';
import { randomUUID } from 'node:crypto';
import { copyFileSync, existsSync, mkdtempSync, readFileSync, realpathSync, rmSync, statSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import readline from 'node:readline';

const exec = promisify(execFile);
const publicRegistry = 'https://registry.npmjs.org';
const fail = (code, message) => Object.assign(new Error(message), { code });
const parse = (file) => JSON.parse(readFileSync(file, 'utf8'));
function ordinaryPath(file) {
  if (process.platform !== 'win32') return file;
  // Package managers can return the extended-length spelling of the same
  // drive or UNC path that Node used to start the launcher.
  const prefix = '\\\\?\\';
  if (!file.startsWith(prefix)) return file;
  const target = file.slice(prefix.length);
  if (target.slice(0, 4).toUpperCase() === 'UNC\\') return '\\\\' + target.slice(4);
  return /^[A-Za-z]:\\/.test(target) ? target : file;
}

function samePath(a, b) {
  try {
    if (process.platform !== 'win32') return realpathSync(a) === realpathSync(b);
    const left = statSync(a, { bigint: true });
    const right = statSync(b, { bigint: true });
    // Windows junctions can leave several different canonical path spellings.
    // A nonzero file index on the same volume identifies the installed entry.
    if (left.ino !== 0n && right.ino !== 0n) {
      return left.ino === right.ino && left.dev === right.dev;
    }
    return ordinaryPath(realpathSync(a)).toLowerCase() === ordinaryPath(realpathSync(b)).toLowerCase();
  } catch {
    return false;
  }
}
const ambiguous = () =>
  fail(
    'INSTALLATION_AMBIGUOUS',
    'The launcher could not identify one matching global installation. Use the manager and location that originally installed this copy.'
  );

function tool(name) {
  if (process.platform !== 'win32') return [name];
  if (name === 'npm')
    return [
      process.execPath,
      path.join(path.dirname(process.execPath), 'node_modules/npm/bin/npm-cli.js')
    ];
  for (const dir of (process.env.PATH ?? '').split(path.delimiter).filter(path.isAbsolute)) {
    const native = path.join(dir, name + '.exe');
    if (existsSync(native)) return [native];
    if (name === 'pnpm') {
      for (const script of [
        path.join(dir, 'pnpm.cjs'),
        path.join(dir, 'node_modules/pnpm/bin/pnpm.cjs')
      ]) {
        if (existsSync(script)) return [process.execPath, script];
      }
    }
  }
  throw ambiguous();
}

async function runTool([file, ...prefix], args, cwd, env, timeout = 12_000) {
  return (
    await exec(file, [...prefix, ...args], {
      cwd,
      env,
      timeout,
      maxBuffer: 1024 * 1024,
      windowsHide: true,
      encoding: 'utf8'
    })
  ).stdout.trim();
}

async function pnpmLocation(command, cwd, env) {
  const entries = JSON.parse(
    await runTool(command, ['list', '--global', '--json', '--depth=0'], cwd, env)
  );
  const matches = entries.map((row) => row.dependencies?.warigari?.path).filter(Boolean);
  return matches.length === 1 && path.isAbsolute(matches[0]) ? ordinaryPath(matches[0]) : null;
}

async function requirePowerShellForWindowsPnpm(cwd, env) {
  if (process.platform !== 'win32') return;
  const systemRoot = process.env.SystemRoot;
  const instruction = 'Run wrgr upgrade --yes from PowerShell using the pnpm PowerShell shim, or update with pnpm manually.';
  let parent;
  try {
    if (!systemRoot || !path.isAbsolute(systemRoot)) throw new Error('Windows system directory is unavailable');
    parent = await runTool(
      [path.join(systemRoot, 'System32', 'tasklist.exe')],
      ['/FI', `PID eq ${process.ppid}`, '/FO', 'CSV', '/NH'],
      cwd,
      env
    );
  } catch {
    throw fail('USER_SELECTION_REQUIRED', instruction);
  }
  // pnpm can replace a live .cmd file. cmd.exe then resumes reading at an
  // offset in the new file and can return a false failure or execute a fragment.
  if (!parent.startsWith('"') || /^"cmd\.exe",/i.test(parent)) {
    throw fail('USER_SELECTION_REQUIRED', instruction);
  }
}

function bunShimMatches(bin, launcher, alias) {
  const executable = path.join(bin, alias + (process.platform === 'win32' ? '.exe' : ''));
  const entry = path.join(launcher, 'bin/warigari.mjs');
  if (samePath(executable, entry)) return true;
  if (process.platform !== 'win32' || !existsSync(executable)) return false;
  // Bun's Windows shim stores its UTF-16 target first, relative to the bin
  // directory's parent unless the target is an absolute path.
  const sidecar = readFileSync(path.join(bin, alias + '.bunx'), 'utf16le');
  const end = sidecar.indexOf('"\0');
  return end > 0 && samePath(path.resolve(bin, '..', sidecar.slice(0, end)), entry);
}

async function installation(launcher, cwd, env) {
  const candidates = [];
  // npm global package roots have a fixed shape on each host. Query the inferred
  // explicit prefix before accepting it, which also supports custom prefixes.
  const modules = path.dirname(launcher);
  const windows = process.platform === 'win32';
  const prefix = windows ? path.dirname(modules) : path.dirname(path.dirname(modules));
  const npmModules = windows
    ? path.join(prefix, 'node_modules')
    : path.join(prefix, 'lib', 'node_modules');
  const npmShim = windows
    ? path.join(prefix, 'warigari.cmd')
    : path.join(prefix, 'bin', 'warigari');
  const npmMatch = windows
    ? existsSync(npmShim) &&
      readFileSync(npmShim, 'utf8').includes('node_modules\\warigari\\bin\\warigari.mjs')
    : samePath(npmShim, path.join(launcher, 'bin/warigari.mjs'));
  if (npmMatch && samePath(npmModules, modules)) {
    try {
      const command = tool('npm');
      const actual = await runTool(command, ['root', '--global', '--prefix', prefix], cwd, env);
      if (path.isAbsolute(actual) && samePath(path.join(actual, 'warigari'), launcher)) {
        candidates.push({
          name: 'npm',
          command,
          env,
          flags: [
            'install',
            '--global',
            '--prefix',
            prefix,
            '--include=optional',
            '--no-audit',
            '--no-fund'
          ],
          locate: async () => launcher
        });
      }
    } catch {
      /* This manager could not identify the launcher. */
    }
  }

  try {
    const command = tool('pnpm');
    const actual = await pnpmLocation(command, cwd, env);
    if (actual && samePath(actual, launcher)) {
      candidates.push({
        name: 'pnpm',
        command,
        env,
        flags: ['add', '--global'],
        locate: () => pnpmLocation(command, cwd, env)
      });
    }
  } catch {
    /* This manager could not identify the launcher. */
  }

  const globalDir = path.dirname(modules);
  try {
    const declared = parse(path.join(globalDir, 'package.json')).dependencies?.warigari;
    if (
      typeof declared === 'string' &&
      (existsSync(path.join(globalDir, 'bun.lock')) ||
        existsSync(path.join(globalDir, 'bun.lockb')))
    ) {
      const command = tool('bun');
      const bin = await runTool(command, ['pm', 'bin', '--global'], cwd, env);
      const declaredDir = env.BUN_INSTALL_GLOBAL_DIR;
      if (
        path.isAbsolute(bin) &&
        (!declaredDir || samePath(declaredDir, globalDir)) &&
        path.basename(modules) === 'node_modules' &&
        ['warigari', 'wrgr'].every((alias) => bunShimMatches(bin, launcher, alias))
      )
        candidates.push({
          name: 'bun',
          command,
          flags: ['add', '--global', '--no-env-file'],
          env: { ...env, BUN_INSTALL_GLOBAL_DIR: globalDir, BUN_INSTALL_BIN: bin },
          locate: async () => launcher
        });
    }
  } catch {
    /* This manager could not identify the launcher. */
  }
  if (candidates.length !== 1) throw ambiguous();
  return candidates[0];
}

export function holdLease([file, ...prefix], env, { startupMs = 15_000, shutdownMs = 2_000 } = {}) {
  const child = spawn(file, [...prefix, '__upgrade-lease', '--json', '--non-interactive'], {
    env,
    stdio: ['pipe', 'pipe', 'ignore'],
    windowsHide: true
  });
  child.stdin.on('error', () => {});
  child.on('error', () => {});
  const exited = new Promise((resolve) => {
    child.once('close', () => resolve(true));
  });
  const reader = readline.createInterface({ input: child.stdout });
  let startupTimer;
  const ready = new Promise((resolve, reject) => {
    startupTimer = setTimeout(
      () => reject(fail('IO_FAILED', 'The upgrade lease helper did not respond in time. Installation was not started.')),
      startupMs
    );
    reader.once('line', (line) => {
      try {
        const result = JSON.parse(line);
        if (result.ok && result.status === 'accepted') resolve(result.data);
        else {
          const error = fail(result.errors[0].code, result.errors[0].message);
          error.data = result.data;
          reject(error);
        }
      } catch (error) {
        reject(error.code ? error : fail('IO_FAILED', 'The upgrade lease response was invalid.'));
      }
    });
    void exited.then(() => reject(fail('IO_FAILED', 'The upgrade lease could not be started.')));
  }).finally(() => {
    clearTimeout(startupTimer);
    reader.close();
    child.stdout.resume();
  });
  async function waitForExit() {
    let timer;
    try {
      const deadline = new Promise((resolve) => {
        timer = setTimeout(() => resolve(false), shutdownMs);
      });
      return await Promise.race([exited, deadline]);
    } finally {
      clearTimeout(timer);
    }
  }
  return {
    ready,
    async close() {
      child.stdin.end();
      if (await waitForExit()) return true;
      child.kill('SIGKILL');
      if (await waitForExit()) return true;
      child.stdin.destroy();
      child.stdout.destroy();
      child.unref();
      return false;
    }
  };
}

export function jsonRequested(args) {
  let value = false;
  for (const arg of args) {
    if (arg === '--') break;
    const equal = arg.indexOf('=');
    const flag = equal < 0 ? arg : arg.slice(0, equal);
    if (flag !== '--json' && flag !== '-j') continue;
    // Match Go's Boolean flag syntax, including JSON errors for invalid values.
    value = equal < 0 || !['0', 'f', 'F', 'false', 'False', 'FALSE'].includes(arg.slice(equal + 1));
  }
  return value;
}

export function isUpgrade(args) {
  for (let i = 0; i < args.length; i++) {
    const arg = args[i];
    if (arg === '--') return false;
    if (arg === '--request-id' || arg === '--workspace') {
      i++;
      continue;
    }
    if (!arg.startsWith('-'))
      return arg === 'upgrade' && !args.includes('--help') && !args.includes('-h');
  }
  return false;
}

export async function upgrade(binary, args, launcher, env) {
  let requestId = `req_${randomUUID()}`;
  let temporary, lease;
  const signals = ['SIGINT', 'SIGTERM'];
  // Keep the lease until the manager has finished even when the parent receives
  // a terminal signal. The manager itself belongs to the same process group.
  const hold = () => {};
  for (const signal of signals) process.on(signal, hold);
  const emit = (value, code) => {
    if (jsonRequested(args)) console.log(JSON.stringify(value));
    else if (value.ok) console.log(JSON.stringify(value.data, null, 2));
    else for (const error of value.errors) console.error(`${error.code}: ${error.message}`);
    process.exitCode = code;
  };
  try {
    const separator = args.indexOf('--');
    const nativeArgs =
      separator < 0
        ? [...args, '--json=true']
        : [...args.slice(0, separator), '--json=true', ...args.slice(separator)];
    // The native CLI owns parsing, confirmation, release validation and request IDs.
    const output = await exec(binary, nativeArgs, {
      env,
      timeout: 15_000,
      maxBuffer: 1024 * 1024,
      encoding: 'utf8'
    }).catch((error) => {
      if (typeof error.code === 'number' && error.stdout) return error;
      throw fail('IO_FAILED', 'The native update check did not return a result.');
    });
    const result = JSON.parse(output.stdout);
    requestId = result.requestId;
    if (!result.ok || result.status !== 'planned' || result.data.state !== 'available') {
      if (result.status === 'planned') result.status = 'succeeded';
      emit(result, typeof output.code === 'number' ? output.code : 0);
      return;
    }

    temporary = mkdtempSync(path.join(os.tmpdir(), 'warigari-upgrade-'));
    const selected = await installation(launcher, temporary, env);
    if (selected.name === 'pnpm') await requirePowerShellForWindowsPnpm(temporary, env);
    const helper = path.join(temporary, path.basename(binary));
    copyFileSync(binary, helper);
    lease = holdLease([helper], env);
    const { backupId } = await lease.ready;
    const verified = await runTool([helper], ['upgrade', '--check', '--json'], temporary, env);
    if (
      JSON.parse(verified).data.latestVersion !== result.data.latestVersion ||
      JSON.parse(verified).data.state !== 'available'
    ) {
      throw fail(
        'PLAN_STALE',
        'The target release changed while preparing the upgrade. Review it again.'
      );
    }
    const current = await selected.locate();
    if (
      !current ||
      !samePath(current, launcher) ||
      parse(path.join(current, 'package.json')).version !== result.data.installedVersion
    ) {
      throw fail('INSTALLATION_AMBIGUOUS', 'The original installation changed before execution.');
    }
    try {
      await runTool(
        selected.command,
        [
          ...selected.flags,
          '--ignore-scripts',
          '--registry',
          env.WARIGARI_UPDATE_REGISTRY || publicRegistry,
          `warigari@${result.data.latestVersion}`
        ],
        temporary,
        selected.env,
        180_000
      );
      const next = await selected.locate();
      if (!next || parse(path.join(next, 'package.json')).version !== result.data.latestVersion)
        throw new Error('version mismatch');
      const response = JSON.parse(
        await runTool(
          [process.execPath],
          [path.join(next, 'bin', 'warigari.mjs'), '__verify-release', '--json'],
          temporary,
          env
        )
      );
      if (
        !response.ok ||
        response.data.version !== result.data.latestVersion ||
        response.data.schemaVersion !== 1 ||
        response.data.apiVersion !== 1
      )
        throw new Error('runtime mismatch');
    } catch {
      throw fail(
        'IO_FAILED',
        'The package manager did not produce a verified installation. Inspect this installation with its original package manager before retrying.'
      );
    }
    emit(
      {
        ...result,
        status: 'succeeded',
        data: {
          ...result.data,
          state: 'upgraded',
          installedVersion: result.data.latestVersion,
          previousVersion: result.data.installedVersion,
          manager: selected.name,
          backupId
        }
      },
      0
    );
  } catch (error) {
    const known = [
      'STATE_LOCKED',
      'PLAN_STALE',
      'USER_SELECTION_REQUIRED',
      'INVALID_ARGUMENT',
      'SCHEMA_INVALID',
      'SCHEMA_UNSUPPORTED',
      'CANCELLED',
      'INSTALLATION_AMBIGUOUS',
      'IO_FAILED',
      'UNKNOWN_FIELD',
      'NETWORK_FAILED',
      'DEPENDENCY_MISSING'
    ];
    const code = known.includes(error.code) ? error.code : 'IO_FAILED';
    const mapping = {
      STATE_LOCKED: 3,
      PLAN_STALE: 3,
      USER_SELECTION_REQUIRED: 3,
      INVALID_ARGUMENT: 2,
      SCHEMA_INVALID: 2,
      SCHEMA_UNSUPPORTED: 2,
      UNKNOWN_FIELD: 2,
      CANCELLED: 130
    };
    emit(
      {
        apiVersion: 1,
        requestId,
        ok: false,
        status: code === 'CANCELLED' ? 'cancelled' : 'failed',
        data: error.data ?? {},
        errors: [
          {
            code,
            message: known.includes(error.code)
              ? error.message
              : 'The upgrade could not be verified.'
          }
        ]
      },
      mapping[code] ?? 5
    );
  } finally {
    const stopped = !lease || await lease.close();
    if (!stopped) {
      console.error('The upgrade lease helper has not exited. Its temporary files were preserved.');
    }
    if (temporary && stopped)
      rmSync(temporary, { recursive: true, force: true, maxRetries: 4, retryDelay: 100 });
    for (const signal of signals) process.removeListener(signal, hold);
  }
}
