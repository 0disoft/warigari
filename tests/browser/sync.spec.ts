import { test, expect } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { binary, startRuntime } from '../support/runtime.mjs';
import { syncFixture } from '../support/sync-fixture.mjs';
import { openView, openCatalogActions } from '../support/browser-navigation';

test('manual synchronization shows connection setup alongside separate local placement', async ({ page }) => {
  const runtime = await startRuntime();
  const errors: string[] = [];
  page.on('pageerror', error => errors.push(error.message));
  try {
    await page.goto(runtime.launchURL);
    await openView(page, 'Catalog sync');
    const sync = page.locator('#catalog-sync');
    const github = sync.getByRole('region', { name: 'GitHub catalog repository', exact: true });
    await expect(github.getByText(/No catalog repository is connected/)).toBeVisible();
    await expect(github.getByRole('link', { name: 'GitHub account' })).toHaveAttribute('href', '#/github');
    await expect(sync.getByRole('region', { name: 'Local folder placement' })).toBeVisible();
    const setup = github.getByRole('form', { name: 'Catalog connection' });
    await setup.getByLabel('Catalog GitHub owner').fill('developer');
    await setup.getByLabel('Catalog repository name', { exact: true }).fill('catalog');
    await setup.getByRole('button', { name: 'Preview catalog connection' }).click();
    await expect(sync.getByRole('alert')).toContainText('select a GitHub account');
    expect(existsSync(path.join(runtime.dataDirectory, 'state.json'))).toBe(false);

    await page.evaluate(() => window.scrollTo(0, 0));
    await page.screenshot({ path: 'test-results/phase-7-sync-desktop.png', fullPage: true });
    await page.setViewportSize({ width: 390, height: 844 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    await page.screenshot({ path: 'test-results/phase-7-sync-mobile.png', fullPage: true });
    expect(errors).toEqual([]);
  } finally {
    await runtime.stop();
  }
});

test('startup downloads the catalog and presents placement for separate review', async ({ page, context }) => {
  const fixture = syncFixture();
  const run = (dataDirectory: string, ...args: string[]) => execFileSync(
    fixture.executable,
    [...args, '--non-interactive', '--json', '--yes'],
    { env: { ...process.env, ...fixture.environment, WARIGARI_DATA_DIR: dataDirectory } }
  );
  const connect = (dataDirectory: string) => {
    run(dataDirectory, 'auth', 'select', '--account', 'developer');
    run(dataDirectory, 'sync', 'connect', '--repository', 'developer/catalog');
  };
  let source: Awaited<ReturnType<typeof startRuntime>> | undefined;
  let receiver: Awaited<ReturnType<typeof startRuntime>> | undefined;
  try {
    source = await startRuntime({ ...fixture, uiArgs: ['--no-auto-sync'] });
    connect(source.dataDirectory);
    run(source.dataDirectory, 'workspace', 'create', '--name', 'Shared development', '--root', source.workspaceRoot);
    run(source.dataDirectory, 'sync', 'upload');
    receiver = await startRuntime({
      ...fixture,
      prepare: ({ dataDirectory }: { dataDirectory: string }) => connect(dataDirectory)
    });
    // Startup transfer may finish after the UI's first five-second status poll.
    await Promise.all([
      page.waitForResponse(async response => {
        if (!response.url().endsWith('/api/v1/auto-sync') || !response.ok()) return false;
        const { data } = await response.json();
        return data?.state === 'applied';
      }, { timeout: 15_000 }),
      page.goto(receiver.launchURL)
    ]);
    await openView(page, 'Catalog sync');
    const sync = page.locator('#catalog-sync');
    await expect(sync.getByText('Catalog updates were downloaded and applied.', { exact: false })).toBeVisible();
    await expect(sync.getByText('Last automatic check')).toBeVisible();
    await expect(sync.getByText('Last successful check')).toBeVisible();
    const summary = await sync.locator('.check-summary').innerText();
    await openView(page, 'Diagnostics & updates');
    await expect(page.locator('#environment .check-summary')).toHaveText(summary);
    await openView(page, 'Catalog sync');
    await expect(sync.getByText('Next scheduled check')).toBeVisible();
    await expect(sync.getByRole('heading', { name: 'Recent automatic checks' })).toBeVisible();
    const completed = sync.locator('.check-journal li').filter({ hasText: 'Changes applied' });
    await expect(completed.locator('time')).toHaveAttribute('datetime', /^\d{4}-\d{2}-\d{2}T/);
    await expect(completed.locator('code')).toHaveAttribute('title', /^[a-f0-9]{40}$/);
    const sha = (await completed.locator('code').getAttribute('title'))!;
    const remote = sync.getByRole('region', { name: 'GitHub catalog repository' });
    const commit = remote.getByRole('link', { name: sha.slice(0, 7), exact: true });
    await expect(commit).toHaveAttribute('href', 'https://github.com/developer/catalog/commit/' + sha);
    await context.grantPermissions(['clipboard-read', 'clipboard-write']);
    await remote.getByRole('button', { name: 'Copy full SHA' }).click();
    await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toBe(sha);
    const transfers = sync.getByRole('region', { name: 'Transfer history' });
    const automatic = transfers.locator('li').filter({ has: page.getByText('Automatic', { exact: true }) });
    await expect(automatic.locator('time')).toHaveAttribute('datetime', /^\d{4}-\d{2}-\d{2}T/);
    await expect(automatic.getByRole('link', { name: sha.slice(0, 7), exact: true })).toBeVisible();
    await expect(transfers.getByText('Manual', { exact: true })).toBeVisible();
    await expect(page.getByRole('status').filter({ hasText: 'Automatic catalog download complete.' })).toBeVisible();
    const placement = sync.getByRole('region', { name: 'Local folder placement' });
    await expect(page.getByRole('link', { name: 'Catalog sync', exact: true })).toHaveAccessibleDescription('1 to review');
    await expect(placement.getByRole('textbox', { name: 'Local root for Shared development' })).toHaveValue('');
    await expect(placement.getByRole('button', { name: 'Preview local root assignment' })).toBeDisabled();
    await openView(page, 'Workspaces');
    const workspaces = page.getByRole('region', { name: 'Registered workspaces', exact: true });
    await expect(workspaces.getByText('Shared development', { exact: true })).toBeVisible();
    expect(existsSync(path.join(receiver.workspaceRoot, 'Shared development'))).toBe(false);
  } finally {
    await receiver?.stop();
    await source?.stop();
    fixture.stop();
  }
});

test('the server pages pending placements and Overview opens the matching workspace', async ({ page }) => {
  let second = '';
  const runtime = await startRuntime({
    prepare({ directory, dataDirectory, workspaceRoot }) {
      const run = (...args: string[]) => JSON.parse(execFileSync(binary, [...args, '--json'], {
        encoding: 'utf8', env: { ...process.env, WARIGARI_DATA_DIR: dataDirectory }
      }));
      const importWorkspace = (index: number, name: string, root: string, folders: number[]) => {
        const workspace = `ws_00000000-0000-4000-8000-${String(index).padStart(12, '0')}`;
        const file = path.join(directory, `catalog-${index}.json`);
        writeFileSync(file, JSON.stringify({
          format: 'warigari.workspace-transfer', schemaVersion: 1,
          catalog: {
            format: 'warigari.catalog', schemaVersion: 1, workspaces: [{
              id: workspace, name, scan: { defaultExclusionsDisabled: [], ignorePatterns: [] }, repositories: [],
              categories: folders.map(folder => ({
                id: `cat_00000000-0000-4000-8000-${String(folder).padStart(12, '0')}`,
                name: `Folder ${String(folder).padStart(2, '0')}`, parentId: null
              }))
            }]
          }
        }));
        const token = run('workspace', 'import', file).data.review;
        run('workspace', 'import', file, '--expect-review', token, '--yes');
        run('workspace', 'attach', '--workspace', workspace, '--root', root, '--yes');
        return workspace;
      };
      importWorkspace(1, 'First workspace', workspaceRoot, Array.from({ length: 20 }, (_, i) => i + 1));
      const secondRoot = path.join(directory, 'second');
      mkdirSync(secondRoot);
      second = importWorkspace(2, 'Second workspace', secondRoot, [21]);
      const placements = (...args: string[]) => run('sync', 'placements', ...args).data;
      expect(placements('--summary')).toMatchObject({ summary: { pending: 21, recorded: 0 } });
      expect(placements('--page', '2').page.rows).toMatchObject([{ workspaceId: second, desiredPath: 'Folder 21' }]);
    }
  });
  try {
    await page.goto(runtime.launchURL);
    await openView(page, 'Catalog sync');
    const local = page.getByRole('region', { name: 'Local folder placement' });
    const pages = local.getByRole('navigation', { name: 'Pending placement pages' });
    const rows = local.locator('.sync-placements > li');
    await expect(rows).toHaveCount(20);
    await expect(pages.getByRole('status')).toHaveText(['Page 1 of 2', 'Page 1 of 2']);
    await rows.first().getByRole('checkbox').check();
    await pages.last().getByRole('button', { name: 'Next' }).click();
    await expect(pages.getByRole('status')).toHaveText(['Page 2 of 2', 'Page 2 of 2']);
    await expect(rows).toHaveCount(1);
    await expect(rows.first()).toContainText('Folder 21');
    await expect(local.getByRole('button', { name: 'Review selected folders only' })).toBeVisible();
    await expect(rows.first().getByRole('checkbox')).toBeDisabled();
    await local.getByRole('button', { name: 'Clear selection' }).click();
    await expect(rows.first().getByRole('checkbox')).toBeEnabled();
    await local.getByRole('button', { name: 'Select visible' }).click();
    await expect(rows.first().getByRole('checkbox')).toBeChecked();
    await local.getByRole('button', { name: 'Review selected folders only' }).click();
    const review = local.getByRole('region', { name: 'Review planned changes' });
    await expect(review).toContainText('Folder 21');
    await expect(review).not.toContainText('Folder 01');
    await local.getByRole('button', { name: 'Clear selection' }).click();
    await expect(review).toHaveCount(0);
    expect(existsSync(path.join(runtime.directory, 'second', 'Folder 21'))).toBe(false);

    const search = local.getByRole('searchbox', { name: 'Search pending placements' });
    await search.fill('Folder 20');
    await search.press('Enter');
    await expect(rows).toHaveCount(1);
    await expect(rows.first()).toContainText('Folder 20');
    await expect(pages).toHaveCount(0);
    await openView(page, 'Overview');
    await page.locator('#overview li').filter({ hasText: 'Second workspace' })
      .getByRole('link', { name: 'Review placement' }).click();
    await expect(rows.filter({ hasText: 'Folder 21' })).toBeFocused();
    await expect(pages).toHaveCount(0);
    await expect(local.getByRole('combobox', { name: 'Filter by workspace' })).toHaveValue(second);
    await expect(search).toHaveValue('');

    const category = (...args: string[]) => JSON.parse(execFileSync(
      binary, ['category', ...args, '--workspace', second, '--json'],
      { encoding: 'utf8', env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory } }
    )).data;
    category('add', '--name', 'Recorded', '--yes');
    const refresh = page.getByRole('button', { name: 'Refresh sync status' }).first();
    await refresh.click();
    const recorded = local.getByRole('checkbox', { name: /Check recorded placements/ });
    await recorded.check();
    await expect(rows.first()).toContainText('Recorded');
    const folder = category('list').categories.find((item: { name: string }) => item.name === 'Recorded');
    category('remove', folder.id, '--quarantine', '--yes');
    await refresh.click();
    await expect(recorded).toHaveCount(0);
    await expect(rows).toHaveCount(1);
    await expect(rows.first()).toContainText('Folder 21');
    await expect(local.getByRole('combobox', { name: 'Filter by workspace' })).toHaveValue(second);

    execFileSync(binary, ['workspace', 'remove', '--workspace', second, '--keep-files', '--yes', '--json'], {
      env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory }
    });
    await refresh.click();
    await expect(local.getByRole('combobox', { name: 'Filter by workspace' })).toHaveCount(0);
    await expect(rows).toHaveCount(20);
    await expect(rows.first()).toContainText('Folder 01');
  } finally {
    await runtime.stop();
  }
});

