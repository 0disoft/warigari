import { test, expect } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { existsSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { startRuntime } from '../support/runtime.mjs';
import { syncFixture } from '../support/sync-fixture.mjs';
import { openView, openCatalogActions } from '../support/browser-navigation';

test('mixed conflict choices require a second review and leave local folders in place', async ({ page }) => {
  test.setTimeout(150_000);
  const fixture = syncFixture();
  const runtime = await startRuntime({ ...fixture, uiArgs: ['--no-auto-sync'] });
  const run = (...args: string[]) => JSON.parse(execFileSync(fixture.executable,
    [...args, '--non-interactive', '--json', ...(args[1] === 'list' ? [] : ['--yes'])], {
      encoding: 'utf8', env: { ...process.env, ...fixture.environment, WARIGARI_DATA_DIR: runtime.dataDirectory }
    })).data;
  try {
    run('auth', 'select', '--account', 'developer');
    run('sync', 'connect', '--repository', 'developer/catalog');
    const ws = run('workspace', 'create', '--name', 'Shared', '--root', runtime.workspaceRoot).receipt.workspaceId;
    const category = (...args: string[]) => run('category', ...args, '-w', ws);
    for (const name of ['One', 'Two']) category('add', '--name', name);
    run('sync', 'upload');
    for (const row of category('list').categories) category('rename', row.id, '--name', 'Local ' + row.name);

    const other = path.join(runtime.directory, 'other');
    fixture.git(runtime.directory, 'clone', fixture.catalog, other);
    const file = path.join(other, 'catalog.json');
    const remote = JSON.parse(readFileSync(file, 'utf8'));
    for (const row of remote.workspaces[0].categories) row.name = 'Remote ' + row.name;
    writeFileSync(file, JSON.stringify(remote));
    fixture.git(other, '-c', 'user.name=Fixture', '-c', 'user.email=test@example.invalid', 'commit', '-am', 'Rename both folders');
    fixture.git(other, 'push', 'origin', 'main');

    await page.goto(runtime.launchURL);
    await openView(page, 'Catalog sync');
    const sync = page.locator('#catalog-sync');
    await openCatalogActions(page);
    await sync.getByRole('button', { name: 'Preview download', exact: true }).click();
    const review = sync.getByRole('region', { name: 'Review planned changes' });
    const decisions = review.getByRole('combobox', { name: 'Conflict decision' });
    const resolve = review.getByRole('button', { name: 'Create resolved catalog plan' });
    await expect(decisions).toHaveCount(2);
    await expect(resolve).toBeDisabled();
    await review.getByRole('button', { name: 'Keep all local' }).click();
    await expect(decisions.first()).toHaveValue('keep-local');
    await expect(decisions.last()).toHaveValue('keep-local');
    await review.locator('.sync-conflict').filter({ hasText: 'Remote One' }).getByRole('combobox').selectOption('use-remote');
    await resolve.click();
    const apply = review.getByRole('button', { name: 'Download project catalog' });
    await expect(apply).toBeEnabled();
    const names = () => category('list').categories.map((row: { name: string }) => row.name).sort();
    expect(names()).toEqual(['Local One', 'Local Two']);
    await apply.click();
    await expect(review).toHaveCount(0);
    expect(names()).toEqual(['Local Two', 'Remote One']);
    expect(existsSync(path.join(runtime.workspaceRoot, 'Local One'))).toBe(true);
    expect(existsSync(path.join(runtime.workspaceRoot, 'Remote One'))).toBe(false);
  } finally {
    await runtime.stop();
    fixture.stop();
  }
});
