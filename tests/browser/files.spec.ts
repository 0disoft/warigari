import { test, expect } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, symlinkSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { binary, startRuntime } from '../support/runtime.mjs';
import { openView } from '../support/browser-navigation';

test('a migrated catalog applies a reviewed category through an approved job', async ({ page }) => {
  const runtime = await startRuntime();
  const cli = (...args: string[]) => JSON.parse(execFileSync(binary, [...args, '--json'], {
    encoding: 'utf8', env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory }
  })).data;
  try {
    const { workspaceId } = cli('workspace', 'create', '--root', runtime.workspaceRoot, '--yes').receipt;
    const { review } = cli('catalog', 'migrate');
    cli('catalog', 'migrate', '--expect-review', review, '--yes');
    await page.goto(runtime.launchURL);
    await openView(page, 'Projects');
    await page.getByLabel('Workspace to manage').selectOption(workspaceId);
    await page.getByRole('button', { name: 'Add category', exact: true }).click();
    await page.getByLabel('Directory name', { exact: true }).fill('Approved');
    await page.getByRole('button', { name: 'Preview file change', exact: true }).click();
    const folder = path.join(runtime.workspaceRoot, 'Approved');
    expect(existsSync(folder)).toBe(false);
    // Hold the first running observation on screen before reading the real final result.
    let showRunning = true;
    await page.route('**/api/v2/jobs', route => {
      const { action, jobId, requestId } = route.request().postDataJSON();
      if (action !== 'show' || !showRunning) return route.continue();
      return route.fulfill({ json: {
        apiVersion: 2, requestId, ok: true, status: 'succeeded', errors: [], data: { id: jobId, state: 'running' }
      } });
    });
    const accepted = page.waitForResponse(response => response.url().endsWith('/api/v2/jobs') &&
      response.request().postDataJSON().action === 'submit');
    await page.getByRole('button', { name: 'Apply file change', exact: true }).click();
    const response = await accepted;
    expect(response.status()).toBe(202);
    const { data: job } = await response.json();
    const monitor = page.locator('.job-monitor summary');
    await expect(monitor).toContainText('(1)');
    showRunning = false;
    await expect(monitor).toContainText('(0)');
    await expect(page.locator('.project-entry').getByText('Approved', { exact: true })).toBeVisible();
    expect(existsSync(folder)).toBe(true);
    expect(cli('job', 'show', job.id)).toMatchObject({
      id: job.id, state: 'completed', result: { ok: true, status: 'succeeded' }
    });
  } finally {
    await runtime.stop();
  }
});

test('deleting a local clone keeps the project available to clone and recover', async ({ page }) => {
  const runtime = await startRuntime();
  const cli = (...args: string[]) => JSON.parse(execFileSync(binary, [...args, '--json'], {
    encoding: 'utf8', env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory }
  })).data;
  try {
    const { workspaceId } = cli('workspace', 'create', '--root', runtime.workspaceRoot, '--yes').receipt;
    const checkout = path.join(runtime.workspaceRoot, 'example');
    mkdirSync(checkout);
    execFileSync('git', ['init', '--initial-branch=main'], { cwd: checkout });
    execFileSync('git', ['remote', 'add', 'origin', 'https://github.com/example/example.git'], { cwd: checkout });
    const nested = path.join(checkout, '.local', 'nested');
    mkdirSync(nested, { recursive: true });
    writeFileSync(path.join(nested, 'note.txt'), 'local-only');
    cli('repo', 'add', '--workspace', workspaceId, '--path', 'example', '--yes');
    const { repositories: [repo] } = cli('category', 'list', '--workspace', workspaceId);
    const { plan } = cli('repo', 'remove-checkout', repo.id, '--workspace', workspaceId, '--acknowledge-risk', '--dry-run');
    expect(plan.state).toBe('ready');
    expect(existsSync(checkout)).toBe(true);

    await page.goto(runtime.launchURL);
    await openView(page, 'Projects');
    await page.getByLabel('Workspace to manage').selectOption(workspaceId);
    await page.getByRole('button', { name: 'More actions for example' }).click();
    await page.getByRole('menuitem', { name: 'Delete local clone' }).click();
    const preview = page.getByRole('button', { name: 'Preview file change' });
    await expect(preview).toBeDisabled();
    await page.getByRole('checkbox', { name: /uncommitted or unpushed work/ }).check();
    await preview.click();
    const remove = page.getByRole('button', { name: 'Delete local clone', exact: true });
    await expect(remove).toBeVisible();
    expect(readFileSync(path.join(nested, 'note.txt'), 'utf8')).toBe('local-only');
    await remove.click();
    await expect(page.getByRole('button', { name: 'Preview clone for example' })).toBeVisible();
    expect(existsSync(checkout)).toBe(false);

    await openView(page, 'Recovery & history');
    await page.getByRole('button', { name: 'Preview folder restore', exact: true }).click();
    await page.getByRole('button', { name: 'Apply folder restore', exact: true }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Folder restore complete.' })).toBeVisible();
    expect(readFileSync(path.join(nested, 'note.txt'), 'utf8')).toBe('local-only');
    expect(existsSync(path.join(checkout, '.git', 'HEAD'))).toBe(true);
  } finally {
    await runtime.stop();
  }
});

