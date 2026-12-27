import { test, expect } from '@playwright/test';
import { startRuntime } from '../support/runtime.mjs';
import { binary } from '../support/runtime.mjs';
import { mkdirSync, existsSync, readFileSync, writeFileSync } from 'node:fs';
import { execFileSync } from 'node:child_process';
import path from 'node:path';
import { pathToFileURL } from 'node:url';
import { openView } from '../support/browser-navigation';

test('private launch file, diagnostics, refresh, reload, and logout work in a real browser', async ({
  page,
  context
}) => {
  const version = JSON.parse(execFileSync(binary, ['version', '--json'], { encoding: 'utf8' })).data;
  const runtime = await startRuntime();
  const failures: string[] = [];
  page.on('pageerror', (error) => failures.push(error.message));
  page.on('console', (message) => {
    if (message.type() === 'error') failures.push(message.text());
  });
  try {
    await page.goto(pathToFileURL(runtime.result.data.launchFile).href);
    await expect(page.getByText('Connected locally', { exact: true })).toBeVisible();
    await openView(page, 'Diagnostics & updates');
    await expect(page.getByTestId('app-version')).toHaveText(runtime.result.data.version);
    const activity = page.getByRole('region', { name: 'Background activity' });
    await expect(activity.getByText('Catalog automatic check')).toBeVisible();
    const archiveStatus = activity.locator('dl > div').filter({
      has: page.getByText('Automatic app updates', { exact: true })
    });
    await expect(archiveStatus.locator('dd')).toHaveText(
      version.archiveUpdates ? 'Disabled' : 'Unavailable for this installation'
    );
    // The Windows login probe itself can take five seconds. Allow time for the response to reach the UI.
    await expect(activity.getByRole('button', { name: 'Recheck login startup' })).toBeEnabled({ timeout: 10_000 });
    const paths = page.getByRole('region', { name: 'Application directory locations' });
    await expect(paths.getByText(runtime.dataDirectory, { exact: true })).toBeVisible();
    await expect(page).not.toHaveURL(/bootstrap=/);
    const cookie = (await context.cookies()).find((cookie) => cookie.name === 'warigari_session');
    expect(cookie?.httpOnly).toBe(true);
    expect(cookie?.sameSite).toBe('Strict');
    expect(cookie?.secure).toBe(false);
    await page.getByRole('button', { name: 'Refresh diagnostics' }).click();
    await expect(page.getByRole('button', { name: 'Refresh diagnostics' })).toBeEnabled();
    await expect(paths.getByText(runtime.dataDirectory, { exact: true })).toBeVisible();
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

test('workspace opens before diagnostics and stays usable while tool discovery is stalled', async ({ page }) => {
  const runtime = await startRuntime();
  const seen = new Set<string>();
  const discovery = Promise.withResolvers<void>();
  try {
    await page.route('**/api/v1/commands', route => {
      if (route.request().postDataJSON().command === 'doctor') seen.add('doctor');
      return route.continue();
    });
    await page.route('**/api/v1/tool-preferences', async route => {
      seen.add('tools');
      await discovery.promise;
      await route.fulfill({ status: 503, json: { message: 'Tool discovery unavailable' } }).catch(() => {});
    });

    await page.goto(runtime.launchURL);
    await expect(page.getByText('Connected locally', { exact: true })).toBeVisible();
    await openView(page, 'Workspaces');
    const root = page.getByLabel('Workspace root', { exact: true });
    await root.fill(runtime.workspaceRoot);
    expect([...seen]).toEqual([]);

    await openView(page, 'Diagnostics & updates');
    await expect.poll(() => [...seen].sort()).toEqual(['doctor', 'tools']);
    await expect(page.getByRole('button', { name: 'Checking…', exact: true })).toBeDisabled();
    await openView(page, 'Workspaces');
    await expect(root).toHaveValue(runtime.workspaceRoot);
  } finally {
    discovery.resolve();
    await runtime.stop();
  }
});

test('background diagnostics show enabled login startup and pending archive restart', async ({ page }) => {
  const runtime = await startRuntime();
  try {
    let archive = { state: 'checked', nextCheckAt: '2026-11-30T09:15:00+09:00', installedVersion: '' };
    await page.route('**/api/v1/archive-update', (route) => route.fulfill({ json: { ok: true, data: archive } }));
    await page.route('**/api/v1/login-startup', (route) => route.fulfill({
      json: { ok: true, data: { state: 'enabled', source: 'windows-tasks', entries: [{ name: 'Warigari', enabled: true }] } }
    }));
    await page.goto(runtime.launchURL);
    await openView(page, 'Diagnostics & updates');
    const activity = page.getByRole('region', { name: 'Background activity' });
    await expect(activity.getByText('Windows Task Scheduler')).toBeVisible();
    await expect(activity.getByText('Warigari', { exact: true })).toBeVisible();
    await expect(activity.getByText('Enabled · every 15 minutes')).toBeVisible();
    await expect(activity.getByText('Enabled · every 5 minutes')).toBeVisible();
    const runningVersion = runtime.result.data.version;
    const installedVersion = `${Number(runningVersion.split('.')[0]) + 1}.0.0`;
    archive = { state: 'restart-required', nextCheckAt: '', installedVersion };
    await expect(activity.getByRole('status')).toHaveText('Restart Warigari to run the installed version.', { timeout: 10_000 });
    const versions = activity.locator('dl > div').filter({
      has: page.getByText('Installed version', { exact: true })
    });
    await expect(versions.locator('dd > code')).toHaveText(installedVersion);
    await expect(versions.locator('small')).toHaveText(`Running version ${runningVersion}`);
  } finally {
    await runtime.stop();
  }
});

test('background diagnostics show the same saved checks as the CLI', async ({ page }) => {
  const startedAt = '2026-01-01T00:00:00Z';
  const finishedAt = '2026-01-01T00:00:01Z';
  const history = {
    catalog: [
      { startedAt, finishedAt, state: 'current', source: 'startup', instanceId: 'previous-instance', commit: 'abcdef0123456789' },
      { startedAt: '2025-12-31T23:55:00Z', finishedAt: '2025-12-31T23:55:01Z', state: 'current',
        source: 'manual', instanceId: 'another-instance' },
    ],
    archive: [{ startedAt, finishedAt, state: 'current', source: 'interval', instanceId: 'previous-instance', version: '0.22.0' }],
  };
  const runtime = await startRuntime({ uiArgs: ['--no-auto-sync'], prepare({ dataDirectory }) {
    mkdirSync(dataDirectory, { recursive: true });
    writeFileSync(path.join(dataDirectory, 'automatic-checks.json'), JSON.stringify({ version: 1, ...history }));
  } });
  try {
    const cli = JSON.parse(execFileSync(binary, ['ui', 'check-history', '--json'], {
      encoding: 'utf8', env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory },
    }));
    expect(cli.data).toEqual(history);
    await expect.poll(() => {
      const status = JSON.parse(execFileSync(binary, ['sync', 'automatic-status', '--json'], {
        encoding: 'utf8', env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory },
      }));
      return status.data;
    }).toMatchObject({
      availability: 'live',
      download: { state: 'disabled', checking: false, lastCheck: history.catalog[0] },
      upload: { state: 'off', enabled: false },
    });
    await page.goto(runtime.launchURL);
    await openView(page, 'Diagnostics & updates');
    await page.getByText('Saved check history', { exact: true }).click();
    const activity = page.getByRole('region', { name: 'Background activity' });
    await expect(activity.getByText('At startup', { exact: false })).toContainText('abcdef012345');
    await expect(activity.getByText('Requested manually', { exact: false })).toBeVisible();
    await expect(activity.getByText('Scheduled', { exact: false })).toContainText('0.22.0');
    await expect(activity.getByText('previous-instance', { exact: true })).toHaveCount(2);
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
    await openView(page, 'Diagnostics & updates');
    await page.reload();
    await expect(page).toHaveURL(/#\/environment$/);
    const menu = page.getByRole('combobox', { name: 'Main navigation', exact: true });
    await expect(menu).toHaveValue('environment');
    await expect.poll(() => menu.locator('option').evaluateAll(options =>
      options.map(option => option.getAttribute('value'))
    )).toEqual(['overview', 'setup', 'workspaces', 'projects', 'catalog-sync', 'vault', 'history', 'github', 'environment']);
    await expect(page.getByRole('region', { name: 'Application directory locations' }).getByText(runtime.dataDirectory, { exact: true })).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    await page.screenshot({ path: 'test-results/phase-3-mobile.png', fullPage: true });
    await openView(page, 'Set up this computer');
    await expect(page.locator('#setup').getByLabel('Setup mode')).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  } finally {
    await runtime.stop();
  }
});

test('mobile notifications occupy one in-flow row and leave form controls usable', async ({ page }) => {
  const runtime = await startRuntime();
  try {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.clock.install();
    let applied = 0;
    await page.route('**/api/v1/auto-sync', async route => {
      // The simulated download never changes the server revision. Request a snapshot
      // so the real server does not long-poll while the browser clock advances.
      const response = await route.fetch({ headers: { ...route.request().headers(), 'x-warigari-after': '' } });
      const body = await response.json();
      body.data.appliedDownloads = applied;
      await route.fulfill({ response, json: body });
    });
    const first = page.waitForResponse(response => response.url().endsWith('/api/v1/auto-sync') && response.ok());
    await page.goto(runtime.launchURL);
    await first;
    const notices = page.locator('.toast-stack');
    applied = 1;
    await page.clock.runFor(1000);
    await expect(notices.locator('.toast')).toHaveCount(1);
    applied = 2;
    await page.clock.runFor(1000);
    await expect(notices.locator('.toast')).toHaveCount(2);
    await expect(notices.locator('.toast:visible')).toHaveCount(1);
    await expect(notices).toHaveCSS('position', 'static');
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    await page.getByRole('link', { name: 'Set up a workspace', exact: true }).click();
    const root = page.getByLabel('Workspace root', { exact: true });
    await root.fill(runtime.workspaceRoot);
    await expect(root).toBeFocused();
    await expect(root).toHaveValue(runtime.workspaceRoot);
  } finally {
    await page.unrouteAll({ behavior: 'wait' });
    await runtime.stop();
  }
});

test('an existing tab restores the same view after a local server restart', async ({
  page,
  context
}) => {
  const uiArgs = ['--no-auto-sync'];
  let runtime = await startRuntime({ uiArgs });
  try {
    await page.goto(runtime.launchURL);
    await expect(page.getByText('Connected locally', { exact: true })).toBeVisible();
    const activity = page.waitForResponse(response => response.url().endsWith('/api/v1/session/activity'));
    await openView(page, 'Diagnostics & updates');
    expect((await activity).status()).toBe(200);
    await expect(page.getByTestId('app-version')).toBeVisible();
    const view = page.url();
    const origin = runtime.result.data.url;
    const getSession = async () => {
      const response = await context.request.get(`${origin}/api/v1/session`);
      expect(response.status()).toBe(200);
      return (await response.json()).data;
    };
    const before = await getSession();
    const reloaded = page.waitForEvent('framenavigated', {
      predicate: (frame) => frame === page.mainFrame() && frame.url() === view,
      timeout: 15_000
    });
    await Promise.all([
      reloaded,
      (async () => {
        await runtime.stop({ keepDirectory: true });
        runtime = await startRuntime({ directory: runtime.directory, uiArgs });
        expect(runtime.result.data.url).toBe(origin);
        const after = await getSession();
        expect(after.instanceId).not.toBe(before.instanceId);
        expect(after.expiresAt).toBe(before.expiresAt);
      })()
    ]);
    await expect(page.getByText('Connected locally', { exact: true })).toBeVisible();
    await expect(page.getByTestId('app-version')).toBeVisible();
    await expect(page).toHaveURL(view);
    await page.getByRole('button', { name: 'End local session' }).click();
    await expect(page.getByRole('heading', { name: 'Local session ended' })).toBeVisible();
  } finally {
    await runtime.stop();
  }
});

test('local sessions renew for user interaction and stay idle during background polls', async ({ page }) => {
  const runtime = await startRuntime({ uiArgs: ['--no-auto-sync'] });
  const activityPath = `${runtime.result.data.url}/api/v1/session/activity`;
  let renewalRequests = 0;
  page.on('request', request => {
    if (request.url() === activityPath) renewalRequests++;
  });
  try {
    await page.clock.install();
    await page.goto(runtime.launchURL);
    await expect(page.getByText('Connected locally', { exact: true })).toBeVisible();
    const poll = page.waitForResponse(response => response.url().endsWith('/api/v1/auto-sync'));
    await page.evaluate(() => window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Shift' })));
    await page.clock.runFor(6_000);
    expect((await poll).status()).toBe(200);
    expect(renewalRequests).toBe(0);

    const renewal = page.waitForResponse(response => response.url() === activityPath);
    await page.keyboard.press('Shift');
    expect((await renewal).status()).toBe(200);
    await page.keyboard.press('Shift');
    expect(renewalRequests).toBe(1);
    const queuedRenewal = page.waitForResponse(response => response.url() === activityPath);
    await page.clock.runFor(16_000);
    expect((await queuedRenewal).status()).toBe(200);
    await page.clock.runFor(30_000);
    expect(renewalRequests).toBe(2);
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
    await openView(page, 'Workspaces');
    await expect(page.getByRole('heading', { name: 'Set up your first workspace' })).toBeVisible();
    writeFileSync(path.join(runtime.workspaceRoot, 'existing.txt'), 'preserve');
    await page.route('**/api/v1/workspace-folder', async route => {
      if (route.request().postDataJSON().action === 'choose') {
        await route.fulfill({ json: { apiVersion: 1, ok: true, data: { path: runtime.workspaceRoot } } });
      } else {
        await route.continue();
      }
    });
    await page.getByRole('button', { name: 'Choose existing folder' }).click();
    await expect(page.getByLabel('Workspace root', { exact: true })).toHaveValue(runtime.workspaceRoot);
    await expect(page.getByRole('status').filter({ hasText: 'This folder already contains files or subfolders.' }))
      .toContainText('Write access is available.');
    await page.getByRole('button', { name: 'Preview workspace', exact: true }).click();
    await expect(page.getByRole('button', { name: 'Apply plan', exact: true })).toBeVisible();
    await openView(page, 'Projects');
    await expect(page.getByRole('button', { name: 'Apply plan', exact: true })).toBeHidden();
    await page.goBack();
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Workspaces');
    await expect(page.getByLabel('Workspace root', { exact: true })).toHaveValue(runtime.workspaceRoot);
    await expect(page.getByRole('button', { name: 'Apply plan', exact: true })).toBeVisible();
    expect(existsSync(path.join(runtime.dataDirectory, 'state.json'))).toBe(false);
    await page.getByRole('button', { name: 'Apply plan', exact: true }).click();
    await expect(page.getByText('Workspace settings saved.', { exact: true })).toBeVisible();
    await expect(page.locator('.workspace-list li')).toHaveCount(1);
    await expect(page.getByLabel('Workspace root', { exact: true })).toHaveCount(0);
    await page.getByRole('button', { name: 'Add workspace', exact: true }).click();
    await expect(page.getByLabel('Workspace name', { exact: true })).toBeFocused();
    await page.getByRole('button', { name: 'Cancel editing', exact: true }).click();
    await expect(page.getByLabel('Workspace root', { exact: true })).toHaveCount(0);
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
    await second.getByRole('link', { name: 'Open projects in Second' }).click();
    await expect(page.getByLabel('Workspace to manage').locator('option:checked')).toHaveText('Second');
    await openView(page, 'Workspaces');
    await second.getByRole('button', { name: 'Use as default' }).click();
    const defaultWorkspace = page.getByRole('region', { name: 'Default workspace', exact: true });
    await expect(defaultWorkspace.getByText('Second', { exact: true })).toBeVisible();
    await expect(page.getByRole('region', { name: 'Other workspaces', exact: true })
      .getByText('Default', { exact: true })).toBeVisible();
    const newRoot = path.join(runtime.directory, 'new-root');
    writeFileSync(path.join(nextRoot, 'keep.txt'), 'uncommitted content');
    await second.getByRole('button', { name: 'Change root' }).click();
    const editor = second.getByRole('region', { name: 'Change workspace root' });
    await expect(editor.getByText(nextRoot, { exact: true })).toBeVisible();
    const newRootInput = editor.getByLabel('New root path', { exact: true });
    await expect(newRootInput).toBeFocused();
    await editor.getByRole('button', { name: 'Make a new folder' }).click();
    await editor.getByLabel('Parent folder', { exact: true }).fill(runtime.directory);
    const folderName = editor.getByLabel('New folder name', { exact: true });
    await folderName.fill('second');
    await editor.getByRole('button', { name: 'Create folder', exact: true }).click();
    await expect(editor.getByRole('alert')).toContainText('A file or folder already uses that name.');
    expect(readFileSync(path.join(nextRoot, 'keep.txt'), 'utf8')).toBe('uncommitted content');
    await folderName.fill('new-root');
    await editor.getByRole('button', { name: 'Create folder', exact: true }).click();
    await expect(newRootInput).toHaveValue(newRoot);
    await expect(editor.getByRole('status').filter({ hasText: 'This folder is empty.' })).toBeVisible();
    expect(existsSync(newRoot)).toBe(true);
    await expect(second.locator('.workspace-row .root-path')).toHaveText(nextRoot);
    await page.getByRole('button', { name: 'Preview workspace', exact: true }).click();
    const review = editor.getByRole('region', { name: 'Review workspace change' });
    await expect(review.getByText(nextRoot, { exact: true })).toBeVisible();
    await expect(review.getByText(newRoot, { exact: true })).toBeVisible();
    await newRootInput.fill(nextRoot);
    await expect(review).toHaveCount(0);
    await newRootInput.fill(newRoot);
    await editor.getByRole('button', { name: 'Preview workspace', exact: true }).click();
    await review.getByRole('button', { name: 'Apply plan', exact: true }).click();
    await expect(second.locator('.workspace-row .root-path')).toHaveText(newRoot);
    expect(readFileSync(path.join(nextRoot, 'keep.txt'), 'utf8')).toBe('uncommitted content');
    await openView(page, 'Projects');
    await page.getByLabel('Workspace to manage').selectOption({ label: 'Default' });
    await openView(page, 'Overview');
    const overview = page.locator('#overview');
    await expect(overview.getByRole('region', { name: 'Default workspace' }).getByText('Second', { exact: true })).toBeVisible();
    await expect(overview.getByRole('heading', { name: 'Items to review' })).toHaveCount(0);
    await openView(page, 'Recovery & history');
    await page.getByRole('link', { name: 'Local metadata backups' }).click();
    const backups = page.getByRole('region', { name: 'Local metadata backups' });
    await expect(backups.getByRole('heading', { name: 'Local metadata backups' })).toBeFocused();
    await backups.getByRole('combobox', { name: 'Metadata backup', exact: true }).selectOption({ index: 1 });
    await backups.getByRole('button', { name: 'Preview recovery' }).click();
    await expect(backups.getByRole('heading', { name: 'Confirm metadata recovery' })).toBeVisible();
    await backups.getByRole('button', { name: 'Close preview' }).click();
    await openView(page, 'Overview');
    await overview.getByRole('region', { name: 'Default workspace', exact: true })
      .getByRole('link', { name: 'Open projects', exact: true }).click();
    await expect(page.getByLabel('Workspace to manage').locator('option:checked')).toHaveText('Second');
    await openView(page, 'Workspaces');
    await page.evaluate(() => window.scrollTo(0, 0));
    await page.screenshot({ path: 'test-results/phase-3-workspaces.png', fullPage: true });
    writeFileSync(path.join(runtime.dataDirectory, 'state.json'), '{broken');
    await page.getByRole('button', { name: 'Refresh workspaces', exact: true }).click();
    await expect(page.getByRole('combobox', { name: 'Metadata backup', exact: true })).toBeVisible();
    await page.getByRole('combobox', { name: 'Metadata backup', exact: true }).selectOption({ index: 1 });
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
