import { test, expect } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { binary, startRuntime } from '../support/runtime.mjs';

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
    await page.getByLabel('Workspace to manage').selectOption(created.data.receipt.workspaceId);
    await expect(page.getByRole('heading', { name: 'Organize registered projects' })).toBeVisible();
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
    await page.locator('.project-entry').getByRole('button', { name: 'Remove category' }).click();
    await page.getByRole('button', { name: 'Preview file change', exact: true }).click();
    await page.getByRole('button', { name: 'Apply file change', exact: true }).click();
    await expect(page.locator('.project-entry')).toHaveCount(0);
    expect(existsSync(path.join(runtime.workspaceRoot, 'Portfolio', 'local.txt'))).toBe(true);
    await page.getByLabel('Change to prepare').selectOption('category.add');
    await page.getByLabel('Directory name', { exact: true }).fill('Portfolio');
    await page.getByRole('button', { name: 'Preview file change', exact: true }).click();
    await page.getByLabel('Conflict decision').selectOption('bind-existing');
    await page.getByRole('button', { name: 'Create resolved plan' }).click();
    await page.getByRole('button', { name: 'Apply file change', exact: true }).click();
    await expect(page.locator('.project-entry')).toHaveCount(1);
    await page.locator('.project-entry').getByRole('button', { name: 'Remove category' }).click();
    await page.getByLabel('What happens to local folders?').selectOption('quarantine');
    await page.getByRole('button', { name: 'Preview file change', exact: true }).click();
    await page.evaluate(() => window.scrollTo(0, 0));
    await page.screenshot({ path: 'test-results/phase-5-files-desktop.png', fullPage: true });
    await page.getByRole('button', { name: 'Apply file change', exact: true }).click();
    await expect(page.locator('.project-entry')).toHaveCount(0);
    expect(existsSync(path.join(runtime.workspaceRoot, 'Portfolio'))).toBe(false);
    await page.getByRole('button', { name: 'Refresh operation history' }).click();
    await page.getByRole('button', { name: 'Preview folder restore', exact: true }).click();
    await page.getByRole('button', { name: 'Apply folder restore', exact: true }).click();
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
