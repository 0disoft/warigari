import {
  cpSync,
  mkdirSync,
  readFileSync,
  readdirSync,
  rmSync,
  symlinkSync,
  writeFileSync
} from 'node:fs';
import path from 'node:path';
import { runCommand } from './commands.mjs';

// Build a second artifact version from identical sources in an isolated tree.
export async function upgradeFixture(root, temporary, version) {
  const fixture = path.join(temporary, 'release-source');
  mkdirSync(fixture);
  const directories = ['cmd', 'contracts', 'frontend', 'internal', 'packages', 'scripts'];
  for (const entry of directories) {
    cpSync(path.join(root, entry), path.join(fixture, entry), {
      recursive: true,
      filter: (source) => source !== path.join(root, 'frontend', 'dist')
    });
  }
  mkdirSync(path.join(fixture, 'frontend', 'dist'));
  writeFileSync(path.join(fixture, 'frontend', 'dist', '.gitkeep'), '');
  for (const entry of readdirSync(root)) {
    if (
      entry.endsWith('.go') ||
      ['go.mod', 'go.sum', 'package.json', 'LICENSE', 'THIRD_PARTY_NOTICES.md'].includes(entry)
    ) {
      cpSync(path.join(root, entry), path.join(fixture, entry));
    }
  }
  symlinkSync(path.join(root, 'node_modules'), path.join(fixture, 'node_modules'), 'junction');
  for (const entry of ['package.json', 'packages/launcher/package.json']) {
    const file = path.join(fixture, entry);
    const manifest = JSON.parse(readFileSync(file, 'utf8'));
    manifest.version = version;
    for (const name of Object.keys(manifest.optionalDependencies ?? {}))
      manifest.optionalDependencies[name] = version;
    writeFileSync(file, JSON.stringify(manifest, null, 2) + '\n');
  }
  await runCommand('node', ['scripts/build.mjs'], { cwd: fixture });
  await runCommand('node', ['scripts/pack.mjs', '--host-only'], { cwd: fixture });
  const directory = path.join(fixture, 'dist', 'tarballs');
  const index = JSON.parse(readFileSync(path.join(directory, 'index.json'), 'utf8'));
  return {
    directory,
    ...index,
    stop() {
      rmSync(fixture, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 });
    }
  };
}
