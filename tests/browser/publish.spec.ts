import { expect, test } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { mkdirSync } from 'node:fs';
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
    const metadata = { description: 'Example developer workspace', homepage: 'https://example.org/project', topics: ['cli', 'developer-tools'] };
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
      const request = route.request().postDataJSON();
      previews.push(request);
      const reviewedMetadata = request.skipMetadata ? { skipMetadata: true } : metadata;
      return route.fulfill({ json: { apiVersion: 1, ok: true, status: 'planned', errors: [],
        data: { ...publication, metadata: reviewedMetadata, reviewCounts: { candidates: 3, excluded: 1 } } } });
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
    const reviewButton = page.getByRole('button', { name: 'Review publication' });
    await reviewButton.click();
    expect(previews).toHaveLength(0);
    const skip = page.getByRole('checkbox', { name: 'Skip GitHub description, homepage and topics' });
    await skip.check();
    await reviewButton.click();
    await expect(page.getByText('GitHub metadata will be skipped.')).toBeVisible();
    await skip.uncheck();
    await expect(page.getByRole('button', { name: 'Publish privately and register' })).toHaveCount(0);
    await page.getByLabel('GitHub description', { exact: true }).fill(metadata.description);
    await page.getByLabel('Homepage URL').fill(metadata.homepage);
    await page.getByLabel('GitHub topics').fill(metadata.topics.join(', '));
    await reviewButton.click();
    await expect(page.getByText(metadata.description, { exact: true })).toBeVisible();
    await expect(page.getByText('Git candidates: 3 · Excluded from review: 1.', { exact: false })).toBeVisible();
    const apply = page.getByRole('button', { name: 'Publish privately and register' });
    await expect(apply).toBeDisabled();
    await page.getByRole('checkbox', { name: 'README.md' }).check();
    await apply.click();
    await expect(page.getByRole('status').filter({ hasText: 'Project published and registered.' })).toBeVisible();
    expect(previews).toEqual([
      expect.objectContaining({ relativePath: 'Ideas/new-project', owner: '', name: 'new-project', skipMetadata: true }),
      expect.objectContaining({ relativePath: 'Ideas/new-project', owner: '', name: 'new-project', ...metadata })
    ]);
    expect(calls.map(call => call.mode)).toEqual(['execute']);
    expect(calls[0].arguments).toEqual({ relativePath: 'Ideas/new-project', owner: 'developer', name: 'new-project', ...metadata, files: ['README.md'], review });
  } finally {
    await page.unrouteAll({ behavior: 'wait' });
    await runtime.stop();
  }
});

test('publication review keeps the leading space of the chosen folder', async ({ page }) => {
  const runtime = await startRuntime();
  try {
    execFileSync(binary, ['workspace', 'create', '--name', 'Development', '--root', runtime.workspaceRoot, '--yes', '--json', '--non-interactive'], {
      env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory }
    });
    const relative = ' Ideas/new-project';
    const project = path.join(runtime.workspaceRoot, relative);
    mkdirSync(project, { recursive: true });
    await page.route('**/api/v1/workspace-folder', route => route.fulfill({
      json: { apiVersion: 1, ok: true, status: 'succeeded', data: { path: project }, errors: [] }
    }));
    await page.goto(runtime.launchURL);
    await openView(page, 'Projects');
    await page.getByText('Publish a project folder', { exact: true }).click();
    await page.getByRole('button', { name: 'Choose existing folder' }).click();
    await expect(page.getByLabel('Folder path within the workspace')).toHaveValue(relative);
    await page.getByRole('checkbox', { name: 'Skip GitHub description, homepage and topics' }).check();
    const response = page.waitForResponse('**/api/v1/publication-preview');
    await page.getByRole('button', { name: 'Review publication' }).click();
    const review = await response;
    expect(review.request().postDataJSON().relativePath).toBe(relative);
    // The folder was resolved before the missing GitHub account stopped review.
    expect((await review.json()).errors[0].code).toBe('USER_SELECTION_REQUIRED');
  } finally {
    await runtime.stop();
  }
});
