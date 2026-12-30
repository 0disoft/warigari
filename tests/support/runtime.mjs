import { spawn } from 'node:child_process';
import { readFileSync, realpathSync, rmSync, mkdtempSync, mkdirSync } from 'node:fs';
import path from 'node:path';
import { tmpdir } from 'node:os';
import { fileURLToPath } from 'node:url';

export const root = fileURLToPath(new URL('../../', import.meta.url));
// Release builds use GitHub unless launched in package mode.
export const offlineUpdates = {
  WARIGARI_PACKAGE_LAUNCH: path.join(root, 'packages/launcher'),
  WARIGARI_UPDATE_REGISTRY: 'http://127.0.0.1:1'
};

export const binary = path.join(
  root,
  `dist/platforms/${process.platform}-${process.arch}/warigari${process.platform === 'win32' ? '.exe' : ''}`
);

export async function startRuntime(options = {}) {
  const directory = options.directory ?? realpathSync.native(mkdtempSync(path.join(tmpdir(), 'warigari-runtime-')));
  const dataDirectory = path.join(directory, 'data');
  const workspaceRoot = path.join(directory, 'projects');
  mkdirSync(workspaceRoot, { recursive: true });
  if (options.prepare) {
    try {
      await options.prepare({ directory, dataDirectory, workspaceRoot });
    } catch (error) {
      rmSync(directory, { recursive: true, force: true });
      throw error;
    }
  }
  const child = spawn(options.executable ?? binary, ['ui', '--no-open', '--non-interactive', '--json', '--no-auto-update', ...(options.uiArgs ?? [])], {
    cwd: root,
    env: { ...process.env, ...options.environment, WARIGARI_DATA_DIR: dataDirectory },
    stdio: ['ignore', 'pipe', 'pipe']
  });
  let output = '',
    diagnostic = '';
  child.stdout.setEncoding('utf8');
  child.stderr.setEncoding('utf8');
  child.stderr.on('data', (chunk) => {
    diagnostic += chunk;
  });
  const exited = new Promise((resolve) =>
    child.once('exit', (code, signal) => resolve({ code, signal }))
  );
  const result = await new Promise((resolve, reject) => {
    const timer = setTimeout(() => {
      child.kill();
      reject(new Error('Local UI startup timed out.'));
    }, 15_000);
    child.once('error', (error) => {
      clearTimeout(timer);
      reject(error);
    });
    child.once('exit', () => {
      clearTimeout(timer);
      reject(new Error(`Local UI exited before readiness: ${diagnostic}`));
    });
    child.stdout.on('data', (chunk) => {
      output += chunk;
      if (!output.includes('\n')) return;
      try {
        const result = JSON.parse(output.trim());
        if (!result.ok) throw new Error(result.errors[0].message);
        clearTimeout(timer);
        resolve(result);
      } catch (error) {
        clearTimeout(timer);
        child.kill();
        reject(error);
      }
    });
  });
  const page = readFileSync(result.data.launchFile, 'utf8');
  const match = page.match(/location\.replace\(("[^\n]+")\)<\/script>/);
  if (!match) {
    child.kill();
    throw new Error('The private launch file is malformed.');
  }
  return {
    result,
    dataDirectory,
    workspaceRoot,
    directory,
    child,
    launchURL: JSON.parse(match[1]),
    stdout: () => output,
    stop: async ({ keepDirectory = false } = {}) => {
      if (child.exitCode === null && child.signalCode === null) child.kill('SIGTERM');
      let timer;
      const outcome = await Promise.race([
        exited,
        new Promise((resolve) => {
          timer = setTimeout(() => {
            child.kill('SIGKILL');
            resolve({ code: null, signal: 'SIGKILL' });
          }, 5000);
        })
      ]);
      clearTimeout(timer);
      // Git subprocesses can briefly retain a fixture handle after the UI process exits.
      const cleanup = { recursive: true, force: true, maxRetries: 8, retryDelay: 125 };
      if (process.platform === 'win32') rmSync(path.dirname(result.data.launchFile), cleanup);
      if (!keepDirectory) rmSync(directory, cleanup);
      return outcome;
    }
  };
}
