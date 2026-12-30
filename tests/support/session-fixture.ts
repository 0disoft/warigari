import { execFileSync } from 'node:child_process';
import { mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { binary, startRuntime } from './runtime.mjs';

export async function sessionFixture() {
  const environment: Record<string, string> = {};
  const runtime = await startRuntime({
    environment, uiArgs: ['--no-auto-sync'],
    prepare({ directory }: { directory: string }) {
      environment.XDG_CONFIG_HOME = directory;
      mkdirSync(path.join(directory, 'git'));
      const target = path.join(directory, 'remote.git').replaceAll('\\', '/');
      writeFileSync(path.join(directory, 'git/config'),
        '[protocol]\n allow = never\n[protocol "file"]\n allow = always\n[url "' + target + '"]\n insteadOf = https://github.com/example/project.git\n');
    }
  });
  const env = { ...process.env, ...environment, WARIGARI_DATA_DIR: runtime.dataDirectory };
  const cli = (...args: string[]) => JSON.parse(execFileSync(binary, [...args, '--json', '--non-interactive'], {
    encoding: 'utf8', env
  })).data;
  try {
    const checkout = path.join(runtime.workspaceRoot, 'project');
    mkdirSync(checkout);
    const git = (...args: string[]) => execFileSync('git', args, { cwd: checkout, encoding: 'utf8', env }).trim();
    git('init', '--bare', '--initial-branch=main', path.join(runtime.directory, 'remote.git'));
    git('init', '--initial-branch=main');
    git('remote', 'add', 'origin', 'https://github.com/example/project.git');
    git('-c', 'user.name=Fixture', '-c', 'user.email=test@example.invalid', 'commit', '--allow-empty', '-m', 'initial');
    git('push', '-u', path.join(runtime.directory, 'remote.git'), 'main');
    git('update-ref', 'refs/remotes/origin/main', 'HEAD');
    git('branch', '--set-upstream-to=origin/main');
    const { workspaceId } = cli('workspace', 'create', '--root', runtime.workspaceRoot, '--yes').receipt;
    cli('repo', 'add', '--workspace', workspaceId, '--path', 'project', '--category', 'root', '--yes');
    const { review: migrationReview } = cli('catalog', 'migrate');
    cli('catalog', 'migrate', '--expect-review', migrationReview, '--yes');
    return { runtime, cli, git, checkout, workspaceId };
  } catch (error) {
    await runtime.stop();
    throw error;
  }
}
