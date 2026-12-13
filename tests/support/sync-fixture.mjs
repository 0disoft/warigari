import { execFileSync } from 'node:child_process';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { root } from './runtime.mjs';

let fixtureBinary;
function buildFixture() {
  const buildDir = mkdtempSync(path.join(tmpdir(), 'warigari-test-bin-'));
  process.once('exit', () => rmSync(buildDir, { recursive: true, force: true }));
  const target = path.join(buildDir, process.platform === 'win32' ? 'ui.exe' : 'ui');
  execFileSync('go', ['build', '-tags', 'warigari_e2e', '-o', target, './tests/support/uiserver'], { cwd: root });
  return target;
}

export function syncFixture() {
  const executable = fixtureBinary ??= buildFixture();
  const directory = mkdtempSync(path.join(tmpdir(), 'warigari-ui-sync-'));
  const environment = Object.fromEntries(
    Object.entries(process.env).filter(([key]) => !key.toUpperCase().startsWith('GIT_'))
  );
  environment.GIT_CONFIG_GLOBAL = process.platform === 'win32' ? 'NUL' : '/dev/null';
  environment.GIT_CONFIG_NOSYSTEM = '1';
  const git = (cwd, ...args) =>
    execFileSync('git', args, {
      cwd,
      env: environment,
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'pipe']
    }).trim();
  const catalog = path.join(directory, 'catalog.git');
  const project = path.join(directory, 'project.git');
  git(directory, 'init', '--bare', '--template=', '--initial-branch=main', catalog);
  git(directory, 'init', '--bare', '--template=', '--initial-branch=main', project);
  const seed = path.join(directory, 'seed');
  git(directory, 'clone', project, seed);
  git(seed, 'config', 'user.name', 'Fixture');
  git(seed, 'config', 'user.email', 'fixture@example.invalid');
  writeFileSync(path.join(seed, 'committed.txt'), 'shared Git content');
  git(seed, 'add', '.');
  git(seed, 'commit', '-m', 'initial');
  git(seed, 'push', '-u', 'origin', 'main');
  const file = path.join(directory, 'fixture.json');
  writeFileSync(file, JSON.stringify({ catalog, project }));
  return {
    executable,
    environment: { WARIGARI_TEST_FIXTURE_FILE: file },
    git,
    project,
    catalog,
    stop: () => rmSync(directory, { recursive: true, force: true })
  };
}
