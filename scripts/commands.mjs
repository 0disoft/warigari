import { spawn } from 'node:child_process';
import { existsSync } from 'node:fs';
import path from 'node:path';

// Resolve npm's JavaScript CLI on Windows without shell interpolation.
export function commandSpec(name) {
  if (process.platform !== 'win32') return { file: name, prefix: [] };
  if (name === 'npm') {
    const cli = path.join(path.dirname(process.execPath), 'node_modules/npm/bin/npm-cli.js');
    if (!existsSync(cli)) throw new Error('The npm JavaScript CLI was not found beside Node.js.');
    return { file: process.execPath, prefix: [cli] };
  }
  for (const directory of (process.env.PATH ?? '').split(path.delimiter)) {
    const executable = path.join(directory, `${name}.exe`);
    if (existsSync(executable)) return { file: executable, prefix: [] };
    for (const candidate of [
      path.join(directory, 'pnpm.cjs'),
      path.join(directory, 'node_modules/pnpm/bin/pnpm.cjs')
    ]) {
      if (name === 'pnpm' && existsSync(candidate))
        return { file: process.execPath, prefix: [candidate] };
    }
  }
  throw new Error(`A native ${name} executable was not found on PATH.`);
}

export function runCommand(name, args, options = {}) {
  const { file, prefix } = commandSpec(name);
  return new Promise((resolve, reject) => {
    const child = spawn(file, [...prefix, ...args], {
      ...options,
      shell: false,
      stdio: options.stdio ?? ['ignore', 'pipe', 'pipe']
    });
    let stdout = '',
      stderr = '';
    child.stdout?.on('data', (chunk) => {
      stdout += chunk;
    });
    child.stderr?.on('data', (chunk) => {
      stderr += chunk;
    });
    const timeout = setTimeout(() => {
      child.kill();
      reject(new Error(`${name} timed out.`));
    }, 120_000);
    child.once('error', (error) => {
      clearTimeout(timeout);
      reject(error);
    });
    child.once('exit', (code) => {
      clearTimeout(timeout);
      if (code === 0) resolve({ stdout, stderr });
      else reject(new Error(`${name} exited ${code}.\n${stderr}\n${stdout}`));
    });
  });
}