test('permanent clone deletion removes files without a recovery copy and preserves link targets', async ({ page }) => {
  const runtime = await startRuntime();
  const cli = (...args: string[]) => JSON.parse(execFileSync(binary, [...args, '--json'], {
    encoding: 'utf8', env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory }
  })).data;
  try {
    const { workspaceId } = cli('workspace', 'create', '--root', runtime.workspaceRoot, '--yes').receipt;
    const checkout = path.join(runtime.workspaceRoot, 'example');
    const outside = path.join(path.dirname(runtime.workspaceRoot), 'outside-workspace');
    mkdirSync(checkout);
    mkdirSync(outside);
    const outsideFile = path.join(outside, 'keep.txt');
    writeFileSync(outsideFile, 'keep');
    execFileSync('git', ['init', '--initial-branch=main'], { cwd: checkout });
    execFileSync('git', ['remote', 'add', 'origin', 'https://github.com/example/example.git'], { cwd: checkout });
    const nested = path.join(checkout, '.local', 'nested');
    mkdirSync(nested, { recursive: true });
    writeFileSync(path.join(nested, 'note.txt'), 'local-only');
    symlinkSync(outside, path.join(checkout, 'outside-link'), process.platform === 'win32' ? 'junction' : 'dir');
    cli('repo', 'add', '--workspace', workspaceId, '--path', 'example', '--yes');
    const { repositories: [repo] } = cli('category', 'list', '--workspace', workspaceId);
    const { plan } = cli('repo', 'remove-checkout', repo.id, '--workspace', workspaceId, '--permanent', '--acknowledge-risk', '--dry-run');
    expect(plan.removal.policy).toBe('permanent-delete');
    expect(plan.actions).toContainEqual(expect.objectContaining({ kind: 'purge', path: 'example' }));

    await page.goto(runtime.launchURL);
    await openView(page, 'Projects');
    await page.getByLabel('Workspace to manage').selectOption(workspaceId);
    await page.getByRole('button', { name: 'More actions for example' }).click();
    await page.getByRole('menuitem', { name: 'Delete local clone' }).click();
    const method = page.getByLabel('How to delete the local clone');
    await expect(method).toHaveValue('recoverable');
    await page.getByRole('checkbox', { name: /uncommitted or unpushed work/ }).check();
    await method.selectOption('permanent');
    const preview = page.getByRole('button', { name: 'Preview file change' });
    await expect(preview).toBeDisabled();
    await page.getByRole('checkbox', { name: /will be permanently deleted/ }).check();
    await preview.click();
    const remove = page.getByRole('button', { name: 'Permanently delete local clone', exact: true });
    await expect(remove).toBeVisible();
    expect(readFileSync(path.join(nested, 'note.txt'), 'utf8')).toBe('local-only');
    await remove.click();
    await expect(page.getByRole('button', { name: 'Preview clone for example' })).toBeVisible();
    expect(existsSync(checkout)).toBe(false);
    expect(readFileSync(outsideFile, 'utf8')).toBe('keep');

    await openView(page, 'Recovery & history');
    await expect(page.getByRole('region', { name: 'Needs attention' })
      .getByRole('button', { name: 'Preview folder restore', exact: true })).toHaveCount(0);
  } finally {
    await runtime.stop();
  }
});

