import { test, expect, type Page } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { binary, startRuntime } from '../support/runtime.mjs';
import { syncFixture } from '../support/sync-fixture.mjs';

async function selectAccount(page: Page) {
  await page.getByRole('button', { name: 'Inspect GitHub accounts' }).click();
  await page.getByLabel('Authenticated GitHub login').fill('developer');
  await page.getByRole('button', { name: 'Select and switch account' }).click();
  await expect(page.getByText('Selected: developer', { exact: true })).toBeVisible();
}
async function connectCatalog(page: Page) {
  const panel = page.locator('#catalog-sync');
  await panel.getByText('Connect or create a private catalog repository', { exact: true }).click();
  await panel.getByLabel('Catalog GitHub owner').fill('developer');
  await panel.getByLabel('Catalog repository name', { exact: true }).fill('catalog');
  await panel.getByRole('button', { name: 'Preview catalog connection' }).click();
  await panel.getByRole('button', { name: 'Apply reviewed sync or placement plan' }).click();
  await expect(panel.getByText('Connected:', { exact: false })).toBeVisible();
}
async function transfer(page: Page, verb: 'upload' | 'download') {
  const panel = page.locator('#catalog-sync');
  const previous = await panel.getByText(`sync.${verb}: succeeded`, { exact: true }).count();
  await panel.getByRole('button', { name: `Preview catalog ${verb}`, exact: true }).click();
  await expect(
    panel.locator('.plan-preview').getByText(`sync.${verb}`, { exact: true })
  ).toBeVisible();
  await expect(
    panel.getByRole('button', { name: 'Apply reviewed sync or placement plan' })
  ).toBeVisible();
  await panel.getByRole('button', { name: 'Apply reviewed sync or placement plan' }).click();
  await expect(panel.getByText(`sync.${verb}: succeeded`, { exact: true })).toHaveCount(
    previous + 1
  );
}

