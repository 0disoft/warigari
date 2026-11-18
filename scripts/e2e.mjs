import { rmSync } from 'node:fs';
import { spawn } from 'node:child_process';
import path from 'node:path';
rmSync(path.resolve(`dist/e2e-ui${process.platform === 'win32' ? '.exe' : ''}`), { force: true });
const child = spawn(
  process.execPath,
  ['node_modules/@playwright/test/cli.js', 'test', ...process.argv.slice(2)],
  { stdio: 'inherit', shell: false }
);
child.once('exit', (code) => {
  process.exitCode = code ?? 1;
});
child.once('error', (error) => {
  console.error(error.message);
  process.exitCode = 1;
});
