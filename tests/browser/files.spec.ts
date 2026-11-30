import { test, expect } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { binary, startRuntime } from '../support/runtime.mjs';
import { openView } from '../support/browser-navigation';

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

    await bottomNavigation.getByRole('button', { name: 'Next' }).click();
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
