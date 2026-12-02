import { expect, test } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { existsSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { root, startRuntime } from '../support/runtime.mjs';
import { syncFixture } from '../support/sync-fixture.mjs';

async function restoreFixture() {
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
        run('workspace', 'attach', '--workspace', workspace.id, '--root', workspaceRoot);
      }
    });
    return { fixture, runtime, project };
  } catch (error) {
    fixture.stop();
    throw error;
  }
}

test('restore one selected project into a fresh workspace', async ({ page }) => {
  const { fixture, runtime, project } = await restoreFixture();
  try {
    await page.goto(runtime.launchURL);
    await page.getByRole('link', { name: 'Catalog sync', exact: true }).first().click();
    await page.locator('summary').filter({ hasText: 'Project to restore' }).click();
    await page.getByRole('combobox', { name: 'Project to restore', exact: true }).selectOption(project.id);
    await page.getByRole('button', { name: 'Review this project' }).click();
    await expect(page.getByText('Repositories in catalog: 4 · New clones: 1 · Folders to create: 2')).toBeVisible();
    const target = path.join(runtime.workspaceRoot, 'company', 'service', 'frontend');
    expect(existsSync(target)).toBe(false);
    await page.getByRole('button', { name: 'Clone 1 repository', exact: true }).click();
    await expect.poll(() => existsSync(path.join(target, 'committed.txt'))).toBe(true);
    expect(existsSync(path.join(runtime.workspaceRoot, 'personal'))).toBe(false);
  } finally {
    await runtime.stop();
    fixture.stop();
  }
});
