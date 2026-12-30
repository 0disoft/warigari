import { sessionFixture } from '../support/session-fixture';
import { execFileSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { expect, test } from '@playwright/test';
import { openView } from '../support/browser-navigation';
import { binary, startRuntime } from '../support/runtime.mjs';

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
        github: null }],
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
    await page.getByText('Transfer GitLab mappings', { exact: true }).click();
    const mapping = {
      name: 'mapping.json', mimeType: 'application/json',
      buffer: Buffer.from(JSON.stringify({ format: 'warigari.gitlab-transfer', schemaVersion: 1,
        entries: [{ repositoryId: repository, project: 'example/tools/application' }] })),
    };
    await page.getByLabel('GitLab mapping file').setInputFiles(mapping);
    await page.getByRole('button', { name: 'Preview GitLab mapping import' }).click();
    const applyMappings = page.getByRole('button', { name: 'Apply selected GitLab mappings' });
    await expect(page.getByText('Ready to add', { exact: false })).toBeVisible();
    await expect(applyMappings).toBeDisabled();
    await page.getByRole('checkbox', { name: /Tools\/example.*example\/tools\/application/ }).check();
    await applyMappings.click();
    await expect(page.getByText('1 mappings confirmed.')).toBeVisible();
    await page.getByRole('listbox', { name: 'Repositories to export (up to 48)', exact: true }).selectOption(repository);
    const gitLabDownload = page.waitForEvent('download');
    await page.getByRole('button', { name: 'Download selected GitLab mappings' }).click();
    expect((await gitLabDownload).suggestedFilename()).toBe('warigari-gitlab-' + workspace + '.json');
    await page.getByRole('button', { name: 'Preview GitLab mapping import' }).click();
    await expect(page.getByText('Already present', { exact: false })).toBeVisible();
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

test('a restore bundle carries its pinned checkout into the offline root flow', async ({ page }) => {
  const runtime = await startRuntime();
  const workspace = 'ws_00000000-0000-4000-8000-000000000001';
  const repository = 'repo_00000000-0000-4000-8000-000000000001';
  const bundle = {
    format: 'warigari.workspace-bundle', schemaVersion: 1,
    workspace: {
      format: 'warigari.workspace-transfer', schemaVersion: 1,
      catalog: { format: 'warigari.catalog', schemaVersion: 1, workspaces: [{
        id: workspace, name: 'Portable restore',
        scan: { defaultExclusionsDisabled: [], ignorePatterns: [] }, categories: [],
        repositories: [{ id: repository, directoryName: 'project', categoryId: null,
          github: { host: 'github.com', owner: 'example', name: 'project' } }],
      }] },
    },
    manifest: { format: 'warigari.restore-manifest', schemaVersion: 1, entries: [{
      repositoryId: repository, path: 'project', remote: 'github.com/example/project',
      revision: 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
    }] },
  };
  try {
    await page.goto(runtime.launchURL);
    await expect(page.getByText('Connected locally', { exact: true })).toBeVisible();
    await openView(page, 'Catalog sync');
    await page.getByText('Transfer a workspace file', { exact: true }).click();
    await page.getByLabel('Workspace JSON file').setInputFiles({
      name: 'bundle.json', mimeType: 'application/json', buffer: Buffer.from(JSON.stringify(bundle)),
    });
    await page.getByRole('button', { name: 'Preview workspace import' }).click();
    const review = page.getByRole('region', { name: 'Preview workspace import' });
    await expect(review).toContainText('1 pinned checkouts');
    await review.getByRole('button', { name: 'Apply workspace import' }).click();
    await review.getByRole('link', { name: 'Review imported projects' }).click();
    await page.locator('#sync-root-' + workspace).fill(runtime.workspaceRoot);
    await page.getByRole('button', { name: 'Preview local root assignment' }).click();
    await page.getByRole('button', { name: 'Connect this local folder' }).click();
    await expect(page.getByText('This path is ready for a clone.')).toBeVisible({ timeout: 15_000 });
    await expect(page.getByRole('button', { name: 'Preview revision clone' })).toBeVisible();
  } finally {
    await runtime.stop();
  }
});

test('offline handoff compares a second device without installing a profile or authorizing restore', async ({page}) => {
  test.setTimeout(90_000);
  const {runtime: source, cli, workspaceId} = await sessionFixture();
  const target = await startRuntime({uiArgs: ['--no-auto-sync']});
  try {
    const args = ['session', 'save', '--workspace', workspaceId, '--name', 'Offline handoff'];
    cli(...args, '--expect-review', cli(...args).review, '--yes');
    const file = path.join(source.directory, 'workspace.json');
    cli('workspace', 'export', '--workspace', workspaceId, '--output', file);
    const receive = (...args: string[]) => JSON.parse(execFileSync(binary, [...args, '--json', '--non-interactive'], {
      encoding: 'utf8', env: {...process.env, WARIGARI_DATA_DIR: target.dataDirectory}
    })).data;
    const transfer = receive('workspace', 'import', file);
    receive('workspace', 'import', file, '--expect-review', transfer.review, '--yes');
    const setup = page.locator('#setup');
    const table = setup.locator('.session-comparison');
    async function open(url: string) {
      await page.goto(url);
      await openView(page, 'Set up this computer');
      await setup.getByLabel('Setup mode').selectOption('session');
    }
    await open(source.launchURL);
    await setup.getByRole('checkbox', {name: 'Offline handoff'}).check();
    await table.getByRole('button', {name: /Compare handoff/}).click();
    await expect(table).toContainText('Matches 1');
    const download = page.waitForEvent('download');
    await table.getByRole('button', {name: 'Download comparison file'}).click();
    const buffer = readFileSync(await (await download).path());
    await page.setViewportSize({ width: 390, height: 844 });
    await open(target.launchURL);
    await table.getByLabel('Open comparison file').setInputFiles({name:'session.json', mimeType:'application/json', buffer});
    await expect(table).toContainText('Not linked 1');
    await expect(table).not.toContainText('Conflict');
    await expect(table.getByRole('link', {name: 'Connect local folders'})).toHaveAttribute('href',
      '#/catalog-sync?workspace=' + workspaceId + '&task=root');
    await expect(table).toContainText('Matches 0');
    expect(await table.evaluate(el => el.scrollWidth <= el.clientWidth + 1)).toBe(true);
    expect(receive('profile','list').profiles).toEqual([]);
    expect(receive('setup','inspect').setups).toEqual([]);
  } finally {
    await Promise.all([target.stop(), source.stop()]);
  }
});
