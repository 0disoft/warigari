import { expect, test, type Page } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { binary, startRuntime } from '../support/runtime.mjs';

function pauseRefresh(page: Page, command: "history" | "auth.status", mock?: object) {
  const started = Promise.withResolvers<void>();
  const release = Promise.withResolvers<void>();
  let paused = false;
  return {
    async trigger() {
      await page.route(command === 'history' ? '**/api/v1/operation-history?*' : '**/api/v1/commands', async route => {
        if (paused || (command !== 'history' && route.request().postDataJSON().command !== command)) {
          await route.fallback();
          return;
        }
        paused = true;
        const response = mock ? null : await route.fetch();
        started.resolve();
        await release.promise;
        if (response) await route.fulfill({ response });
        else await route.fulfill({ json: mock });
      });
      await page.getByRole('button', { name: 'Refresh workbench', exact: true }).click();
      await started.promise;
    },
    release: () => release.resolve()
  };
}

test('a background history refresh does not block a reviewed folder restore', async ({ page }) => {
  const runtime = await startRuntime();
  const refresh = pauseRefresh(page, 'history');
  const cli = (...args: string[]) => JSON.parse(execFileSync(binary, [...args, '--yes', '--json'], {
    encoding: 'utf8', env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory }
  }));
  try {
    const { workspaceId } = cli('workspace', 'create', '--root', runtime.workspaceRoot).data.receipt;
    cli('category', 'add', '--name', 'Portfolio', '--workspace', workspaceId);
    const original = path.join(runtime.workspaceRoot, 'Portfolio', 'local.txt');
    writeFileSync(original, 'local work');
    const { data } = JSON.parse(execFileSync(binary, ['category', 'list', '--workspace', workspaceId, '--json'], {
      encoding: 'utf8', env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory }
    }));
    cli('category', 'remove', data.categories[0].id, '--workspace', workspaceId, '--quarantine');

    await page.goto(runtime.launchURL);
    await page.getByRole('link', { name: 'Recovery & history', exact: true }).click();
    await page.getByRole('button', { name: 'Preview folder restore', exact: true }).click();
    const apply = page.getByRole('button', { name: 'Apply folder restore', exact: true });
    await expect(apply).toBeEnabled();
    await refresh.trigger();
    await expect(apply).toBeEnabled();
    await apply.click();
    const restored = page.getByText(/^Restored(?: to Portfolio)?$/);
    await expect(restored).toBeVisible();
    const delayed = page.waitForResponse(response => new URL(response.url()).pathname === '/api/v1/operation-history');
    refresh.release();
    await (await delayed).finished();
    await expect(restored).toBeVisible();
    expect(readFileSync(original, 'utf8')).toBe('local work');
  } finally {
    refresh.release();
    await page.unrouteAll({ behavior: 'wait' });
    await runtime.stop();
  }
});

test('a background account refresh does not block a private repository preview', async ({ page }) => {
  const runtime = await startRuntime();
  const profile = { apiVersion: 1, ok: true, data: {
    accounts: [{ login: 'developer', active: true, state: 'authenticated', storage: 'keyring' }],
    selected: 'developer', accountChanged: false
  } };
  const refresh = pauseRefresh(page, 'auth.status', profile);
  try {
    await page.route('**/api/v1/commands', async route => {
      const request = route.request().postDataJSON();
      if (request.command === 'auth.status') {
        await route.fulfill({ json: profile });
      } else if (request.command === 'github.create' && request.mode === 'plan') {
        await route.fulfill({ json: { apiVersion: 1, ok: true, data: { ...request.arguments, account: 'developer' } } });
      } else {
        await route.fallback();
      }
    });
    await page.goto(runtime.launchURL);
    await page.getByRole('link', { name: 'GitHub account', exact: true }).click();
    await page.getByRole('button', { name: 'Inspect GitHub accounts', exact: true }).click();
    const details = page.getByText('List or create a private GitHub repository', { exact: true });
    if (await details.count()) await details.click();
    await page.getByLabel('GitHub owner login', { exact: true }).fill('developer');
    await page.getByLabel('New private repository name', { exact: true }).fill('new-catalog');
    const preview = page.getByRole('button', { name: /^Preview (?:private repository )?creation$/ });
    await refresh.trigger();
    await expect(preview).toBeEnabled();
    await preview.click();
    await expect(page.getByRole('button', { name: 'Create this private repository', exact: true })).toBeVisible();
  } finally {
    refresh.release();
    await page.unrouteAll({ behavior: 'wait' });
    await runtime.stop();
  }
});
