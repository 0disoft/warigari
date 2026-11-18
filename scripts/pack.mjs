import {
  cpSync,
  mkdirSync,
  readFileSync,
  writeFileSync,
  rmSync,
  existsSync,
  chmodSync
} from 'node:fs';
import { createHash } from 'node:crypto';
import { fileURLToPath } from 'node:url';
import path from 'node:path';
import { runCommand } from './commands.mjs';

const root = fileURLToPath(new URL('../', import.meta.url));
const manifest = JSON.parse(readFileSync(path.join(root, 'package.json'), 'utf8'));
const launcher = JSON.parse(
  readFileSync(path.join(root, 'packages/launcher/package.json'), 'utf8')
);
if (launcher.version !== manifest.version) throw new Error('Root and launcher versions differ.');
const targets = JSON.parse(readFileSync(path.join(root, 'packages/targets.json'), 'utf8'));
const selected = process.argv.includes('--host-only')
  ? targets.filter((target) => target.os === process.platform && target.cpu === process.arch)
  : targets;
if (!selected.length) throw new Error('No platform packages can be staged.');
const output = path.join(root, 'dist/tarballs');
const staging = path.join(root, 'dist/package-staging');
rmSync(output, { recursive: true, force: true });
rmSync(staging, { recursive: true, force: true });
mkdirSync(output, { recursive: true });
mkdirSync(staging, { recursive: true });
const packages = [];

async function pack(directory, metadata) {
  const result = await runCommand(
    'npm',
    ['pack', '--json', '--ignore-scripts', '--pack-destination', output],
    { cwd: directory }
  );
  const parsed = JSON.parse(result.stdout);
  const value = Array.isArray(parsed) ? parsed[0] : parsed[metadata.name];
  if (!value?.filename) throw new Error('npm pack did not return the expected artifact metadata.');
  for (const required of ['LICENSE', 'THIRD_PARTY_NOTICES.md']) {
    if (!value.files?.some((entry) => entry.path === required))
      throw new Error(`Package ${metadata.name} is missing ${required}.`);
  }
  const bytes = readFileSync(path.join(output, value.filename));
  packages.push({
    ...metadata,
    file: value.filename,
    integrity: `sha512-${createHash('sha512').update(bytes).digest('base64')}`
  });
}

for (const target of selected) {
  const name = `@warigari/cli-${target.os}-${target.cpu}`;
  if (launcher.optionalDependencies[name] !== manifest.version)
    throw new Error(`Incorrect optional dependency version: ${name}`);
  const binary = target.os === 'win32' ? 'warigari.exe' : 'warigari';
  const source = path.join(root, 'dist/platforms', `${target.os}-${target.cpu}`, binary);
  if (!existsSync(source))
    throw new Error(
      `Build every target first: bun run build:all (${target.os}-${target.cpu} is missing).`
    );
  const directory = path.join(staging, `${target.os}-${target.cpu}`);
  mkdirSync(path.join(directory, 'bin'), { recursive: true });
  cpSync(source, path.join(directory, 'bin', binary));
  chmodSync(path.join(directory, 'bin', binary), 0o755);
  const metadata = {
    name,
    version: manifest.version,
    license: 'MIT',
    os: [target.os],
    cpu: [target.cpu],
    files: ['bin/', 'LICENSE', 'THIRD_PARTY_NOTICES.md']
  };
  writeFileSync(path.join(directory, 'package.json'), `${JSON.stringify(metadata, null, 2)}\n`);
  cpSync(path.join(root, 'LICENSE'), path.join(directory, 'LICENSE'));
  cpSync(path.join(root, 'THIRD_PARTY_NOTICES.md'), path.join(directory, 'THIRD_PARTY_NOTICES.md'));
  await pack(directory, metadata);
}
const directory = path.join(staging, 'launcher');
cpSync(path.join(root, 'packages/launcher'), directory, { recursive: true });
cpSync(path.join(root, 'LICENSE'), path.join(directory, 'LICENSE'));
cpSync(path.join(root, 'THIRD_PARTY_NOTICES.md'), path.join(directory, 'THIRD_PARTY_NOTICES.md'));
cpSync(path.join(root, 'packages/README.md'), path.join(directory, 'README.md'));
chmodSync(path.join(directory, 'bin/warigari.mjs'), 0o755);
await pack(directory, launcher);
writeFileSync(
  path.join(output, 'index.json'),
  `${JSON.stringify({ version: manifest.version, packages }, null, 2)}\n`
);
console.log(
  `Packed ${packages.length} local tarballs at ${manifest.version}. Nothing was published.`
);
