import { expect, test } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import path from 'node:path';
import { binary, startRuntime } from '../support/runtime.mjs';
import { openView } from '../support/browser-navigation';

test('publish reviews a chosen folder and submits only its selected files', async ({ page }) => {
  const runtime = await startRuntime();
  try {
    execFileSync(binary, ['workspace', 'create', '--name', 'Development', '--root', runtime.workspaceRoot, '--yes', '--json', '--non-interactive'], {
      env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory }
    });
    const project = path.join(runtime.workspaceRoot, 'Ideas', 'new-project');
    const review = 'sha256:' + 'b'.repeat(64);
    const publication = {
      path: 'Ideas/new-project', owner: 'developer', name: 'new-project', stage: '', selected: null, commit: '', review,
      files: [{ path: 'README.md', size: 42 }, { path: 'draft.md', size: 88 }]
    };
    const previews: Record<string, unknown>[] = [];
    const calls: { mode: string; arguments: Record<string, unknown> }[] = [];
    await page.route('**/api/v1/workspace-folder', route => route.fulfill({
      json: { apiVersion: 1, ok: true, status: 'succeeded', data: { path: project }, errors: [] }
    }));
    await page.route('**/api/v1/publication-preview', route => {
      previews.push(route.request().postDataJSON());
      return route.fulfill({ json: { apiVersion: 1, ok: true, status: 'planned', errors: [],
        data: { ...publication, reviewCounts: { candidates: 3, excluded: 1 } } } });
    });
    await page.route('**/api/v1/commands', route => {
      const body = route.request().postDataJSON();
      if (body.command !== 'repo.publish') return route.continue();
      calls.push(body);
      const data = { ...publication, stage: 'done', selected: body.arguments.files };
      return route.fulfill({ json: { apiVersion: 1, requestId: body.requestId, ok: true, status: 'succeeded', data, errors: [] } });
    });

    await page.goto(runtime.launchURL);
    await openView(page, 'Projects');
    await page.getByText('Publish a project folder', { exact: true }).click();
    await page.getByRole('button', { name: 'Choose existing folder' }).click();
    await expect(page.getByLabel('Folder path within the workspace')).toHaveValue('Ideas/new-project');
    await expect(page.getByLabel('Repository name', { exact: true })).toHaveValue('new-project');
    await page.getByRole('button', { name: 'Review publication' }).click();
    await expect(page.getByText('Git candidates: 3 · Excluded from review: 1.', { exact: false })).toBeVisible();
    const apply = page.getByRole('button', { name: 'Publish privately and register' });
    await expect(apply).toBeDisabled();
    await page.getByRole('checkbox', { name: 'README.md' }).check();
    await apply.click();
    await expect(page.getByRole('status').filter({ hasText: 'Project published and registered.' })).toBeVisible();
    expect(previews).toEqual([expect.objectContaining({ relativePath: 'Ideas/new-project', owner: '', name: 'new-project' })]);
    expect(calls.map(call => call.mode)).toEqual(['execute']);
    expect(calls[0].arguments).toEqual({ relativePath: 'Ideas/new-project', owner: 'developer', name: 'new-project', files: ['README.md'], review });
  } finally {
    await page.unrouteAll({ behavior: 'wait' });
    await runtime.stop();
  }
});
