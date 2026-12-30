import { expect, test } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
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
    expect(() => cli('workspace', 'exclude', checked.projects[0].repositoryId, '-w', workspaceId, '--expect-revision', 'initial')).toThrow();
    expect(cli('workspace', 'exclusions').projects).toEqual([]);
    expect(checked.concurrency).toBe(1);
    expect(() => update('--plan', '--concurrency', '17')).toThrow();
    await page.goto(runtime.launchURL);
    await openView(page, 'Overview');
    const panel = page.locator('.workspace-update');
    await expect(panel.getByRole('button', { name: 'Fetch and review' })).toBeVisible();
    const limit = panel.getByRole('spinbutton', { name: 'Parallel repositories' });
    await expect(limit).toHaveValue('4');
    await limit.fill('0');
    await expect(panel.getByRole('button', { name: 'Fetch and review' })).toBeDisabled();
    await limit.fill('2');
    await panel.getByRole('button', { name: 'Fetch and review' }).click();
    await expect(panel.locator('article')).toContainText('Ready to pull', { timeout: 25000 });
    await expect(panel).toContainText('Update availability could not be checked.');
    await panel.getByRole('button', { name: 'Last update report' }).click();
    await panel.getByRole('button', { name: 'Ready to pull (1)' }).click();
    await expect(panel.getByRole('button', { name: 'Ready to pull (1)' })).toHaveAttribute('aria-pressed', 'true');
    await expect(panel).toContainText('Update availability could not be checked.');
    const id = await panel.locator(':scope > code').innerText();
    const report = update('--report', id);
    expect(report.projects[0].target).toBe(next);
    expect(report.concurrency).toBe(2);
    expect(() => update('--apply', id, '--yes', '--concurrency', '1')).toThrow();
    expect(git('rev-parse', 'HEAD')).toBe(before);
    expect(() => update('--apply', id)).toThrow();
    await page.reload();
    await openView(page, 'Overview');
    await expect(panel.getByRole('button', { name: 'Fetch and review' })).toBeVisible();
    await panel.getByRole('button', { name: 'Last update report' }).click();
    await panel.getByRole('button', { name: /Pull .*only/ }).click();
    await expect(panel.locator('article')).toContainText('Updated', { timeout: 25000 });
    expect(git('rev-parse', 'HEAD')).toBe(next);
    const result = update('--apply', id, '--yes');
    expect(result.concurrency).toBe(2);
    expect(result.operations).toHaveLength(2);
    expect(result.projects[0].state).toBe('updated');
    expect(cli('workspace', 'update-flow', '-w', workspaceId, '--report', id)).toMatchObject({
      runningVersion: expect.any(String), installedVersion: expect.any(String),
      projects: [{ remote: 'verified', remoteCheckedAt: expect.any(String), beforeHead: before, afterHead: next }]
    });
    const pageArgs = ['workspace', 'update-page', '-w', workspaceId, '--report', id];
    expect(cli(...pageArgs)).not.toHaveProperty('flow');
    expect(cli(...pageArgs, '--include-flow').flow.projects).toEqual(
      cli('workspace', 'update-flow', '-w', workspaceId, '--report', id).projects
    );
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

    const advance = (parent: string) => git('-c', 'user.name=Fixture', '-c', 'user.email=test@example.invalid',
      'commit-tree', 'HEAD^{tree}', '-p', parent, '-m', 'another change');
    const previous = advance(tip);
    git('push', bare, previous + ':refs/heads/main');
    const stale = update('--plan');
    const moved = advance(previous);
    git('push', bare, moved + ':refs/heads/main');
    git('fetch', 'origin');
    const inspect = (...args: string[]) => cli('workspace', 'update-flow', '-w', workspaceId, '--report', stale.planId, ...args);
    expect(inspect()).not.toHaveProperty('reviewDetails');
    expect(inspect('--include-review').reviewDetails.reasons).toEqual([
      { stage: 'checkout', code: 'upstream', repositoryIds: [stale.projects[0].repositoryId] }
    ]);
    await panel.getByRole('button', { name: 'Last update report' }).click();
    await expect(panel).toContainText('The upstream branch or tip changed.');
    await expect(panel.getByRole('button', { name: /Pull .*only/ })).toHaveCount(0);
    await panel.getByRole('button', { name: 'Review remaining projects (1)' }).click();
    const pull = panel.getByRole('button', { name: /Pull .*only/ });
    await expect(pull).toBeVisible();
    const replacement = update('--latest');
    expect(replacement.retryOf).toBe(stale.planId);
    expect(replacement.projects[0].target).toBe(moved);
    expect(git('rev-parse', 'HEAD')).toBe(tip);
    expect(() => update('--apply', stale.planId, '--yes')).toThrow();
    const journal = path.join(runtime.dataDirectory, 'workspace-updates', replacement.planId + '.json');
    const snapshot = readFileSync(journal);
    await pull.click();
    await expect(panel.locator('article')).toContainText('Updated');
    const applied = update('--latest');
    const operation = path.join(runtime.dataDirectory, 'git-operations', applied.operations.at(-1) + '.json');
    const finished = readFileSync(operation);
    // Simulate stopping immediately before and after the Git journal was finalized.
    writeFileSync(journal, snapshot);
    writeFileSync(operation, JSON.stringify({ ...JSON.parse(finished.toString()), state: 'running', finishedAt: null }));
    await panel.getByRole('button', { name: 'Last update report' }).click();
    await expect(panel.getByRole('alert')).toContainText('History');
    expect(() => update('--replan-remaining', replacement.planId)).toThrow();
    writeFileSync(operation, finished);
    await panel.getByRole('button', { name: 'Last update report' }).click();
    await expect(panel.getByRole('alert')).toHaveCount(0);
    await expect(panel.locator('article')).toContainText('Updated');
    expect(update('--latest').operations).toEqual(applied.operations);
    expect(() => update('--replan-remaining', replacement.planId)).toThrow();
    expect(git('rev-parse', 'HEAD')).toBe(moved);
  } finally {
    await runtime.stop();
  }
});

