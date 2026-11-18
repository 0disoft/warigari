import { test, expect } from '@playwright/test';
import { startRuntime } from '../support/runtime.mjs';
import { binary } from '../support/runtime.mjs';
import { mkdirSync, existsSync, readFileSync, writeFileSync } from 'node:fs';
import { execFileSync } from 'node:child_process';
import path from 'node:path';

test('bootstrap, diagnostics, refresh, reload, and logout work in a real browser', async ({
  page,
  context
}) => {
  const runtime = await startRuntime();
  const failures: string[] = [];
  page.on('pageerror', (error) => failures.push(error.message));
  page.on('console', (message) => {
    if (message.type() === 'error') failures.push(message.text());
  });
  try {
    await page.goto(runtime.launchURL);
    await expect(page.getByText('Connected locally', { exact: true })).toBeVisible();
    await expect(page.getByTestId('app-version')).toHaveText(runtime.result.data.version);
    await expect(page).not.toHaveURL(/bootstrap=/);
    const cookie = (await context.cookies()).find((cookie) => cookie.name === 'warigari_session');
    expect(cookie?.httpOnly).toBe(true);
    expect(cookie?.sameSite).toBe('Strict');
    expect(cookie?.secure).toBe(false);
    await page.getByRole('button', { name: 'Refresh diagnostics' }).click();
    await expect(page.getByRole('button', { name: 'Refresh diagnostics' })).toBeEnabled();
    await page.reload();
    await expect(page.getByText('Connected locally', { exact: true })).toBeVisible();
    await page.screenshot({ path: 'test-results/phase-3-desktop.png', fullPage: true });
    await page.getByRole('button', { name: 'End local session' }).click();
    await expect(page.getByRole('heading', { name: 'Local session ended' })).toBeVisible();
    expect((await context.request.get(`${runtime.result.data.url}/api/v1/version`)).status()).toBe(
      401
    );
    expect(failures).toEqual([]);
  } finally {
    await runtime.stop();
  }
});

test('a direct visit requires a session and the connected UI fits a narrow screen', async ({
  page
}) => {
  const runtime = await startRuntime();
  try {
    await page.goto(runtime.result.data.url);
    await expect(page.getByRole('heading', { name: 'Connect your local session' })).toBeVisible();
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(runtime.launchURL);
    await expect(page.getByText('Connected locally', { exact: true })).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
      true
    );
    await page.getByRole('link', { name: 'Diagnostics & updates', exact: true }).click();
    await page.reload();
    await expect(page).toHaveURL(/#environment$/);
    await expect(
      page.getByRole('link', { name: 'Diagnostics & updates', exact: true })
    ).toHaveAttribute('aria-current', 'location');
    await page.screenshot({ path: 'test-results/phase-3-mobile.png', fullPage: true });
  } finally {
    await runtime.stop();
  }
});

test('workspace previews, CLI refresh, root reassociation, and recovery work in the browser', async ({
  page
}) => {
  const runtime = await startRuntime();
  const environment = { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory };
  const errors: string[] = [];
  page.on('pageerror', (error) => errors.push(error.message));
  try {
    await page.goto(runtime.launchURL);
    await expect(page.getByRole('heading', { name: 'Set up your first workspace' })).toBeVisible();
    await page.getByLabel('Workspace root', { exact: true }).fill(runtime.workspaceRoot);
    await page.getByRole('button', { name: 'Preview workspace', exact: true }).click();
    await expect(page.getByRole('button', { name: 'Apply plan', exact: true })).toBeVisible();
    expect(existsSync(path.join(runtime.dataDirectory, 'state.json'))).toBe(false);
    await page.getByRole('button', { name: 'Apply plan', exact: true }).click();
    await expect(page.getByText('Workspace settings saved.', { exact: true })).toBeVisible();
    await expect(page.locator('.workspace-list li')).toHaveCount(1);
    const nextRoot = path.join(runtime.directory, 'second');
    mkdirSync(nextRoot);
    execFileSync(
      binary,
      ['workspace', 'create', '--name', 'Second', '--root', nextRoot, '--yes', '--json'],
      { env: environment }
    );
    await page.getByRole('button', { name: 'Refresh workspaces', exact: true }).click();
    await expect(page.locator('.workspace-list li')).toHaveCount(2);
    const second = page
      .locator('.workspace-list li')
      .filter({ has: page.getByText('Second', { exact: true }) });
    await second.getByRole('button', { name: 'Use workspace' }).click();
    await page.getByRole('button', { name: 'Apply plan', exact: true }).click();
    await expect(second.getByText('Default', { exact: true })).toBeVisible();
    const newRoot = path.join(runtime.directory, 'new-root');
    mkdirSync(newRoot);
    writeFileSync(path.join(nextRoot, 'keep.txt'), 'uncommitted content');
    await second.getByRole('button', { name: 'Change root' }).click();
    await page.getByLabel('Workspace root', { exact: true }).fill(newRoot);
    await page.getByRole('button', { name: 'Preview workspace', exact: true }).click();
    await page.getByRole('button', { name: 'Apply plan', exact: true }).click();
    await expect(second.locator('.root-path')).toHaveText(newRoot);
    expect(readFileSync(path.join(nextRoot, 'keep.txt'), 'utf8')).toBe('uncommitted content');
    await page.evaluate(() => window.scrollTo(0, 0));
    await page.screenshot({ path: 'test-results/phase-3-workspaces.png', fullPage: true });
    writeFileSync(path.join(runtime.dataDirectory, 'state.json'), '{broken');
    await page.getByRole('button', { name: 'Refresh workspaces', exact: true }).click();
    await expect(page.getByLabel('Metadata backup')).toBeVisible();
    await page.getByLabel('Metadata backup').selectOption({ index: 1 });
    await page.getByRole('button', { name: 'Preview recovery' }).click();
    await expect(page.getByRole('heading', { name: 'Confirm metadata recovery' })).toBeVisible();
    await page.getByRole('button', { name: 'Restore metadata' }).click();
    await expect(
      page.getByText(
        'Metadata restored. Previous files and saved plans were preserved for inspection.'
      )
    ).toBeVisible();
    await expect(page.locator('.workspace-list li')).not.toHaveCount(0);
    await page.setViewportSize({ width: 390, height: 844 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
      true
    );
    await page.screenshot({ path: 'test-results/phase-3-workspaces-mobile.png', fullPage: true });
    expect(errors).toEqual([]);
  } finally {
    await runtime.stop();
  }
});
