import { expect, test, type Page } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { mkdirSync } from 'node:fs';
import path from 'node:path';
import { binary, startRuntime } from '../support/runtime.mjs';
import { openView } from '../support/browser-navigation';

function observed(page: Page) {
  return page.waitForResponse(async response =>
    response.url().endsWith('/api/v1/auto-sync') && response.ok() &&
    !!(await response.json()).data.revisions
  );
}

test('CLI and other tabs refresh the workbench while keeping a workspace draft', async ({ page, context }) => {
  const runtime = await startRuntime({ uiArgs: ['--no-auto-sync'] });
  const run = (...args: string[]) => {
    const result = JSON.parse(execFileSync(binary, [...args, '--json', '--non-interactive'], {
      encoding: 'utf8', env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory },
    }));
    expect(result.ok).toBe(true);
    return result.data;
  };
  const viewer = await context.newPage();
  try {
    const { workspaceId } = run('workspace', 'create', '--root', runtime.workspaceRoot, '--yes').receipt;
    const initialEditor = observed(page);
    await page.goto(runtime.launchURL);
    await initialEditor;
    await openView(page, 'Workspaces');
    await page.getByRole('button', { name: 'Add workspace', exact: true }).click();
    const name = page.getByLabel('Workspace name', { exact: true });
    await name.fill('Keep my draft');

    const initialViewer = observed(viewer);
    await viewer.goto(runtime.result.data.url + '/#/history');
    await initialViewer;
    const finished = viewer.getByRole('region', { name: 'Finished operations', exact: true });
    await expect(finished.getByText('No finished operations are recorded.', { exact: true })).toBeVisible();
    const { operationId } = run('category', 'add', '--name', 'From CLI', '--workspace', workspaceId, '--yes').receipt;
    await expect(finished.locator(`[data-operation="${operationId}"]`)).toBeVisible({ timeout: 20_000 });
    await expect(name).toHaveValue('Keep my draft');

    await openView(viewer, 'Workspaces');
    await viewer.getByRole('button', { name: 'Add workspace', exact: true }).click();
    await viewer.getByLabel('Workspace name', { exact: true }).fill('Created in second tab');
    const root = path.join(runtime.directory, 'other-workspace');
    mkdirSync(root);
    await viewer.getByLabel('Workspace root', { exact: true }).fill(root);
    await viewer.getByRole('button', { name: 'Preview workspace', exact: true }).click();
    await viewer.getByRole('button', { name: 'Apply plan', exact: true }).click();
    await expect(viewer.getByText('Workspace settings saved.', { exact: true })).toBeVisible();
    await expect(page.getByRole('link', { name: 'Open projects in Created in second tab' })).toBeVisible({ timeout: 20_000 });
    await expect(name).toHaveValue('Keep my draft');
  } finally {
    await viewer.close();
    await runtime.stop();
  }
});