test('a runtime restart returns to the original selection without cloning added projects', async ({ page }) => {
  test.setTimeout(60_000);
  const options = { environment: { WARIGARI_UPDATE_REGISTRY: 'http://127.0.0.1:1' }, uiArgs: ['--no-auto-sync'] };
  let runtime = await startRuntime(options);
  const cli = (...args: string[]) => JSON.parse(execFileSync(binary, [...args, '--json', '--non-interactive'], {
    encoding: 'utf8', env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory }
  })).data;
  try {
    const { workspaceId: ws } = cli('workspace', 'create', '--root', runtime.workspaceRoot, '--yes').receipt;
    const add = (name: string) => {
      const directory = path.join(runtime.workspaceRoot, name);
      mkdirSync(directory);
      execFileSync('git', ['init', '--quiet', '--initial-branch=main'], { cwd: directory });
      if (name === 'exclude') execFileSync('git', ['remote', 'add', 'origin', 'https://github.com/example/exclude.git'], { cwd: directory });
      cli('repo', 'add', '--workspace', ws, '--path', name, '--category', 'root', '--yes');
      return cli('repo', 'list', '--workspace', ws).repositories.find((row: { directoryName: string }) => row.directoryName === name).id;
    };
    const keep = add('keep');
    const remove = add('remove');
    const exclude = add('exclude');
    cli('repo', 'remove-checkout', exclude, '-w', ws, '--acknowledge-risk', '--yes');
    const first = cli('workspace', 'update-flow', '-w', ws, '--start', '--fetch', '--concurrency', '2');
    await runtime.stop({ keepDirectory: true });
    cli('repo', 'remove', remove, '-w', ws, '--keep-files', '--yes');
    cli('workspace', 'exclude', exclude, '-w', ws, '--expect-revision', 'initial');
    const extra = add('new-project');
    expect(cli('workspace', 'update-flow', '-w', ws).changed).toEqual([]);
    runtime = await startRuntime({ ...options, directory: runtime.directory });
    await page.goto(runtime.launchURL);
    await openView(page, 'Overview');
    const panel = page.locator('.workspace-update');
    await expect(panel.locator('.resume-update')).toContainText('Device exclusions changed.');
    for (const id of [extra, remove, exclude]) await expect(panel.locator('.resume-update').locator('[title="' + id + '"]')).toBeVisible();
    await expect(panel.locator('article')).toHaveCount(0);
    await panel.getByRole('button', { name: 'Fetch original targets for review' }).click();
    await expect(panel.locator('article')).toHaveCount(1);
    const report = cli('workspace', 'update-flow', '-w', ws);
    expect(report).toMatchObject({ intentId: first.intentId, concurrency: 2, projects: [{ repositoryId: keep, remote: 'unchecked' }] });
    expect(JSON.stringify(report)).not.toContain(runtime.workspaceRoot);
  } finally { await runtime.stop(); }
});
