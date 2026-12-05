import { expect, test, type Page } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, renameSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { root, startRuntime } from '../support/runtime.mjs';
import { syncFixture } from '../support/sync-fixture.mjs';

async function restoreFixture(attach = true) {
  const fixture = syncFixture();
  try {
    const directory = path.dirname(fixture.catalog);
    const seed = path.join(directory, 'catalog-seed');
    fixture.git(directory, 'clone', fixture.catalog, seed);
    const example = path.join(root, 'contracts/examples/catalog-duplicate-remote-distinct-clone.json');
    const catalog = JSON.parse(readFileSync(example, 'utf8'));
    const workspace = catalog.workspaces[0];
    catalog.workspaces = [workspace];
    const project = workspace.repositories[1];
    project.github = { host: 'github.com', owner: 'developer', name: 'project' };
    writeFileSync(path.join(seed, 'catalog.json'), JSON.stringify(catalog));
    fixture.git(seed, 'add', 'catalog.json');
    fixture.git(seed, '-c', 'user.name=Fixture', '-c', 'user.email=fixture@example.invalid', 'commit', '-m', 'catalog');
    fixture.git(seed, 'push', 'origin', 'main');
    const runtime = await startRuntime({ ...fixture, uiArgs: ['--no-auto-sync'],
      prepare({ dataDirectory, workspaceRoot }) {
        const run = (...args: string[]) => execFileSync(fixture.executable, [...args, '--json', '--non-interactive', '--yes'], {
          env: { ...process.env, ...fixture.environment, WARIGARI_DATA_DIR: dataDirectory }
        });
        run('auth', 'select', '--account', 'developer');
        run('sync', 'connect', '--repository', 'developer/catalog');
        run('sync', 'download');
        if (attach) run('workspace', 'attach', '--workspace', workspace.id, '--root', workspaceRoot);
      }
    });
    return { fixture, runtime, project };
  } catch (error) {
    fixture.stop();
    throw error;
  }
}

const projectPath = 'company/service/frontend';

function projectRow(page: Page) {
  return page.getByRole('list', { name: 'Projects to review', exact: true }).getByRole('listitem')
    .filter({ has: page.getByRole('button', { name: projectPath, exact: true }) });
}

async function reviewProject(page: Page, launchURL: string, guided = false, unconfiguredRoot?: string, state: string | RegExp = 'Needs review') {
  await page.goto(launchURL);
  await page.getByRole('link', { name: 'Catalog sync', exact: true }).first().click();
  if (guided) await page.evaluate(() => { location.hash = '#/catalog-sync?restore'; });
  else await page.locator('summary').filter({ hasText: 'Project to restore' }).click();
  if (unconfiguredRoot) {
    await page.getByLabel(/^Local root for /).fill(unconfiguredRoot);
    await page.getByRole('button', { name: 'Preview local root assignment', exact: true }).click();
    await page.getByRole('button', { name: 'Connect this local folder', exact: true }).click();
  }
  await expect(projectRow(page)).toContainText(state);
  await projectRow(page).getByRole('button', { name: projectPath, exact: true }).click();
  await page.getByRole('button', { name: 'Review this project' }).click();
}

for (const scan of ['complete', 'incomplete'] as const) {
  test(`restore one selected project after a ${scan} scan with no matches`, async ({ page }) => {
    const { fixture, runtime, project } = await restoreFixture(scan === 'incomplete');
    try {
      if (scan === 'incomplete') {
        // An unfinished checkout is observable on every OS, including when running as an administrator.
        mkdirSync(path.join(runtime.workspaceRoot, 'unfinished-checkout', '.git'), { recursive: true });
      }
      const clonePlans: string[][] = [];
      page.on('request', request => {
        if (request.method() !== 'POST' || !request.url().endsWith('/api/v1/commands')) return;
        const body = request.postDataJSON();
        if (body.command === 'repo.clone' && body.mode === 'plan') clonePlans.push(body.arguments.repositoryIds);
      });
      await reviewProject(page, runtime.launchURL, scan === 'complete',
        scan === 'complete' ? runtime.workspaceRoot : undefined);
      if (scan === 'incomplete') {
        await expect(page.getByRole('status').filter({ hasText: 'Some locations could not be checked.' })).toBeVisible();
        expect(clonePlans).toEqual([]);
        await expect(page.getByRole('button', { name: 'Clone 1 repository', exact: true })).toHaveCount(0);
        await page.getByRole('button', { name: 'Preview a new clone', exact: true }).click();
      }
      await expect(page.getByText('Repositories in catalog: 4 · New clones: 1 · Folders to create: 2')).toBeVisible();
      await expect(projectRow(page)).toContainText('New clone');
      expect(clonePlans).toEqual([[project.id]]);
      const target = path.join(runtime.workspaceRoot, 'company', 'service', 'frontend');
      expect(existsSync(path.join(runtime.workspaceRoot, 'company'))).toBe(false);
      await page.getByRole('button', { name: 'Clone 1 repository', exact: true }).click();
      const completion = page.getByRole('region', { name: 'Clone complete', exact: true });
      await expect(completion.getByText('company/service/frontend', { exact: true })).toBeVisible();
      await expect(projectRow(page)).toContainText('Already connected');
      expect(readFileSync(path.join(target, 'committed.txt'), 'utf8')).toBe('shared Git content');
      const snapshot = JSON.parse(readFileSync(path.join(runtime.dataDirectory, 'state.json'), 'utf8'));
      expect(snapshot.localState.workspaces).toHaveLength(1);
      const bindings = snapshot.localState.workspaces[0].bindings;
      expect(bindings).toHaveLength(3);
      expect(bindings).toEqual(expect.arrayContaining([
        expect.objectContaining({ kind: 'category', actualRelativePath: 'company' }),
        expect.objectContaining({ kind: 'category', entityId: project.categoryId, actualRelativePath: 'company/service' }),
        expect.objectContaining({ kind: 'repository', entityId: project.id, actualRelativePath: 'company/service/frontend' })
      ]));
      for (const unrelated of ['personal', 'company/blog-copy', 'local-notes']) {
        expect(existsSync(path.join(runtime.workspaceRoot, unrelated))).toBe(false);
      }
    } finally {
      await runtime.stop();
      fixture.stop();
    }
  });
}