test('selected GitLab mappings travel with a catalog upload and need separate approval on the receiving device', async ({ page }) => {
  const fixture = syncFixture();
  const workspace = 'ws_00000000-0000-4000-8000-000000000025';
  const repository = 'repo_00000000-0000-4000-8000-000000000025';
  const project = 'fixture/tools/example';
  const run = (dataDirectory: string, ...args: string[]) => JSON.parse(execFileSync(
    fixture.executable, [...args, '--non-interactive', '--json'],
    { encoding: 'utf8', env: { ...process.env, ...fixture.environment, WARIGARI_DATA_DIR: dataDirectory } }
  )).data;
  const connect = (dataDirectory: string) => {
    run(dataDirectory, 'auth', 'select', '--account', 'developer', '--yes');
    run(dataDirectory, 'sync', 'connect', '--repository', 'developer/catalog', '--yes');
  };
  let source: Awaited<ReturnType<typeof startRuntime>> | undefined;
  let receiver: Awaited<ReturnType<typeof startRuntime>> | undefined;
  try {
    source = await startRuntime({
      ...fixture, uiArgs: ['--no-auto-sync'],
      prepare({ directory, dataDirectory }) {
        const file = path.join(directory, 'workspace.json');
        writeFileSync(file, JSON.stringify({
          format: 'warigari.workspace-transfer', schemaVersion: 1,
          catalog: { format: 'warigari.catalog', schemaVersion: 1, workspaces: [{
            id: workspace, name: 'GitLab workspace', scan: { defaultExclusionsDisabled: [], ignorePatterns: [] },
            categories: [], repositories: [{ id: repository, directoryName: 'example', categoryId: null, github: null }]
          }] }
        }));
        const { review } = run(dataDirectory, 'workspace', 'import', file);
        run(dataDirectory, 'workspace', 'import', file, '--expect-review', review, '--yes');
        run(dataDirectory, 'repo', 'set-gitlab', repository, '--workspace', workspace,
          '--project', project, '--expect-project=', '--yes');
        connect(dataDirectory);
        const preview = run(dataDirectory, 'sync', 'upload', '--gitlab-repository', repository, '--dry-run');
        expect(preview.gitLabMappings).toEqual([{ workspaceId: workspace, repositoryId: repository, project }]);
      }
    });
    await page.goto(source.launchURL);
    page.setDefaultTimeout(15000);
    await openView(page, 'Catalog sync');
    await openCatalogActions(page);
    await page.getByRole('button', { name: 'Preview upload', exact: true }).click();
    const share = page.getByRole('region', { name: 'Share selected GitLab mappings' });
    const select = share.getByLabel('Select repositories with a local GitLab mapping (up to 48)');
    await select.selectOption(repository);
    const apply = page.getByRole('button', { name: 'Upload project catalog', exact: true });
    await expect(apply).toBeDisabled();
    await share.getByRole('button', { name: 'Preview selected GitLab mappings' }).click();
    await expect(page.getByText(project, { exact: true })).toBeVisible();
    await apply.click();
    await expect.poll(() => {
      try { return JSON.parse(fixture.git(fixture.catalog, 'show', 'main:gitlab-mappings.json')).entries; }
      catch { return []; }
    }).toEqual([{ workspaceId: workspace, repositoryId: repository, project }]);

    receiver = await startRuntime({
      ...fixture, uiArgs: ['--no-auto-sync'],
      prepare({ dataDirectory }) {
        connect(dataDirectory);
        run(dataDirectory, 'sync', 'download', '--yes');
        expect(run(dataDirectory, 'repo', 'gitlab', repository, '--workspace', workspace).project).toBe('');
        expect(run(dataDirectory, 'workspace', 'gitlab-import', '--catalog', '--workspace', workspace).entries)
          .toMatchObject([{ repositoryId: repository, project, state: 'ready' }]);
      }
    });
    await page.goto(receiver.launchURL);
    await openView(page, 'Catalog sync');
    await page.getByText('Transfer a workspace file', { exact: true }).click();
    await page.getByText('Import GitLab mappings from the private catalog', { exact: true }).click();
    const mappings = page.getByText('Import GitLab mappings from the private catalog', { exact: true }).locator('..');
    await mappings.getByRole('button', { name: 'Preview GitLab mapping import' }).click();
    await expect(mappings.getByRole('button', { name: 'Apply selected GitLab mappings' })).toBeDisabled();
    await mappings.getByRole('checkbox', { name: /example.*fixture\/tools\/example/ }).check();
    await mappings.getByRole('button', { name: 'Apply selected GitLab mappings' }).click();
    await expect(mappings.getByText('1 mappings confirmed.')).toBeVisible();
    expect(run(receiver.dataDirectory, 'repo', 'gitlab', repository, '--workspace', workspace).project).toBe(project);
  } finally {
    await receiver?.stop();
    await source?.stop();
    fixture.stop();
  }
});

