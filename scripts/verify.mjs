import { createWriteStream, mkdirSync } from 'node:fs';
import { spawn } from 'node:child_process';
import { finished } from 'node:stream/promises';
import { once } from 'node:events';

mkdirSync('dist', { recursive: true });
const path = `dist/verify-${Date.now()}-${process.pid}.log`;
const log = createWriteStream(path);
console.log('Local verification log:', path);
try {
  for (const stage of ['build', 'check', 'test', 'test:e2e']) {
    const heading = `\n[${new Date().toISOString()}] bun run ${stage}\n`;
    console.log(heading);
    log.write(heading);
    const child = spawn('bun', ['run', stage], { stdio: ['inherit', 'pipe', 'pipe'] });
    for (const stream of [child.stdout, child.stderr]) {
      stream.pipe(log, { end: false });
      stream.pipe(stream === child.stdout ? process.stdout : process.stderr, { end: false });
    }
    const [code, signal] = await once(child, 'close');
    log.write(`\n${stage}: ${signal ?? code}\n`);
    if (code !== 0) {
      process.exitCode = code ?? 1;
      break;
    }
  }
} finally {
  log.end();
  await finished(log);
}