test('the UI creates, renames, resolves, keeps files, quarantines, and restores a folder', async ({
  page
}) => {
  const runtime = await startRuntime();
  const failures: string[] = [];
  page.on('pageerror', (error) => failures.push(error.message));
  try {
    const created = JSON.parse(
      execFileSync(
        binary,
        ['workspace', 'create', '--root', runtime.workspaceRoot, '--yes', '--json'],
        { encoding: 'utf8', env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory } }
      )
    );
    await page.goto(runtime.launchURL);
    await openView(page, 'Projects');
    await page.getByLabel('Workspace to manage').selectOption(created.data.receipt.workspaceId);
    await expect(page.getByRole('table', { name: 'Project hierarchy' })).toBeVisible();
    await page.getByRole('button', { name: 'Add category', exact: true }).click();
    await page.getByLabel('Directory name', { exact: true }).fill('Personal');
    await page.getByRole('button', { name: 'Preview file change', exact: true }).click();
    await expect(
      page.getByRole('button', { name: 'Apply file change', exact: true })
    ).toBeVisible();
    expect(existsSync(path.join(runtime.workspaceRoot, 'Personal'))).toBe(false);
    await page.getByRole('button', { name: 'Apply file change', exact: true }).click();
    await expect(page.locator('.project-entry')).toHaveCount(1);
    writeFileSync(path.join(runtime.workspaceRoot, 'Personal', 'local.txt'), 'local work survives');
    await page.locator('.project-entry').getByRole('button', { name: 'Edit category' }).click();
    await page.getByLabel('Directory name', { exact: true }).fill('Work');
    await page.getByRole('button', { name: 'Preview file change', exact: true }).click();
    await page.getByRole('button', { name: 'Apply file change', exact: true }).click();
    await expect(page.locator('.project-entry').getByText('Work', { exact: true })).toBeVisible();
    expect(readFileSync(path.join(runtime.workspaceRoot, 'Work', 'local.txt'), 'utf8')).toBe(
      'local work survives'
    );
    mkdirSync(path.join(runtime.workspaceRoot, 'Occupied'));
    writeFileSync(path.join(runtime.workspaceRoot, 'Occupied', 'keep.txt'), 'occupied');
    await page.locator('.project-entry').getByRole('button', { name: 'Edit category' }).click();
    await page.getByLabel('Directory name', { exact: true }).fill('Occupied');
    await page.getByRole('button', { name: 'Preview file change', exact: true }).click();
    await expect(page.getByLabel('Conflict decision')).toBeVisible();
    await page.getByLabel('New directory name', { exact: true }).fill('Portfolio');
    await page.getByRole('button', { name: 'Create resolved plan' }).click();
    await page.getByRole('button', { name: 'Apply file change', exact: true }).click();
    await expect(
      page.locator('.project-entry').getByText('Portfolio', { exact: true })
    ).toBeVisible();
    expect(readFileSync(path.join(runtime.workspaceRoot, 'Occupied', 'keep.txt'), 'utf8')).toBe(
      'occupied'
    );
    await page.locator('.project-entry').getByRole('button', { name: 'Edit category' }).click();
    await page.getByLabel('Change to prepare').selectOption('category.remove');
    await page.getByRole('button', { name: 'Preview file change', exact: true }).click();
    await page.getByRole('button', { name: 'Apply file change', exact: true }).click();
    await expect(page.locator('.project-entry')).toHaveCount(0);
    expect(existsSync(path.join(runtime.workspaceRoot, 'Portfolio', 'local.txt'))).toBe(true);
    await page.getByRole('button', { name: 'Add category', exact: true }).click();
    await page.getByLabel('Directory name', { exact: true }).fill('Portfolio');
    await page.getByRole('button', { name: 'Preview file change', exact: true }).click();
    await page.getByLabel('Conflict decision').selectOption('bind-existing');
    await page.getByRole('button', { name: 'Create resolved plan' }).click();
    await page.getByRole('button', { name: 'Apply file change', exact: true }).click();
    await expect(page.locator('.project-entry')).toHaveCount(1);
    await page.locator('.project-entry').getByRole('button', { name: 'Edit category' }).click();
    await page.getByLabel('Change to prepare').selectOption('category.remove');
    await page.getByLabel('What happens to local folders?').selectOption('quarantine');
    await page.getByRole('button', { name: 'Preview file change', exact: true }).click();
    await page.evaluate(() => window.scrollTo(0, 0));
    await page.screenshot({ path: 'test-results/phase-5-files-desktop.png', fullPage: true });
    await page.getByRole('button', { name: 'Apply file change', exact: true }).click();
    await expect(page.locator('.project-entry')).toHaveCount(0);
    expect(existsSync(path.join(runtime.workspaceRoot, 'Portfolio'))).toBe(false);
    await openView(page, 'Recovery & history');
    await page.getByRole('button', { name: 'Refresh operation history' }).click();
    const recovery = page.getByRole('region', { name: 'Needs attention' });
    await expect(recovery.getByRole('heading', { name: 'Portfolio' })).toBeVisible();
    await expect(recovery.getByLabel('Optional new relative destination')).toBeVisible();
    await page.getByRole('button', { name: 'Preview folder restore', exact: true }).click();
    await expect(recovery.getByRole('heading', { name: 'Review folder restore' })).toBeVisible();
    expect(existsSync(path.join(runtime.workspaceRoot, 'Portfolio'))).toBe(false);
    await page.getByRole('button', { name: 'Apply folder restore', exact: true }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Folder restore complete.' })).toBeVisible();
    await expect(recovery.getByText('No operations need attention.')).toBeVisible();
    await expect(page.getByRole('region', { name: 'Finished operations' }).getByText('Restored to Portfolio')).toBeVisible();
    await openView(page, 'Projects');
    await page.getByRole('button', { name: 'Refresh project paths' }).click();
    await expect(page.locator('.project-entry')).toHaveCount(1);
    expect(readFileSync(path.join(runtime.workspaceRoot, 'Portfolio', 'local.txt'), 'utf8')).toBe(
      'local work survives'
    );
    await page.setViewportSize({ width: 390, height: 844 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
      true
    );
    await page.screenshot({ path: 'test-results/phase-5-files-mobile.png', fullPage: true });
    expect(failures).toEqual([]);
  } finally {
    await runtime.stop();
  }
});

test('finished history pages contain up to 20 operations and keep recovery actions visible', async ({ page }) => {
  // Budget for the real filesystem transactions used to cross a page boundary.
  test.setTimeout(90_000);
  const runtime = await startRuntime();
  const cli = (...args: string[]) => JSON.parse(execFileSync(binary, [...args, '--json'], {
    encoding: 'utf8', env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory }
  })).data;
  try {
    const { workspaceId } = cli('workspace', 'create', '--root', runtime.workspaceRoot, '--yes').receipt;
    const createdIds: string[] = [];
    for (let number = 1; number <= 20; number++) {
      const { receipt } = cli('category', 'add', '--workspace', workspaceId, '--name', `Folder ${number}`, '--yes');
      createdIds.push(receipt.operationId);
    }

    await page.goto(runtime.launchURL);
    await openView(page, 'Recovery & history');
    const finished = page.getByRole('region', { name: 'Finished operations', exact: true });
    const entries = finished.locator('[data-operation]');
    const navigation = finished.getByRole('navigation', { name: 'Finished operations pages' });
    await expect(entries).toHaveCount(20);
    await expect(navigation).toHaveCount(0);

    const folder = cli('category', 'list', '--workspace', workspaceId).categories.find(
      (category: { name: string }) => category.name === 'Folder 1'
    );
    const removed = cli('category', 'remove', folder.id, '--workspace', workspaceId, '--quarantine', '--yes').receipt;
    const firstPage = cli('operation', 'history');
    expect(firstPage.entries).toHaveLength(20);
    expect(firstPage.entries[0]).toMatchObject({
      id: removed.operationId, kind: 'file', state: 'succeeded', actions: []
    });
    const secondPage = cli('operation', 'history', '--cursor', firstPage.next);
    expect(secondPage.entries.map((entry: { id: string }) => entry.id)).toEqual([createdIds[0]]);
    expect(cli('operation', 'history', '--operation', createdIds[0]).entries).toEqual(secondPage.entries);
    await page.getByRole('button', { name: 'Refresh operation history' }).click();
    await expect(navigation).toHaveCount(2);
    const topNavigation = navigation.first();
    const bottomNavigation = navigation.last();
    await expect(navigation.getByRole('status')).toHaveText(['Page 1 of 2', 'Page 1 of 2']);
    await expect(topNavigation.getByRole('button', { name: 'Previous' })).toBeDisabled();
    await expect(bottomNavigation.getByRole('button', { name: 'Previous' })).toBeDisabled();
    await expect(entries).toHaveCount(20);
    await expect(entries.first()).toHaveAttribute('data-operation', removed.operationId);
    await expect(entries.last()).toHaveAttribute('data-operation', createdIds[1]);

    const nextPageRequest = page.waitForRequest(request => {
      const url = new URL(request.url());
      return url.pathname === '/api/v1/operation-history' && url.searchParams.has('cursor');
    });
    await bottomNavigation.getByRole('button', { name: 'Next' }).click();
    await nextPageRequest;
    await expect(navigation.getByRole('status')).toHaveText(['Page 2 of 2', 'Page 2 of 2']);
    await expect(topNavigation.getByRole('button', { name: 'Next' })).toBeDisabled();
    await expect(bottomNavigation.getByRole('button', { name: 'Next' })).toBeDisabled();
    await expect(entries).toHaveCount(1);
    await expect(entries.first()).toHaveAttribute('data-operation', createdIds[0]);
    await expect(page.getByRole('region', { name: 'Needs attention' })
      .getByRole('button', { name: 'Preview folder restore' })).toBeVisible();

    await page.setViewportSize({ width: 390, height: 844 });
    await page.getByRole('combobox', { name: 'Language', exact: true }).selectOption('ko');
    const koreanNavigation = page.getByRole('navigation', { name: '종료된 작업 페이지' });
    await expect(koreanNavigation.getByRole('status')).toHaveText(['2 / 2페이지', '2 / 2페이지']);
    await koreanNavigation.first().getByRole('button', { name: '이전', exact: true }).click();
    await expect(koreanNavigation.getByRole('status')).toHaveText(['1 / 2페이지', '1 / 2페이지']);
    await expect(page.getByRole('region', { name: '종료된 작업', exact: true }).locator('[data-operation]')).toHaveCount(20);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  } finally {
    await runtime.stop();
  }
});

