import assert from 'node:assert/strict';
import { spawnSync, execFileSync } from 'node:child_process';
import { writeFileSync } from 'node:fs';
import path from 'node:path';
import { binary } from './runtime.mjs';
import { validateContract } from '../../scripts/contract-validator.mjs';

export function fixture(runtime) {
  const env = { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory };
  const cli = (args) => {
    const p = spawnSync(binary, [...args, '--json', '--non-interactive'], {
      env,
      encoding: 'utf8'
    });
    assert.equal(p.error, undefined);
    const result = JSON.parse(p.stdout);
    assert.deepEqual(validateContract('result', result), []);
    return result;
  };
  const gitEnv = Object.fromEntries(
    Object.entries(process.env).filter(([k]) => !k.startsWith('GIT_'))
  );
  gitEnv.GIT_CONFIG_GLOBAL = process.platform === 'win32' ? 'NUL' : '/dev/null';
  gitEnv.GIT_CONFIG_NOSYSTEM = '1';
  const git = (directory, args) =>
    execFileSync('git', args, {
      cwd: directory,
      env: gitEnv,
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'pipe']
    }).trim();
  const workspace = cli(['workspace', 'create', '--root', runtime.workspaceRoot, '--yes']).data
    .receipt.workspaceId;
  const remote = path.join(runtime.directory, 'remote.git');
  git(runtime.directory, ['init', '--bare', '--initial-branch=main', remote]);
  git(runtime.workspaceRoot, ['clone', remote, 'project']);
  const directory = path.join(runtime.workspaceRoot, 'project');
  git(directory, ['config', 'user.name', 'Fixture']);
  git(directory, ['config', 'user.email', 'fixture@example.invalid']);
  writeFileSync(path.join(directory, 'file'), 'initial');
  git(directory, ['add', '.']);
  git(directory, ['commit', '-m', 'initial']);
  git(directory, ['push', '-u', 'origin', 'main']);
  assert.equal(
    cli(['repo', 'add', '--workspace', workspace, '--path', 'project', '--yes']).ok,
    true
  );
  const repository = cli(['repo', 'list', '--workspace', workspace]).data.repositories[0].id;
  return { cli, git, workspace, repository, directory };
}
