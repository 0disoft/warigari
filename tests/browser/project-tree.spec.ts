import { expect, test } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { writeFileSync } from 'node:fs';
import path from 'node:path';
import { binary, startRuntime } from '../support/runtime.mjs';
import { openView } from '../support/browser-navigation';

test('server pages the project tree, retains off-page selections, and opens a deep repository link', async ({ page }) => {
  const runtime = await startRuntime({ uiArgs: ['--no-auto-sync'] });
  const workspaceId = 'ws_a0000000-0000-4000-8000-000000000000';
  const categoryId = 'cat_a0000000-0000-4000-8000-000000000000';
  const repositories = Array.from({ length: 92 }, (_, i) => ({
    id: 'repo_a0000000-0000-4000-8000-' + String(i).padStart(12, '0'),
    directoryName: 'repo-' + String(i).padStart(3, '0'),
    categoryId, github: null
  }));
  function cli(...args: string[]) {
    return JSON.parse(execFileSync(binary, [...args, '--non-interactive', '--json'], {
      encoding: 'utf8', env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory }
    })).data;
  }
  const legacy: string[] = [];
  const readCount: number[] = [];
  try {
    const transfer = path.join(runtime.directory, 'workspace.json');
    writeFileSync(transfer, JSON.stringify({
      format: 'warigari.workspace-transfer', schemaVersion: 1,
      catalog: { format: 'warigari.catalog', schemaVersion: 1, workspaces: [{
        id: workspaceId, name: 'Many projects', scan: { defaultExclusionsDisabled: [], ignorePatterns: [] },
        categories: [{ id: categoryId, name: 'Grouped', parentId: null }], repositories
      }] }
    }));
    const preview = cli('workspace', 'import', transfer);
    cli('workspace', 'import', transfer, '--expect-review', preview.review, '--yes');
    cli('workspace', 'attach', '--workspace', workspaceId, '--root', runtime.workspaceRoot, '--yes');
    const fromCLI = cli('workspace', 'project-tree', '--workspace', workspaceId, '--search', 'repo-091');
    expect(fromCLI.rows.map((row: { kind: string; repository: { id: string }; category: { id: string } }) => row.kind === 'repo' ? row.repository.id : row.category.id))
      .toEqual([categoryId, repositories[91].id]);
    page.on('response', async response => {
      if (!response.url().endsWith('/api/v1/commands')) return;
      const request = response.request().postDataJSON();
      if (request.command === 'category.list' || request.command === 'repo.list') legacy.push(request.command);
      if (request.command === 'workspace.project-tree') {
        const result = await response.json().catch(() => null);
        if (result?.data?.rows) readCount.push(result.data.rows.length);
      }
    });
    await page.goto(runtime.launchURL);
    await openView(page, 'Projects');
    const tree = page.getByRole('table', { name: 'Project hierarchy' });
    await expect(tree.locator('tbody tr')).toHaveCount(40);
    await tree.getByRole('checkbox', { name: 'Select repository Grouped/repo-000' }).check();
    const pager = page.getByRole('navigation', { name: 'Project list pages' }).first();
    await pager.getByRole('button', { name: 'Next', exact: true }).click();
    await expect(tree.locator('.git-repository').first()).toHaveAttribute('data-path', 'Grouped/repo-039');
    await expect(page.getByText('Selected repositories · 0 shown · 1 hidden')).toBeVisible();
    const search = page.getByRole('searchbox', { name: 'Search projects' });
    await search.fill('repo-091');
    await expect(tree.locator('.git-repository')).toHaveCount(1);
    await expect(tree.locator('.git-repository')).toHaveAttribute('data-path', 'Grouped/repo-091');
    await search.clear();
    await expect(tree.locator('tbody tr')).toHaveCount(40);
    await expect(tree.getByRole('checkbox', { name: 'Select repository Grouped/repo-000' })).toBeChecked();
    await page.getByRole('button', { name: 'Collapse all folders', exact: true }).click();
    await expect(tree.locator('.git-repository')).toHaveCount(0);
    const target = repositories[91].id;
    await page.evaluate(hash => { location.hash = hash; }, `/projects?workspace=${workspaceId}&repository=${target}`);
    await expect(tree.locator(`[data-entity="${target}"]`)).toBeFocused();
    expect(legacy).toEqual([]);
    expect(readCount.length).toBeGreaterThan(4);
    expect(readCount.every(count => count <= 40)).toBe(true);
  } finally {
    await runtime.stop();
  }
});