test('first setup, scan, upload, second-device restore, moves, and CLI refresh share the real core', async ({
  browser,
  page
}) => {
  test.setTimeout(120_000);
  const fixture = syncFixture();
  const a = await startRuntime(fixture);
  const b = await startRuntime(fixture);
  const secondContext = await browser.newContext({ viewport: { width: 1365, height: 1050 } });
  const second = await secondContext.newPage();
  const errors: string[] = [];
  for (const p of [page, second]) p.on('pageerror', (e) => errors.push(e.message));
  try {
    mkdirSync(path.join(a.workspaceRoot, 'Personal'));
    fixture.git(a.workspaceRoot, 'clone', fixture.project, 'Personal/project');
    fixture.git(
      path.join(a.workspaceRoot, 'Personal/project'),
      'remote',
      'set-url',
      'origin',
      'https://github.com/developer/project.git'
    );
    fixture.git(a.workspaceRoot, 'clone', fixture.project, 'Personal/other');
    fixture.git(
      path.join(a.workspaceRoot, 'Personal/other'),
      'remote',
      'set-url',
      'origin',
      'https://github.com/developer/project.git'
    );
    writeFileSync(
      path.join(a.workspaceRoot, 'Personal/project', 'local-only.txt'),
      'A uncommitted content'
    );
    mkdirSync(path.join(a.workspaceRoot, 'Empty'));
    await page.goto(a.launchURL);
    await page.getByLabel('Workspace root', { exact: true }).fill(a.workspaceRoot);
    await page.getByRole('button', { name: 'Preview workspace', exact: true }).click();
    await page.getByRole('button', { name: 'Apply plan', exact: true }).click();
    await expect(page.locator('.workspace-list li')).toHaveCount(1);
    await page.getByLabel('Workspace to manage').selectOption({ label: 'Default' });
    await page.getByRole('button', { name: 'Scan folders', exact: true }).click();
    await expect(page.getByText(/Discovery complete/)).toBeVisible();
    for (const item of await page.locator('#discovery .scan-candidate input[type=checkbox]').all())
      await item.check();
    await page.getByRole('button', { name: 'Preview registration (4)', exact: true }).click();
    await page.getByRole('button', { name: 'Apply registration', exact: true }).click();
    await expect(page.locator('#projects .project-entry')).toHaveCount(4);
    await selectAccount(page);
    await connectCatalog(page);
    await transfer(page, 'upload');
    const source = JSON.parse(readFileSync(path.join(a.dataDirectory, 'state.json'), 'utf8'));
    const ws = source.catalog.workspaces[0];
    const category = ws.categories.find((c: { name: string }) => c.name === 'Personal');
    const repository = ws.repositories.find(
      (r: { directoryName: string }) => r.directoryName === 'project'
    );
    await second.goto(b.launchURL);
    await expect(
      second.getByRole('link', { name: 'Restore from another computer', exact: true })
    ).toBeVisible();
    await selectAccount(second);
    await connectCatalog(second);
    await transfer(second, 'download');
    await expect(second.getByLabel('Local root for Default')).toBeVisible();
    expect(existsSync(path.join(b.workspaceRoot, 'Personal'))).toBe(false);
    await second.getByLabel('Local root for Default').fill(b.workspaceRoot);
    await second.getByRole('button', { name: 'Preview local root assignment' }).click();
    await second.getByRole('button', { name: 'Apply reviewed sync or placement plan' }).click();
    for (const name of ['Empty', 'Personal']) {
      const row = second
        .locator('#catalog-sync .sync-row')
        .filter({ has: second.getByText(name, { exact: true }) });
      await expect(row).toBeVisible();
      await row.getByRole('button', { name: 'Preview accepted folder placement' }).click();
      await second.getByRole('button', { name: 'Apply reviewed sync or placement plan' }).click();
      await expect(row).toHaveCount(0);
    }
    await second
      .locator('#catalog-sync .sync-row')
      .filter({ has: second.getByText('Personal/project', { exact: true }) })
      .getByRole('button', { name: 'Preview this missing clone' })
      .click();
    await second.getByRole('button', { name: 'Apply reviewed sync or placement plan' }).click();
    await expect(
      second.locator('#catalog-sync').getByRole('button', { name: 'Preview this missing clone' })
    ).toHaveCount(1);
    expect(existsSync(path.join(b.workspaceRoot, 'Personal/other'))).toBe(false);
    await second.getByLabel('Workspace to manage').selectOption(ws.id);
    const git = second.locator('#git-work');
    await expect(git.locator('.git-repository')).toHaveCount(2);
    await git
      .locator('.git-repository')
      .filter({ hasText: 'Personal/other' })
      .getByRole('checkbox')
      .check();
    await git.getByLabel('Selected Git operation').selectOption('clone');
    await git.getByRole('button', { name: 'Preview selected Git work' }).click();
    await git.getByRole('button', { name: 'Apply Git plan' }).click();
    await expect(git.getByRole('heading', { name: 'Git result: succeeded' })).toBeVisible();
    expect(readFileSync(path.join(b.workspaceRoot, 'Personal/other/committed.txt'), 'utf8')).toBe(
      'shared Git content'
    );
    await expect(
      second
        .locator('#catalog-sync')
        .getByRole('heading', { name: 'Apply accepted folder structure' })
    ).toHaveCount(0);
    expect(
      readFileSync(path.join(b.workspaceRoot, 'Personal/project', 'committed.txt'), 'utf8')
    ).toBe('shared Git content');
    expect(existsSync(path.join(b.workspaceRoot, 'Personal/project', 'local-only.txt'))).toBe(
      false
    );
    await expect(second.locator('.workspace-list li')).toHaveCount(1);
    await second.getByLabel('Workspace to manage').selectOption(ws.id);
    await expect(second.locator(`[data-entity="${category.id}"] > .project-entry`)).toBeVisible();
    await expect(
      second.locator(`[data-entity="${category.id}"] > ul [data-entity="${repository.id}"]`)
    ).toBeVisible();
    writeFileSync(path.join(b.workspaceRoot, 'Personal/project', 'b-local.txt'), 'B local work');
    // Change A's category from the UI, then carry accepted placement to B.
    await page
      .locator(`[data-entity="${category.id}"] > .project-entry`)
      .getByRole('button', { name: 'Edit category', exact: true })
      .click();
    await page.getByLabel('Directory name', { exact: true }).fill('Clients');
    await page.getByRole('button', { name: 'Preview file change', exact: true }).click();
    await page.getByRole('button', { name: 'Apply file change', exact: true }).click();
    await transfer(page, 'upload');
    await transfer(second, 'download');
    await expect(
      second.locator(`[data-entity="${category.id}"] > .project-entry`).getByText('Needs review')
    ).toBeVisible();
    mkdirSync(path.join(b.workspaceRoot, 'Clients'));
    writeFileSync(path.join(b.workspaceRoot, 'Clients/occupied'), 'keep');
    const placement = second
      .locator('#catalog-sync .sync-row')
      .filter({ has: second.getByText('Clients', { exact: true }) });
    await placement.getByRole('button', { name: 'Preview accepted folder placement' }).click();
    await expect(
      second
        .locator('#catalog-sync')
        .getByText(/DESTINATION_EXISTS|PATH_CONFLICT|occupied|exists/)
        .first()
    ).toBeVisible();
    expect(readFileSync(path.join(b.workspaceRoot, 'Clients/occupied'), 'utf8')).toBe('keep');
    // Remove only this test-created obstacle, then use a fresh guarded plan.
    const { rmSync } = await import('node:fs');
    rmSync(path.join(b.workspaceRoot, 'Clients'), { recursive: true });
    await placement.getByRole('button', { name: 'Preview accepted folder placement' }).click();
    await second.getByRole('button', { name: 'Apply reviewed sync or placement plan' }).click();
    await expect
      .poll(() => existsSync(path.join(b.workspaceRoot, 'Clients/project/b-local.txt')))
      .toBe(true);
    expect(readFileSync(path.join(b.workspaceRoot, 'Clients/project/b-local.txt'), 'utf8')).toBe(
      'B local work'
    );
    await expect(
      second
        .locator(`[data-entity="${repository.id}"] > .project-entry`)
        .getByText('Clients/project', { exact: true })
    ).toBeVisible();
    // Conflicting portable edits are reviewed in the browser before B accepts A's name.
    async function renameCategory(target: Page, name: string) {
      await target
        .locator(`[data-entity="${category.id}"] > .project-entry`)
        .getByRole('button', { name: 'Edit category', exact: true })
        .click();
      await target.getByLabel('Directory name', { exact: true }).fill(name);
      await target.getByRole('button', { name: 'Preview file change', exact: true }).click();
      await target.getByRole('button', { name: 'Apply file change', exact: true }).click();
      await expect(
        target
          .locator(`[data-entity="${category.id}"] > .project-entry`)
          .getByText(name, { exact: true })
      ).toBeVisible();
    }
    await renameCategory(page, 'Alpha');
    await renameCategory(second, 'Beta');
    await transfer(page, 'upload');
    const sync = second.locator('#catalog-sync');
    await sync.getByRole('button', { name: 'Preview catalog download', exact: true }).click();
    await expect(sync.getByLabel('Conflict decision')).toBeVisible();
    await expect(
      sync.getByRole('button', { name: 'Apply reviewed sync or placement plan' })
    ).toHaveCount(0);
    await sync.getByLabel('Conflict decision').selectOption('use-remote');
    await sync.getByRole('button', { name: 'Create resolved catalog plan' }).click();
    await sync.getByRole('button', { name: 'Apply reviewed sync or placement plan' }).click();
    await expect(
      second
        .locator(`[data-entity="${category.id}"] > .project-entry`)
        .getByText('Alpha', { exact: true })
    ).toBeVisible();
    expect(existsSync(path.join(b.workspaceRoot, 'Beta/project/b-local.txt'))).toBe(true);
    const alpha = sync
      .locator('.sync-row')
      .filter({ has: second.getByText('Alpha', { exact: true }) });
    await alpha.getByRole('button', { name: 'Preview accepted folder placement' }).click();
    await sync.getByRole('button', { name: 'Apply reviewed sync or placement plan' }).click();
    await expect
      .poll(() => existsSync(path.join(b.workspaceRoot, 'Alpha/project/b-local.txt')))
      .toBe(true);
    expect(readFileSync(path.join(b.workspaceRoot, 'Alpha/project/b-local.txt'), 'utf8')).toBe(
      'B local work'
    );
    // CLI mutations use the packaged core, and one global refresh updates every panel.
    execFileSync(
      binary,
      ['category', 'add', '--workspace', ws.id, '--name', 'From CLI', '--yes', '--json'],
      { env: { ...process.env, WARIGARI_DATA_DIR: b.dataDirectory } }
    );
    await second.getByRole('button', { name: 'Refresh workbench', exact: true }).click();
    await expect(
      second.locator('#projects .project-entry').getByText('From CLI', { exact: true })
    ).toBeVisible();
    await second.getByLabel('Find in project tree').fill('Alpha/project');
    await expect(second.locator('#projects .project-entry')).toHaveCount(2);
    await second.getByLabel('Find in project tree').fill('');
    await second.getByRole('button', { name: 'Collapse Alpha', exact: true }).click();
    await expect(second.locator(`[data-entity="${repository.id}"]`)).toHaveCount(0);
    await second.getByRole('button', { name: 'Expand Alpha', exact: true }).click();
    await expect(second.locator(`[data-entity="${repository.id}"]`)).toBeVisible();
    await second.getByLabel('Show only items needing placement or identity review').check();
    await expect(second.locator('#projects .project-entry')).toHaveCount(0);
    await second.getByLabel('Show only items needing placement or identity review').uncheck();
    await second.getByRole('link', { name: 'Projects', exact: true }).click();
    await expect(second.getByRole('link', { name: 'Projects', exact: true })).toHaveAttribute(
      'aria-current',
      'location'
    );
    await second.screenshot({ path: 'test-results/phase-8-restored-desktop.png', fullPage: true });
    await second.setViewportSize({ width: 390, height: 844 });
    await expect(second.getByRole('navigation', { name: 'Main navigation' })).toBeVisible();
    expect(await second.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
      true
    );
    await second.screenshot({ path: 'test-results/phase-8-restored-mobile.png', fullPage: true });
    await expect(second.getByRole('heading', { name: 'Version and update status' })).toBeVisible();
    await expect(second.getByText(/Update availability: not checked/)).toBeVisible();
    expect(errors).toEqual([]);
  } finally {
    await secondContext.close();
    await a.stop();
    await b.stop();
    fixture.stop();
  }
});
