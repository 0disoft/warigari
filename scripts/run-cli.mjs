import { spawn } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const suffix = process.platform === 'win32' ? '.exe' : '';
const binary = fileURLToPath(
  new URL(
    `../dist/platforms/${process.platform}-${process.arch}/warigari${suffix}`,
    import.meta.url
  )
);
const child = spawn(binary, process.argv.slice(2), { stdio: 'inherit' });
child.on('error', () => {
  console.error('Build the local binary first with bun run build.');
  process.exitCode = 5;
});
for (const signal of ['SIGINT', 'SIGTERM'])
  process.on(signal, () => {
    child.kill(signal);
  });
child.on('exit', (code, signal) => {
  process.exitCode = code ?? (signal === 'SIGINT' || signal === 'SIGTERM' ? 130 : 1);
});
