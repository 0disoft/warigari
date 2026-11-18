import { test, expect } from '@playwright/test';
import { writeFileSync } from 'node:fs';
import path from 'node:path';
import { startRuntime } from '../support/runtime.mjs';
import { fixture } from '../support/git-fixture.mjs';
test('the UI previews Git fetch, reports counts, and preserves dirty work on pull', async ({
  page
}) => {
  const runtime = await startRuntime();
  const errors: string[] = [];
  page.on('pageerror', (e) => errors.push(e.message));
  try {
    const f = fixture(runtime);
    await page.goto(runtime.launchURL);
    await page.getByLabel('Workspace to manage').selectOption(f.workspace);
    const panel = page
      .locator('section')
      .filter({
        has: page.getByRole('heading', { name: 'Branches and upstream commits', exact: true })
      })
      .last();
    await expect(panel.getByText(/Incoming 0 · Outgoing 0/)).toBeVisible();
    await panel.locator('.git-repository input[type=checkbox]').check();
    await panel.getByRole('button', { name: 'Preview selected Git work' }).click();
    await expect(panel.getByRole('heading', { name: 'Review Git work' })).toBeVisible();
    await panel.getByRole('button', { name: 'Apply Git plan' }).click();
    await expect(panel.getByRole('heading', { name: 'Git result: succeeded' })).toBeVisible();
    await panel.getByRole('button', { name: 'Refresh Git status' }).click();
    await expect(panel.locator('.git-repository').getByText(/· fresh$/)).toBeVisible();
    writeFileSync(path.join(f.directory, 'untracked'), 'preserved');
    await panel.getByLabel('Selected Git operation').selectOption('pull');
    await panel.getByRole('button', { name: 'Preview selected Git work' }).click();
    await panel.getByRole('button', { name: 'Apply Git plan' }).click();
    await expect(panel.getByRole('heading', { name: 'Git result: failed' })).toBeVisible();
    await page.getByRole('button', { name: 'Refresh Git history' }).click();
    const history = page
      .locator('section')
      .filter({ has: page.getByRole('heading', { name: 'Git operation history', exact: true }) })
      .last();
    const failed = history.locator('.scan-candidate').filter({ hasText: 'repo.pull: failed' });
    await expect(failed).toHaveCount(1);
    await failed.getByRole('checkbox').check();
    await failed.getByRole('button', { name: 'Preview selected retry' }).click();
    await expect(history.locator('.plan-preview .root-path')).toContainText('project');
    await history.getByRole('button', { name: 'Apply Git retry plan' }).click();
    await expect(failed).toHaveCount(2);
    await expect(history.locator('.scan-candidate input[type=checkbox]:checked')).toHaveCount(1);

    await page.evaluate(() => window.scrollTo(0, 0));
    await page.screenshot({ path: 'test-results/phase-6-git-desktop.png', fullPage: true });
    await page.setViewportSize({ width: 390, height: 844 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
      true
    );
    await page.screenshot({ path: 'test-results/phase-6-git-mobile.png', fullPage: true });
    expect(errors).toEqual([]);
  } finally {
    await runtime.stop();
  }
});