test('catalog journal shows the latest three checks and expands without running a transfer', async ({ page }) => {
  const fixture = syncFixture();
  const runtime = await startRuntime({
    ...fixture,
    prepare({ dataDirectory }) {
      const env = { ...process.env, ...fixture.environment, WARIGARI_DATA_DIR: dataDirectory };
      for (const args of [['auth', 'select', '--account', 'developer'], ['sync', 'connect', '--repository', 'developer/catalog']]) {
        execFileSync(fixture.executable, [...args, '--yes', '--json'], { env });
      }
    }
  });
  try {
    const checks = [25, 20, 15, 10].map(minute => {
      const startedAt = new Date(Date.UTC(2026, 0, 1, 12, minute)).toISOString();
      return { startedAt, finishedAt: startedAt, state: 'current', source: 'interval' };
    });
    await page.route('**/api/v1/auto-sync', async route => {
      if (route.request().headers()['x-warigari-after']) return route.continue();
      const response = await route.fetch();
      const result = await response.json();
      result.data.checks = checks.map(check => ({ ...check, instanceId: result.data.instanceId }));
      await route.fulfill({ response, json: result });
    });
    await page.goto(runtime.launchURL);
    await openView(page, 'Catalog sync');
    const journal = page.locator('.check-journal');
    const toggle = journal.getByRole('button', { name: /Recent automatic checks/ });
    await expect(journal.locator('li')).toHaveCount(3);
    await expect(journal.locator('time').last()).toHaveAttribute('datetime', checks[2].startedAt);
    await toggle.click();
    await expect(journal.locator('li')).toHaveCount(4);
    await expect(toggle).toHaveAttribute('aria-expanded', 'true');
    await toggle.click();
    await expect(journal.locator('li')).toHaveCount(3);
  } finally {
    await runtime.stop();
    fixture.stop();
  }
});

