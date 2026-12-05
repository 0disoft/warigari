import { expect, test } from '@playwright/test';
import { openView } from '../support/browser-navigation';
import { startRuntime } from '../support/runtime.mjs';

test('an offline workspace can be imported, attached, and reopened with its saved projects', async ({ page }) => {
  const runtime = await startRuntime();
  const workspace = 'ws_2de44025-3d1e-43f6-bd54-a89008d343cc';
  const category = 'cat_04d52c1f-8d74-4173-8c9c-61d00a5238a9';
  const repository = 'repo_b5d74c02-e7ca-4af7-99aa-f3106e62ebd1';
  const card = {
    format: 'warigari.workspace-transfer', schemaVersion: 1,
    catalog: { format: 'warigari.catalog', schemaVersion: 1, workspaces: [{
      id: workspace, name: 'Offline fixture', scan: { defaultExclusionsDisabled: [], ignorePatterns: [] },
      categories: [{ id: category, name: 'Tools', parentId: null }],
      repositories: [{ id: repository, directoryName: 'example', categoryId: category,
        github: { host: 'github.com', owner: 'fixture', name: 'example' } }],
    }] },
  };
  try {
    await page.goto(runtime.launchURL);
    await expect(page.getByText('Connected locally', { exact: true })).toBeVisible();
    await openView(page, 'Catalog sync');
    await page.getByText('Transfer a workspace file', { exact: true }).click();
    await page.getByLabel('Workspace JSON file').setInputFiles({
      name: 'workspace.json', mimeType: 'application/json', buffer: Buffer.from(JSON.stringify(card)),
    });
    await page.getByRole('button', { name: 'Preview workspace import' }).click();
    const review = page.getByRole('region', { name: 'Preview workspace import' });
    await expect(review).toContainText('Add 1 categories and 1 repositories.');
    await review.getByRole('button', { name: 'Apply workspace import' }).click();
    await expect(review).toContainText('Workspace metadata imported.');
    const download = page.waitForEvent('download');
    await page.getByRole('button', { name: 'Download workspace file' }).click();
    expect((await download).suggestedFilename()).toBe('warigari-' + workspace + '.json');
    await review.getByRole('link', { name: 'Review imported projects' }).click();
    await expect(page.getByRole('heading', { name: 'Assign roots on this computer' })).toBeVisible();
    await page.locator('#sync-root-' + workspace).fill(runtime.workspaceRoot);
    await page.getByRole('button', { name: 'Preview local root assignment' }).click();
    await page.getByRole('button', { name: 'Connect this local folder' }).click();
    const projects = page.getByRole('list', { name: 'Projects to review' });
    await expect(projects).toContainText('Tools/example');
    const included = projects.getByRole('checkbox', { name: 'Select Tools/example for this device' });
    await included.check();
    await page.getByRole('button', { name: 'Save projects on this device' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Restore selection saved on this device.' })).toBeVisible();

    await page.reload();
    await expect(projects.getByRole('checkbox', { name: 'Select Tools/example for this device' })).toBeChecked();
    await page.getByRole('checkbox', { name: 'Show selected projects only' }).check();
    await expect(projects).toContainText('Tools/example');
  } finally {
    await runtime.stop();
  }
});
