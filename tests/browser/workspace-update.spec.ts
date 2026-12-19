import { expect, test } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { binary, startRuntime } from '../support/runtime.mjs';
import { openView } from '../support/browser-navigation';

test('workspace review pins fast-forwards across reload and CLI reports', async ({ page }) => {
  test.setTimeout(100_000);
  const environment: Record<string, string> = { WARIGARI_UPDATE_REGISTRY: 'http://127.0.0.1:1' };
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
    const { review } = cli('catalog', 'migrate');
    cli('catalog', 'migrate', '--expect-review', review, '--yes');
    const before = git('rev-parse', 'HEAD');
    const next = git('-c', 'user.name=Fixture', '-c', 'user.email=test@example.invalid',
      'commit-tree', 'HEAD^{tree}', '-p', before, '-m', 'remote change');
    git('push', path.join(runtime.directory, 'remote.git'), next + ':refs/heads/main');
    const update = (...args: string[]) => cli('workspace', 'update', '-w', workspaceId, ...args);
    const checked = update('--check', '--concurrency', '1');
    expect(checked.projects[0].state).toBe('current');
    expect(checked.concurrency).toBe(1);
    expect(() => update('--plan', '--concurrency', '17')).toThrow();
    await page.goto(runtime.launchURL);
    await openView(page, 'Overview');
    const panel = page.locator('.workspace-update');
    await panel.locator('summary').click();
    const limit = panel.getByRole('spinbutton', { name: 'Parallel repositories' });
    await expect(limit).toHaveValue('4');
    await limit.fill('0');
    await expect(panel.getByRole('button', { name: 'Fetch and review' })).toBeDisabled();
    await limit.fill('2');
    await panel.getByRole('button', { name: 'Fetch and review' }).click();
    await expect(panel.locator('article')).toContainText('Ready to pull', { timeout: 25000 });
    const id = await panel.locator(':scope > code').innerText();
    const report = update('--report', id);
    expect(report.projects[0].target).toBe(next);
    expect(report.concurrency).toBe(2);
    expect(() => update('--apply', id, '--yes', '--concurrency', '1')).toThrow();
    expect(git('rev-parse', 'HEAD')).toBe(before);
    expect(() => update('--apply', id)).toThrow();
    await page.reload();
    await openView(page, 'Overview');
    await panel.locator('summary').click();
    await panel.getByRole('button', { name: 'Last update report' }).click();
    await panel.getByRole('button', { name: /Pull .*only/ }).click();
    await expect(panel.locator('article')).toContainText('Updated', { timeout: 25000 });
    expect(git('rev-parse', 'HEAD')).toBe(next);
    const result = update('--apply', id, '--yes');
    expect(result.concurrency).toBe(2);
    expect(result.operations).toHaveLength(2);
    expect(result.projects[0].state).toBe('updated');
    expect(() => update('--retry-failed', id)).toThrow();

    // A CLI fetch fails while the upstream is missing. A fresh browser
    // review must use the restored branch and still require explicit approval.
    const bare = path.join(runtime.directory, 'remote.git');
    git('--git-dir', bare, 'update-ref', '-d', 'refs/heads/main');
    const failed = update('--plan', '--concurrency', '1');
    expect(failed.projects[0].state).toBe('failed');
    expect(update('--latest').planId).toBe(failed.planId);
    await panel.getByRole('button', { name: 'Last update report' }).click();
    const retry = panel.getByRole('button', { name: 'Review failed projects (1)' });
    await expect(retry).toBeVisible();
    const tip = git('-c', 'user.name=Fixture', '-c', 'user.email=test@example.invalid',
      'commit-tree', 'HEAD^{tree}', '-p', next, '-m', 'restored remote');
    git('push', bare, tip + ':refs/heads/main');
    await retry.click();
    await expect(panel.locator('article')).toContainText('Ready to pull', { timeout: 25000 });
    const fresh = update('--latest');
    expect(fresh.retryOf).toBe(failed.planId);
    expect(fresh.concurrency).toBe(1);
    expect(fresh.projects[0].target).toBe(tip);
    expect(git('rev-parse', 'HEAD')).toBe(next);
    await panel.getByRole('button', { name: /Original report/ }).click();
    await expect(retry).toBeVisible();
    await panel.getByRole('button', { name: 'Last update report' }).click();
    await panel.getByRole('button', { name: /Pull .*only/ }).click();
    await expect(panel.locator('article')).toContainText('Updated', { timeout: 25000 });
    expect(git('rev-parse', 'HEAD')).toBe(tip);
    expect(update('--report', failed.planId).projects[0].state).toBe('failed');
  } finally {
    await runtime.stop();
  }
});
