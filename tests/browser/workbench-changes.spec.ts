import { expect, test, type Page } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { mkdirSync } from 'node:fs';
import path from 'node:path';
import { binary, startRuntime } from '../support/runtime.mjs';
import { openView } from '../support/browser-navigation';
import { fixture } from '../support/git-fixture.mjs';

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

test('a Git journal and cache update refresh status without reading the project tree', async ({ page }) => {
  const runtime = await startRuntime({ uiArgs: ['--no-auto-sync'] });
  let trees = 0;
  let statuses = 0;
  try {
    const f = fixture(runtime);
    page.on('request', request => {
      if (!request.url().endsWith('/api/v1/commands')) return;
      const body = request.postDataJSON();
      if (body.command === 'workspace.project-tree') trees++;
      if (body.command === 'repo.status') statuses++;
    });
    await page.goto(runtime.launchURL);
    await openView(page, 'Projects');
    await page.getByLabel('Workspace to manage').selectOption(f.workspace);
    const table = page.getByRole('table', { name: 'Project hierarchy' });
    await expect(table.getByRole('cell', { name: 'main', exact: true })).toBeVisible();
    const before = (await (await observed(page)).json()).data.revisions;
    const originalTrees = trees;
    const originalStatuses = statuses;
    const newJournal = page.waitForResponse(async response =>
      response.url().endsWith('/api/v1/auto-sync') && response.ok() &&
      ((revisions) => revisions && revisions.git !== before.git)((await response.json()).data.revisions)
    );
    expect(f.cli(['repo', 'fetch', '--repo', f.repository, '--workspace', f.workspace, '--yes']).ok).toBe(true);
    const after = (await (await newJournal).json()).data.revisions;
    expect(after.catalog).toBe(before.catalog);
    expect(after.placements).toBe(before.placements);
    await expect.poll(() => statuses).toBeGreaterThan(originalStatuses);
    await observed(page);
    expect(trees).toBe(originalTrees);

    expect(f.cli(['category', 'add', '--name', 'New category', '--workspace', f.workspace, '--yes']).ok).toBe(true);
    await expect(table.getByText('New category', { exact: true })).toBeVisible({ timeout: 20_000 });
    expect(trees).toBeGreaterThan(originalTrees);
  } finally {
    await runtime.stop();
  }
});

test('health opens the diverged repository instead of catalog placement', async ({ page }) => {
  const runtime = await startRuntime({ uiArgs: ['--no-auto-sync'] });
  try {
    const { git, cli, directory, workspace, repository } = fixture(runtime);
    const other = git(directory, ['commit-tree', 'HEAD^{tree}', '-p', 'HEAD', '-m', 'upstream']);
    git(directory, ['update-ref', 'refs/remotes/origin/main', other]);
    git(directory, ['commit', '--allow-empty', '-m', 'local']);
    expect(cli(['repo', 'status', '--workspace', workspace]).ok).toBe(true);
    const health = cli(['workspace', 'health', '--workspace', workspace]);
    expect(health.data.projects[0]).toMatchObject({
      repositoryId: repository, next: 'resolve-conflict', recordedGit: { incoming: 1, outgoing: 1 }
    });
    await page.goto(runtime.launchURL);
    await openView(page, 'Overview');
    const panel = page.locator('.workspace-health');
    await expect(panel.getByRole('heading', { name: /Recommended next steps/ })).toBeVisible();
    const link = panel.getByRole('link', { name: 'Resolve conflict' });
    await expect(link).toHaveAttribute('href', '#/projects?workspace=' + workspace + '&repository=' + repository);
    await link.click();
    await expect(page.locator('[data-entity="' + repository + '"]')).toBeVisible();
  } finally {
    await runtime.stop();
  }
});

test('Git totals drop a removed repository while another project remains', async ({ page }) => {
  const runtime = await startRuntime({ uiArgs: ['--no-auto-sync'] });
  try {
    const { git, cli, directory, workspace, repository } = fixture(runtime);
    git(directory, ['commit', '--allow-empty', '-m', 'outgoing']);
    git(runtime.workspaceRoot, ['init', '--initial-branch=main', 'other']);
    git(path.join(runtime.workspaceRoot, 'other'), ['-c', 'user.name=Fixture', '-c', 'user.email=fixture@example.invalid', 'commit', '--allow-empty', '-m', 'local']);
    expect(cli(['repo', 'add', '--workspace', workspace, '--path', 'other', '--yes']).ok).toBe(true);
    await page.goto(runtime.launchURL);
    await openView(page, 'Projects');
    const summary = page.locator('#git-work .project-meta');
    await expect(summary).toContainText('Repositories: 2 · Incoming known: 0 · Outgoing known: 1 · Unknown: 1');
    await observed(page);
    expect(cli(['repo', 'remove', repository, '--workspace', workspace, '--keep-files', '--yes']).ok).toBe(true);
    await expect(summary).toContainText('Repositories: 1 ·', { timeout: 15_000 });
    await expect(summary).toContainText('Repositories: 1 · Incoming known: 0 · Outgoing known: 0 · Unknown: 1');
  } finally {
    await runtime.stop();
  }
});