test('catalog review ignores a late plan after navigation and invalidates approval after another tab writes', async ({ page, context }) => {
  test.setTimeout(60_000);
  const fixture = syncFixture();
  const runtime = await startRuntime({
    ...fixture, uiArgs: ['--no-auto-sync'],
    prepare({ dataDirectory, workspaceRoot }) {
      const env = { ...process.env, ...fixture.environment, WARIGARI_DATA_DIR: dataDirectory };
      for (const args of [
        ['workspace', 'create', '--name', 'Initial', '--root', workspaceRoot],
        ['auth', 'select', '--account', 'developer'],
        ['sync', 'connect', '--repository', 'developer/catalog']
      ]) execFileSync(fixture.executable, [...args, '--yes', '--json'], { env });
    }
  });
  const held = Promise.withResolvers<void>();
  const ready = Promise.withResolvers<void>();
  let first = true;
  let approvals = 0;
  const other = await context.newPage();
  try {
    await page.route('**/api/v1/commands', async route => {
      const command = route.request().postDataJSON().command;
      if (command === 'plan.apply') approvals++;
      if (command !== 'sync.upload' || !first) return route.continue();
      first = false;
      const response = await route.fetch();
      ready.resolve();
      await held.promise;
      await route.fulfill({ response });
    });
    const observed = page.waitForResponse(r => r.url().endsWith('/api/v1/auto-sync') && r.ok());
    await page.goto(runtime.launchURL);
    await observed;
    await openView(page, 'Catalog sync');
    await openCatalogActions(page);
    const preview = page.getByRole('button', { name: 'Preview upload', exact: true });
    const review = page.getByRole('region', { name: 'Review planned changes' });
    await expect(preview).toBeEnabled();
    await preview.press('Enter');
    await ready.promise;
    await openView(page, 'Overview');
    await page.goBack();
    await expect(page.locator('#catalog-sync')).toBeVisible();
    held.resolve();
    await expect(preview).toBeEnabled();
    await expect(review).toHaveCount(0);

    await preview.press('Enter');
    await expect(review).toBeFocused();
    await review.getByRole('button', { name: 'Close preview' }).press('Enter');
    await expect(preview).toBeFocused();
    await preview.press('Enter');
    await expect(review).toBeVisible();

    await other.goto(runtime.result.data.url + '/#/workspaces');
    await other.getByRole('button', { name: 'Add workspace', exact: true }).click();
    await other.getByLabel('Workspace name', { exact: true }).fill('Another workspace');
    const root = path.join(runtime.directory, 'another');
    mkdirSync(root);
    await other.getByLabel('Workspace root', { exact: true }).fill(root);
    await other.getByRole('button', { name: 'Preview workspace' }).click();
    await other.getByRole('button', { name: 'Apply plan' }).click();
    await expect(other.getByText('Workspace settings saved.', { exact: true })).toBeVisible();
    await expect(review).toHaveCount(0, { timeout: 15_000 });
    await expect(page.getByText('The reviewed state changed. Open a new preview.')).toBeVisible();
    expect(approvals).toBe(0);
    await preview.press('Enter');
    const approve = review.getByRole('button', { name: 'Upload project catalog', exact: true });
    await expect(approve).toBeEnabled();
    // Two activation events before Svelte flushes the disabled attribute.
    await approve.evaluate((button: HTMLButtonElement) => { button.click(); button.click(); });
    await expect(review).toHaveCount(0, { timeout: 15_000 });
    await expect(page.getByText('Catalog upload complete.', { exact: true }).first()).toBeVisible();
    expect(approvals).toBe(1);
  } finally {
    held.resolve();
    await other.close();
    await runtime.stop();
    fixture.stop();
  }
});

