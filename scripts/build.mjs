import { build } from 'vite';
import { readFileSync, mkdirSync, writeFileSync } from 'node:fs';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import path from 'node:path';

const root = fileURLToPath(new URL('../', import.meta.url));
const manifest = JSON.parse(readFileSync(path.join(root, 'package.json'), 'utf8'));
await build({
  root: path.join(root, 'frontend'),
  configFile: path.join(root, 'frontend/vite.config.ts')
});
writeFileSync(path.join(root, 'frontend/dist/.gitkeep'), '');
writeFileSync(
  path.join(root, 'frontend/dist/build.json'),
  `${JSON.stringify({ version: manifest.version })}\n`
);
mkdirSync(path.join(root, 'dist'), { recursive: true });
const all = process.argv.includes('--all');
const release = process.argv.includes('--release');
const targets = JSON.parse(readFileSync(path.join(root, 'packages/targets.json'), 'utf8'));
const hostOS = { win32: 'windows', darwin: 'darwin', linux: 'linux' }[process.platform];
const hostArch = { x64: 'amd64', arm64: 'arm64' }[process.arch];
const selected = all
  ? targets
  : targets.filter((target) => target.goos === hostOS && target.goarch === hostArch);
if (!selected.length) throw new Error('This build host is not a supported distribution target.');
for (const target of selected) {
  const directory = path.join(root, 'dist/platforms', `${target.os}-${target.cpu}`);
  mkdirSync(directory, { recursive: true });
  const name = target.os === 'win32' ? 'warigari.exe' : 'warigari';
  const args = ['build', '-trimpath'];
  if (release) args.push('-ldflags', '-X warigari.releaseBinary=true');
  args.push('-o', path.join(directory, name), './cmd/warigari');
  const result = spawnSync('go', args, {
    cwd: root,
    env: { ...process.env, CGO_ENABLED: '0', GOOS: target.goos, GOARCH: target.goarch },
    stdio: 'inherit'
  });
  if (result.error) throw result.error;
  if (result.status !== 0) throw new Error(`Go build failed for ${target.os}-${target.cpu}.`);
  console.log(`Built ${target.os}-${target.cpu} ${manifest.version}`);
}
