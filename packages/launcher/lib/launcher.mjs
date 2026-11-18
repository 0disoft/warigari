import { readFileSync, statSync, realpathSync } from 'node:fs';
import { createRequire } from 'node:module';
import { spawn } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { isUpgrade, jsonRequested, upgrade } from './upgrade.mjs';

const require = createRequire(import.meta.url);
const manifest = JSON.parse(readFileSync(new URL('../package.json', import.meta.url), 'utf8'));

export function resolveBinary({
  os = process.platform,
  cpu = process.arch,
  resolve = require.resolve
} = {}) {
  const name = `@warigari/cli-${os}-${cpu}`;
  if (!Object.hasOwn(manifest.optionalDependencies, name))
    throw Object.assign(new Error('This OS/CPU is not a supported Warigari target.'), {
      code: 'PLATFORM_UNSUPPORTED'
    });
  let metadata;
  try {
    metadata = resolve(`${name}/package.json`);
  } catch {
    throw Object.assign(
      new Error(
        'The matching platform package is missing. Reinstall Warigari with optional dependencies enabled.'
      ),
      { code: 'DEPENDENCY_MISSING' }
    );
  }
  const platform = JSON.parse(readFileSync(metadata, 'utf8'));
  if (
    platform.version !== manifest.version ||
    platform.name !== name ||
    !platform.os?.includes(os) ||
    !platform.cpu?.includes(cpu)
  ) {
    throw Object.assign(
      new Error(
        'Launcher and platform package versions or targets differ. Reinstall the same version.'
      ),
      { code: 'INSTALLATION_AMBIGUOUS' }
    );
  }
  const binary = path.join(
    path.dirname(metadata),
    'bin',
    os === 'win32' ? 'warigari.exe' : 'warigari'
  );
  try {
    if (!statSync(binary).isFile()) throw new Error('not a file');
  } catch {
    throw Object.assign(new Error('The platform executable is missing. Reinstall Warigari.'), {
      code: 'DEPENDENCY_MISSING'
    });
  }
  return binary;
}

function report(error, args) {
  if (jsonRequested(args)) {
    console.log(
      JSON.stringify({
        apiVersion: 1,
        requestId: `req_${randomUUID()}`,
        ok: false,
        status: 'failed',
        data: {},
        errors: [{ code: error.code ?? 'DEPENDENCY_MISSING', message: error.message }]
      })
    );
  } else console.error(error.message);
  process.exitCode = 5;
}

export function run(args) {
  let binary;
  try {
    binary = resolveBinary();
  } catch (error) {
    report(error, args);
    return;
  }
  const launcher = realpathSync(fileURLToPath(new URL('..', import.meta.url)));
  const env = { ...process.env, WARIGARI_PACKAGE_LAUNCH: launcher };
  if (isUpgrade(args)) {
    void upgrade(binary, args, launcher, env).catch(() => {
      process.exitCode = 5;
    });
    return;
  }
  const startupFailure = () => report(
    {
      code: 'DEPENDENCY_MISSING',
      message: 'The Warigari executable could not be started. Reinstall the matching platform package.'
    },
    args
  );
  let child;
  try {
    child = spawn(binary, args, { stdio: 'inherit', shell: false, env });
  } catch {
    startupFailure();
    return;
  }
  const forward = (signal) => {
    if (child.exitCode === null && child.signalCode === null) child.kill(signal);
  };
  const onInt = () => forward('SIGINT');
  const onTerm = () => forward('SIGTERM');
  process.on('SIGINT', onInt);
  process.on('SIGTERM', onTerm);
  child.once('error', () => {
    process.removeListener('SIGINT', onInt);
    process.removeListener('SIGTERM', onTerm);
    startupFailure();
  });
  child.once('exit', (code, signal) => {
    process.removeListener('SIGINT', onInt);
    process.removeListener('SIGTERM', onTerm);
    process.exitCode = code ?? (signal === 'SIGINT' || signal === 'SIGTERM' ? 130 : 1);
  });
}