test('purge requires separate review and leaves a replacement at the original path intact', async ({ page }) => {
  const runtime = await startRuntime();
  const cli = (...args: string[]) => JSON.parse(execFileSync(binary, [...args, '--json'], {
    encoding: 'utf8', env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory }
  })).data;
  try {
    const { workspaceId } = cli('workspace', 'create', '--root', runtime.workspaceRoot, '--yes').receipt;
    cli('category', 'add', '--workspace', workspaceId, '--name', 'Archive', '--yes');
    const folder = cli('category', 'list', '--workspace', workspaceId).categories[0];
    const original = path.join(runtime.workspaceRoot, 'Archive');
    writeFileSync(path.join(original, 'note'), 'old');
    const { operationId } = cli('category', 'remove', folder.id, '--workspace', workspaceId, '--quarantine', '--yes').receipt;
    const saved = path.join(runtime.workspaceRoot, '.warigari', 'trash', operationId, folder.id);
    mkdirSync(original);
    writeFileSync(path.join(original, 'note'), 'new');
    await page.goto(runtime.launchURL);
    await openView(page, 'Recovery & history');
    await page.setViewportSize({ width: 390, height: 844 });
    await page.getByRole('button', { name: 'Check stored copy' }).click();
    const preview = page.getByRole('button', { name: 'Review deletion' });
    await expect(preview).toBeDisabled();
    await page.getByRole('checkbox', { name: /unpushed commits/ }).check();
    await preview.click();
    const approve = page.getByRole('button', { name: 'Permanently delete copy' });
    await expect(approve).toBeVisible();
    expect(readFileSync(path.join(saved, 'note'), 'utf8')).toBe('old');
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    writeFileSync(path.join(saved, 'note'), 'bad');
    await approve.click();
    await expect(page.getByRole('button', { name: 'Check stored copy' })).toBeEnabled();
    expect(readFileSync(path.join(saved, 'note'), 'utf8')).toBe('bad');
    await page.getByRole('button', { name: 'Check stored copy' }).click();
    await page.getByRole('checkbox', { name: /unpushed commits/ }).check();
    await preview.click();
    await approve.click();
    await expect.poll(() => existsSync(saved)).toBe(false);
    await expect(page.getByRole('button', { name: 'Check stored copy' })).toHaveCount(0);
    expect(readFileSync(path.join(original, 'note'), 'utf8')).toBe('new');
    expect(cli('trash', 'inspect', '--workspace', workspaceId).receipts[0].status).toBe('purged');
  } finally {
    await runtime.stop();
  }
});