test('device exclusions round-trip across placement, overview and setup without cloning', async ({ page }) => {
  const runtime = await startRuntime();
  const cli = (...args: string[]) => JSON.parse(execFileSync(binary, [...args, '--json'], {
    encoding: 'utf8', env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory }
  })).data;
  try {
    const ws = 'ws_00000000-0000-4000-8000-000000000001';
    const repo = 'repo_00000000-0000-4000-8000-000000000001';
    const file = path.join(runtime.directory, 'device.json');
    writeFileSync(file, JSON.stringify({
      format: 'warigari.workspace-transfer', schemaVersion: 1,
      catalog: { format: 'warigari.catalog', schemaVersion: 1, workspaces: [{
        id: ws, name: 'Development', scan: { defaultExclusionsDisabled: [], ignorePatterns: [] },
        categories: [], repositories: [{ id: repo, categoryId: null, directoryName: 'fairyc', github: null }]
      }] }
    }));
    const { review } = cli('workspace', 'import', file);
    cli('workspace', 'import', file, '--expect-review', review, '--yes');
    cli('workspace', 'attach', '--workspace', ws, '--root', runtime.workspaceRoot, '--yes');
    await page.goto(runtime.launchURL);
    await page.setViewportSize({ width: 390, height: 844 });
    await openView(page, 'Catalog sync');
    await page.getByRole('button', { name: 'Exclude on this device' }).click();
    const count = page.getByRole('heading', { name: 'Excluded on this device · 1' });
    await expect(count).toBeVisible();
    await expect(page.locator('.sync-placements > li')).toHaveCount(0);
    expect(cli('sync', 'placements', '--summary').summary.pending).toBe(0);
    expect(cli('sync', 'placements', '--summary', '--include-excluded').summary.pending).toBe(1);
    await openView(page, 'Overview');
    await expect(count).toBeVisible();
    await openView(page, 'Set up this computer');
    await expect(count).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    await page.getByRole('button', { name: 'Return to pending' }).click();
    await expect(count).toHaveCount(0);
    await openView(page, 'Catalog sync');
    await expect(page.locator('.sync-placements > li')).toHaveCount(1);
    expect(existsSync(path.join(runtime.workspaceRoot, 'fairyc'))).toBe(false);
  } finally {
    await runtime.stop();
  }
});