test('restore a chosen existing checkout with its branch and dirty files intact', async ({ page }) => {
  const { fixture, runtime, project } = await restoreFixture();
  try {
    for (const name of ['work', 'backup']) {
      fixture.git(runtime.workspaceRoot, 'clone', fixture.project, name);
      const checkout = path.join(runtime.workspaceRoot, name);
      fixture.git(checkout, 'remote', 'set-url', 'origin', 'git@github.com:Developer/Project.git');
    }
    const chosen = path.join(runtime.workspaceRoot, 'work');
    fixture.git(chosen, 'switch', '-c', 'unfinished');
    writeFileSync(path.join(chosen, 'draft.txt'), 'keep this draft');
    await reviewProject(page, runtime.launchURL, true);
    await expect(projectRow(page)).toContainText('Matching local checkout');
    const work = page.locator('li').filter({ has: page.getByText('unfinished · Local changes', { exact: true }) });
    await expect(page.getByText('main · Clean', { exact: true })).toBeVisible();
    await work.getByRole('button', { name: 'Review this folder' }).click();
    const review = page.getByRole('region', { name: 'Review planned changes' });
    await expect(review.getByText('work', { exact: true })).toBeVisible();
    await review.getByRole('button', { name: 'Connect this folder' }).click();
    await expect(page.getByText('Existing checkout connected.', { exact: false })).toBeVisible();
    await expect(projectRow(page)).toContainText('Already connected');
    await expect(page.getByText('Connected at work', { exact: true })).toBeVisible();
    const snapshot = JSON.parse(readFileSync(path.join(runtime.dataDirectory, 'state.json'), 'utf8'));
    const bindings = snapshot.localState.workspaces[0].bindings;
    expect(bindings.map(b => [b.entityId, b.actualRelativePath])).toEqual([[project.id, 'work']]);
    expect(fixture.git(chosen, 'branch', '--show-current')).toBe('unfinished');
    expect(readFileSync(path.join(chosen, 'draft.txt'), 'utf8')).toBe('keep this draft');
    expect(existsSync(path.join(runtime.workspaceRoot, 'company'))).toBe(false);
  } finally {
    await runtime.stop();
    fixture.stop();
  }
});

test('a single matching checkout must still have its reviewed directory identity', async ({ page }) => {
  const { fixture, runtime } = await restoreFixture();
  try {
    const checkout = path.join(runtime.workspaceRoot, 'existing');
    const clone = () => {
      fixture.git(runtime.workspaceRoot, 'clone', fixture.project, 'existing');
      fixture.git(checkout, 'remote', 'set-url', 'origin', 'https://github.com/developer/project.git');
    };
    clone();
    await reviewProject(page, runtime.launchURL);
    const choose = page.getByRole('button', { name: 'Review this folder' });
    await expect(choose).toHaveCount(1);
    renameSync(checkout, path.join(runtime.directory, 'previous'));
    clone();
    await choose.click();
    await expect(page.getByText(/The selected checkout was replaced/)).toBeVisible();
    await expect(page.getByRole('button', { name: 'Connect this folder' })).toHaveCount(0);
    await page.getByRole('button', { name: 'Review this project' }).click();
    await choose.click();
    await page.getByRole('button', { name: 'Connect this folder' }).click();
    await expect(page.getByText('Existing checkout connected.', { exact: false })).toBeVisible();
    expect(existsSync(path.join(runtime.workspaceRoot, 'company'))).toBe(false);
  } finally {
    await runtime.stop();
    fixture.stop();
  }
});

test('restore keeps an occupied path intact and reports its conflict in the project list', async ({ page }) => {
  const { fixture, runtime } = await restoreFixture();
  try {
    const occupied = path.join(runtime.workspaceRoot, 'company');
    writeFileSync(occupied, 'preserve this file');
    await reviewProject(page, runtime.launchURL, true, undefined, /Needs review|Needs attention/);
    await expect(projectRow(page)).toContainText('Needs attention');
    await expect(page.getByRole('region', { name: 'Review planned changes' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Clone 1 repository', exact: true })).toHaveCount(0);
    expect(readFileSync(occupied, 'utf8')).toBe('preserve this file');
  } finally {
    await runtime.stop();
    fixture.stop();
  }
});
