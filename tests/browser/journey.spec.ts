import { test, expect, type Locator, type Page } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, rmdirSync, unlinkSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { binary, startRuntime } from '../support/runtime.mjs';
import { syncFixture } from '../support/sync-fixture.mjs';
import { openView, openCatalogActions } from '../support/browser-navigation';

async function selectAccount(page: Page) {
  await openView(page, 'GitHub account');
  const account = page.getByRole('region', { name: 'Authenticated accounts' })
    .getByRole('listitem').filter({ hasText: 'developer' });
  await account.getByRole('button', { name: 'Use this account (developer)' }).click();
  await expect(account.getByText('Selected', { exact: true })).toBeVisible();
}
async function connectCatalog(page: Page) {
  await openView(page, 'Catalog sync');
  const panel = page.locator('#catalog-sync');
  await panel.getByLabel('Catalog GitHub owner').fill('developer');
  await panel.getByLabel('Catalog repository name', { exact: true }).fill('catalog');
  await panel.getByRole('button', { name: 'Preview catalog connection' }).click();
  await panel.getByRole('button', { name: 'Save catalog connection' }).click();
  await expect(panel.getByText('Connected', { exact: true })).toBeVisible();
  await openCatalogActions(page);
  await panel.getByRole('button', { name: 'Change connection' }).click();
  await expect(panel.getByLabel('Catalog repository name')).toHaveValue('catalog');
  await panel.getByRole('button', { name: 'Cancel changes' }).click();
  await expect(panel.getByRole('form', { name: 'Catalog connection' })).toHaveCount(0);
}
async function transfer(
  page: Page, verb: 'upload' | 'download', checkPreview?: (review: Locator) => Promise<void>
) {
  await openView(page, 'Catalog sync');
  const panel = page.locator('#catalog-sync');
  const title = `Catalog ${verb}`;
  const github = panel.getByRole('region', { name: 'GitHub catalog repository', exact: true });
  const history = panel.getByRole('region', { name: 'Transfer history' });
  const accepted = history.getByRole('listitem').filter({ hasText: title }).getByText('Catalog accepted');
  const previous = await accepted.count();
  await openCatalogActions(page);
  await github.getByRole('button', { name: `Preview ${verb}`, exact: true }).click();
  const review = github.getByRole('region', { name: 'Review planned changes' });
  await expect(review.getByRole('heading', { name: title, exact: true })).toBeVisible();
  await checkPreview?.(review);
  await review.getByRole('button', { name: verb === 'upload' ? 'Upload project catalog' : 'Download project catalog' }).click();
  await expect(accepted).toHaveCount(previous + 1, { timeout: 15_000 });
}

test('catalog auto-upload is opt-in and sends changes after the quiet period', async ({ page }) => {
  test.setTimeout(150_000);
  const fixture = syncFixture();
  const runtime = await startRuntime(fixture);
  const cli = (...args: string[]) => JSON.parse(execFileSync(binary, [...args, '--yes', '--json', '--non-interactive'], {
    encoding: 'utf8', env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory }
  }));
  const automaticStatus = () => JSON.parse(execFileSync(binary, ['sync', 'automatic-status', '--json'], {
    encoding: 'utf8', env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory }
  })).data;
  const remoteHead = () => fixture.git(fixture.catalog, 'rev-parse', 'refs/heads/main');
  try {
    const { workspaceId } = cli('workspace', 'create', '--name', 'Development', '--root', runtime.workspaceRoot).data.receipt;
    await page.goto(runtime.launchURL);
    await selectAccount(page);
    await connectCatalog(page);
    const option = page.getByRole('checkbox', { name: 'Automatically upload catalog changes' });
    await expect(option).toBeVisible({ timeout: 10_000 });
    await expect(option).not.toBeChecked();

    await transfer(page, 'upload');
    const original = remoteHead();
    await option.click();
    await expect(option).toBeChecked();
    cli('category', 'add', '--name', 'Automatic upload fixture', '--workspace', workspaceId);
    await expect(page.getByText('Catalog changes are waiting to be uploaded.')).toBeVisible({ timeout: 12_000 });
    const scheduled = automaticStatus();
    expect(scheduled).toMatchObject({ availability: 'live', upload: { state: 'waiting', enabled: true } });
    await expect(page.locator('.sync-auto-upload time')).toHaveAttribute('datetime', scheduled.upload.nextAttemptAt);
    expect(remoteHead()).toBe(original);
    await expect(page.getByText('Automatically uploaded catalog commit')).toBeVisible({ timeout: 85_000 });
    expect(remoteHead()).not.toBe(original);
    expect(automaticStatus().upload).toMatchObject({ state: 'uploaded', commit: remoteHead() });
    expect(fixture.git(fixture.catalog, 'show', 'HEAD:catalog.json')).toContain('Automatic upload fixture');
    await page.reload();
    await expect(option).toBeChecked({ timeout: 12_000 });
    await option.click();
    await expect(option).not.toBeChecked();
  } finally {
    await runtime.stop();
    fixture.stop();
  }
});

test('catalog previews explain an empty workspace, and upload shows portable paths and remotes', async ({ page }) => {
  const fixture = syncFixture();
  const runtime = await startRuntime(fixture);
  try {
    execFileSync(binary, [
      'workspace', 'create', '--name', 'Development', '--root', runtime.workspaceRoot,
      '--yes', '--json', '--non-interactive'
    ], { env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory } });
    await page.goto(runtime.launchURL);
    await selectAccount(page);
    await connectCatalog(page);

    const review = page.getByRole('region', { name: 'Review planned changes' });
    await openCatalogActions(page);
    const preview = page.getByRole('button', { name: 'Preview upload', exact: true });
    await preview.click();
    await expect(review.getByText('Development: 0 categories, 0 repositories')).toBeVisible();
    await expect(review.getByText(/No projects are registered.*scan exclusion settings/)).toBeVisible();
    await expect(review.locator('pre')).toHaveCount(0);
    await page.getByRole('combobox', { name: 'Language', exact: true }).selectOption('ko');
    await expect(page.getByText('등록된 프로젝트가 없습니다. 작업공간 ID와 이름, 스캔 제외 설정이 전송됩니다.')).toBeVisible();
    const commands = '**/api/v1/commands';
    const upload = Promise.withResolvers<void>();
    await page.route(commands, async route => {
      if (route.request().postDataJSON().command === 'plan.apply') await upload.promise;
      await route.continue();
    });
    try {
      const koreanReview = page.getByRole('region', { name: '변경 계획 검토' });
      await koreanReview.getByRole('button', { name: '프로젝트 목록 올리기' }).click();
      await expect(page.getByRole('status').filter({ hasText: '목록 업로드 중…' })).toBeVisible();
      await page.getByRole('combobox', { name: '언어', exact: true }).selectOption('en');
      await openView(page, 'Overview');
      await expect(page.getByRole('status').filter({ hasText: 'Catalog upload in progress…' })).toBeVisible();
    } finally {
      upload.resolve();
    }
    const completed = page.getByRole('status').filter({ hasText: 'Catalog upload complete.' });
    await expect(completed).toBeVisible();
    await page.getByRole('button', { name: 'Dismiss Catalog upload notification' }).click();
    await expect(completed).toHaveCount(0);
    await page.unroute(commands);
    await openView(page, 'Catalog sync');
    await openCatalogActions(page);
    await page.getByRole('button', { name: 'Preview download', exact: true }).click();
    await expect(review.locator('.catalog-changes').getByText('0', { exact: true })).toHaveCount(4);
    await review.getByText('Show full catalog', { exact: true }).click();
    await expect(review.getByText(/This workspace has no projects.*scan exclusion settings/)).toBeVisible();
    await expect(review.locator('pre')).toHaveCount(0);
    await review.getByRole('button', { name: 'Download project catalog' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Catalog download complete.' })).toBeVisible();

    mkdirSync(path.join(runtime.workspaceRoot, 'Personal', 'Tools'), { recursive: true });
    mkdirSync(path.join(runtime.workspaceRoot, 'Empty'));
    fixture.git(runtime.workspaceRoot, 'clone', fixture.project, 'Personal/Tools/my-copy');
    fixture.git(path.join(runtime.workspaceRoot, 'Personal', 'Tools', 'my-copy'),
      'remote', 'set-url', 'origin', 'https://github.com/developer/project.git');
    fixture.git(runtime.workspaceRoot, 'init', '--template=', 'Personal/notes');
    fixture.git(runtime.workspaceRoot, 'init', '--template=', 'local-repo');
    await openView(page, 'Projects');
    await page.getByRole('button', { name: 'Scan folders', exact: true }).click();
    await page.getByRole('button', { name: 'Start scan', exact: true }).click();
    await expect(page.getByText(/Discovery complete/)).toBeVisible();
    for (const item of await page.locator('#discovery .scan-candidate input[type=checkbox]').all())
      await item.check();
    await page.getByRole('button', { name: 'Preview registration (6)', exact: true }).click();
    await page.getByRole('button', { name: 'Apply registration', exact: true }).click();
    await expect(page.locator('#projects .project-entry')).toHaveCount(6);
    const tree = page.getByRole('table', { name: 'Project hierarchy' });
    const personalRows = tree.locator('[data-path="Personal"], [data-path^="Personal/"]');
    const personalOrder = () => personalRows
      .evaluateAll(rows => rows.map(row => row.getAttribute('data-path')));
    const copy = tree.getByRole('checkbox', { name: 'Select repository Personal/Tools/my-copy' });
    const local = tree.getByRole('checkbox', { name: 'Select repository local-repo' });
    const labelStart = (folderPath: string) => tree.locator('[data-path="' + folderPath + '"] .project-title')
      .evaluate(label => label.getBoundingClientRect().left);
    const parentStart = await labelStart('Personal');
    const subfolderStart = await labelStart('Personal/Tools');
    expect(subfolderStart).toBeGreaterThan(parentStart);
    expect(Math.abs(await labelStart('Personal/notes') - subfolderStart)).toBeLessThan(1);
    expect(await personalOrder()).toEqual([
      'Personal', 'Personal/notes', 'Personal/Tools', 'Personal/Tools/my-copy'
    ]);
    const collapseAll = page.getByRole('button', { name: 'Collapse all folders', exact: true });
    const expandAll = page.getByRole('button', { name: 'Expand all folders', exact: true });
    await expect(expandAll).toBeDisabled();
    await collapseAll.click();
    await expect(personalRows).toHaveCount(1);
    await expect(collapseAll).toBeDisabled();
    await expandAll.click();
    await expect(copy).toBeVisible();
    await expect(tree.getByRole('button', { name: 'Collapse Tools' })).toHaveAttribute('aria-expanded', 'true');
    await tree.getByRole('button', { name: 'Collapse Tools' }).press('Enter');
    await expect(tree.getByRole('button', { name: 'Expand Tools' })).toHaveAttribute('aria-expanded', 'false');
    await expect(copy).toHaveCount(0);
    expect(await personalOrder()).toEqual(['Personal', 'Personal/notes', 'Personal/Tools']);
    await expect(local).toBeVisible();
    await expect(collapseAll).toBeEnabled();
    await expandAll.click();
    await expect(copy).toBeVisible();
    await copy.check();
    await local.check();
    await tree.getByRole('button', { name: 'Collapse Personal' }).click();
    await expect(personalRows).toHaveCount(1);
    expect(Math.abs(await labelStart('local-repo') - await labelStart('Personal'))).toBeLessThan(1);
    await expect(local).toBeChecked();
    await expect(tree.getByRole('checkbox', { name: 'Select all visible repositories' })).toBeChecked();
    await tree.getByRole('button', { name: 'Expand Personal' }).click();
    await expect(copy).toBeChecked();
    await expect(local).toBeChecked();

    await tree.getByRole('button', { name: 'Collapse Tools' }).click();
    await tree.getByRole('button', { name: 'Collapse Personal' }).click();
    const search = page.getByRole('searchbox', { name: 'Search projects' });
    await search.fill('my-copy');
    await expect(copy).toBeVisible();
    await expect(local).toHaveCount(0);
    await tree.getByRole('button', { name: 'Collapse Personal' }).click();
    await expect(copy).toHaveCount(0);
    await search.fill('my-cop');
    await expect(copy).toBeVisible();
    await search.clear();
    await expect(tree.getByRole('button', { name: 'Expand Personal' })).toBeVisible();
    await tree.getByRole('button', { name: 'Expand Personal' }).click();
    await expect(tree.getByRole('button', { name: 'Expand Tools' })).toBeVisible();
    await expect(copy).toHaveCount(0);
    await tree.getByRole('button', { name: 'Expand Tools' }).click();
    const hideArchived = page.getByRole('checkbox', { name: 'Hide archived repositories' });
    await expect(hideArchived).not.toBeChecked();
    await expect(copy).toBeVisible();
    await copy.check();
    await page.route('**/api/v1/repository-archives?*', route => route.abort(), { times: 1 });
    await hideArchived.check();
    await expect(page.getByText('Could not check archive status on GitHub.')).toBeVisible();
    await expect(copy).toBeVisible();
    await page.getByRole('button', { name: 'Retry archive check' }).click();
    await expect(page.getByText('Archived repositories hidden (1)')).toBeVisible();
    await expect(copy).toHaveCount(0);
    await expect(local).toBeVisible();
    await tree.getByRole('checkbox', { name: 'Select all visible repositories' }).check();
    await expect(local).toBeChecked();
    await expect(copy).toHaveCount(0);
    await hideArchived.uncheck();
    await expect(copy).toBeVisible();
    await expect(copy).toBeChecked();
    await openView(page, 'Catalog sync');
    await preview.click();
    const nested = review.locator('.catalog-group').filter({
      has: page.getByText('Personal/Tools', { exact: true })
    });
    const root = review.locator('.catalog-group').filter({
      has: page.getByText('Workspace root', { exact: true })
    });
    await expect(nested.getByRole('listitem')).toContainText('my-copy');
    await expect(nested.getByRole('listitem')).toContainText('github.com/developer/project');
    await expect(root.getByRole('listitem')).toContainText('local-repo');
    await expect(root.getByRole('listitem')).toContainText('No GitHub remote');
    await expect(review.getByText('Empty', { exact: true })).toBeVisible();
    await expect(review.locator('pre')).toHaveCount(0);
    await page.setViewportSize({ width: 390, height: 844 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  } finally {
    await runtime.stop();
    fixture.stop();
  }
});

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
    await page.getByRole('link', { name: 'Set up a workspace', exact: true }).click();
    await page.getByLabel('Workspace root', { exact: true }).fill(a.workspaceRoot);
    await page.getByRole('button', { name: 'Preview workspace', exact: true }).click();
    await page.getByRole('button', { name: 'Apply plan', exact: true }).click();
    await expect(page.locator('.workspace-list li')).toHaveCount(1);
    await openView(page, 'Projects');
    await page.getByLabel('Workspace to manage').selectOption({ label: 'Default' });
    await page.getByRole('button', { name: 'Scan folders', exact: true }).click();
    await page.getByRole('button', { name: 'Start scan', exact: true }).click();
    await expect(page.getByText(/Discovery complete/)).toBeVisible();
    for (const item of await page.locator('#discovery .scan-candidate input[type=checkbox]').all())
      await item.check();
    await page.getByRole('button', { name: 'Preview registration (4)', exact: true }).click();
    await page.getByRole('button', { name: 'Apply registration', exact: true }).click();
    await expect(page.locator('#projects .project-entry')).toHaveCount(4);
    const sourceProject = page.locator('.project-entry[data-path="Personal/project"]');
    await sourceProject.getByRole('button', { name: 'Edit repository', exact: true }).click();
    await page.getByLabel('Tags (optional)', { exact: true }).fill('cli, oss');
    await page.getByLabel('One-line description (optional)', { exact: true }).fill('Developer workspace tool');
    await page.getByRole('button', { name: 'Save project details', exact: true }).click();
    await expect(sourceProject.getByText('Developer workspace tool', { exact: true })).toBeVisible();
    const otherProject = page.locator('.project-entry[data-path="Personal/other"]');
    await otherProject.getByRole('button', { name: 'Edit repository', exact: true }).click();
    await page.getByLabel('Tags (optional)', { exact: true }).fill('client, oss');
    await page.getByRole('button', { name: 'Save project details', exact: true }).click();
    await expect(otherProject.getByText('client', { exact: true })).toBeVisible();
    const desktop = page.viewportSize()!;
    for (const viewport of [desktop, { width: 390, height: 844 }]) {
      await page.setViewportSize(viewport);
      const offsets = await sourceProject.evaluate(row => {
        const center = (root: ParentNode, selector: string) => {
          const box = root.querySelector(selector)!.getBoundingClientRect();
          return box.top + box.height / 2;
        };
        const header = row.closest('table')!.tHead!;
        const filters = row.closest('#projects')!.querySelector('.project-checkbox')!;
        const title = center(row, '.project-title');
        return {
          filter: center(filters, 'input') - center(filters, 'span'),
          header: center(header, 'input') - center(header, '.project-title'),
          repository: center(row, 'input') - title,
          icon: center(row, '.row-leading svg') - title
        };
      });
      for (const [control, offset] of Object.entries(offsets)) {
        expect(Math.abs(offset), `${control} center at ${viewport.width}px`).toBeLessThan(1);
      }
    }
    await page.setViewportSize(desktop);
    const otherSelection = page.getByRole('checkbox', { name: 'Select repository Personal/other' });
    await otherSelection.check();
    const tagFilter = page.getByRole('combobox', { name: 'Filter by tag', exact: true });
    await expect(tagFilter.getByRole('option')).toHaveText(['All tags', 'oss (2)']);
    await tagFilter.selectOption('oss');
    await expect(otherSelection).toBeChecked();
    await tagFilter.selectOption('');
    const searchTags = page.getByRole('searchbox', { name: 'Search projects' });
    await searchTags.fill('cli');
    await expect(tagFilter.getByRole('option')).toHaveText(['All tags', 'cli (1)', 'client (1)', 'oss (2)']);
    await expect(otherProject).toBeVisible();
    await tagFilter.selectOption('cli');
    await searchTags.clear();
    await expect(page.locator('#projects .project-entry')).toHaveCount(2);
    await expect(sourceProject).toBeVisible();
    await expect(otherProject).toHaveCount(0);
    await expect(tagFilter).toHaveValue('cli');
    await expect(page.getByRole('status').filter({ hasText: 'Selected repositories · 0 shown · 1 hidden' })).toBeVisible();
    const visibleSelection = page.getByRole('checkbox', { name: 'Select all visible repositories' });
    await visibleSelection.check();
    await expect(page.getByRole('status').filter({ hasText: 'Selected repositories · 1 shown · 1 hidden' })).toBeVisible();
    await visibleSelection.uncheck();
    await expect(page.getByRole('status').filter({ hasText: 'Selected repositories · 0 shown · 1 hidden' })).toBeVisible();
    await page.getByRole('button', { name: 'Preview selected Git work' }).click();
    const gitReview = page.getByRole('region', { name: 'Review Git work' });
    await expect(gitReview.getByRole('listitem')).toHaveCount(1);
    await expect(gitReview.getByText('Personal/other', { exact: true })).toBeVisible();
    await page.getByRole('button', { name: 'Clear project selection' }).click();
    await expect(gitReview).toHaveCount(0);
    await tagFilter.selectOption('');
    await expect(otherSelection).not.toBeChecked();
    await page.getByRole('button', { name: 'Collapse Personal' }).click();
    await tagFilter.selectOption('oss');
    await expect(sourceProject).toBeVisible();
    await tagFilter.selectOption('');
    await expect(sourceProject).toHaveCount(0);
    await page.getByRole('button', { name: 'Expand Personal' }).click();
    expect(readFileSync(path.join(a.workspaceRoot, 'Personal/project', 'local-only.txt'), 'utf8')).toBe('A uncommitted content');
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
    await second.getByRole('link', { name: 'Restore from another computer', exact: true }).click();
    const restore = second.getByRole('region', { name: 'Restore from another computer' });
    await expect(restore.getByRole('heading', { name: 'Sign in to GitHub', exact: true })).toBeVisible();
    await restore.getByRole('button', { name: 'Continue as developer' }).click();
    await expect(restore.getByRole('heading', { name: 'Connect a catalog' })).toBeFocused();
    await restore.getByRole('button', { name: 'Find private repositories' }).click();
    await restore.getByLabel('Filter private repositories').fill('catalog');
    const repositories = restore.getByLabel('Choose a private repository');
    await expect(repositories.locator('option')).toHaveCount(2);
    await repositories.selectOption('developer/catalog');
    await expect(restore.getByLabel('Catalog GitHub owner')).toHaveValue('developer');
    await expect(restore.getByLabel('Catalog repository name', { exact: true })).toHaveValue('catalog');
    const branch = restore.getByLabel('Catalog branch', { exact: true });
    await expect(branch).toHaveAttribute('list', 'catalog-branch-options');
    await expect(restore.locator('datalist option[value="layout/backup"]')).toHaveCount(1);
    await expect(branch).toHaveValue('main');
    await restore.getByRole('button', { name: 'Preview catalog connection' }).click();
    await restore.getByRole('button', { name: 'Save catalog connection' }).click();
    await expect(restore.getByRole('heading', { name: 'Download the project catalog' })).toBeVisible();
    await restore.getByRole('link', { name: 'Open catalog sync' }).click();
    await openView(second, 'Workspaces');
    await second.getByRole('link', { name: 'Restore from another computer' }).click();
    await expect(restore.getByRole('heading', { name: 'Download the project catalog' })).toBeVisible();
    const restoreViewport = second.viewportSize()!;
    await second.setViewportSize({ width: restoreViewport.width, height: 706 });
    await restore.getByRole('button', { name: 'Preview download', exact: true }).click();
    const review = restore.getByRole('region', { name: 'Review planned changes' });
    await expect(review.getByRole('heading', { name: 'Catalog download', exact: true })).toBeVisible();
    const counts = review.locator('dl[aria-label="Catalog changes"]');
    await expect(counts.locator('div').filter({ hasText: 'Added' }).locator('dd')).toHaveText('5');
    await expect(counts.locator('div').filter({ hasText: 'Changed' }).locator('dd')).toHaveText('0');
    await expect(counts.locator('div').filter({ hasText: 'Removed' }).locator('dd')).toHaveText('0');
    await expect(counts.locator('div').filter({ hasText: 'Conflicts' }).locator('dd')).toHaveText('0');
    const fullCatalog = review.locator('details').filter({ hasText: 'Show full catalog' });
    await expect(fullCatalog).not.toHaveAttribute('open', '');
    await expect(review.getByRole('button', { name: 'Download project catalog' })).toBeInViewport();
    await second.setViewportSize(restoreViewport);
    await fullCatalog.locator('summary').click();
    const personal = review.locator('.catalog-group').filter({
      has: second.getByText('Personal', { exact: true })
    });
    const project = personal.getByRole('listitem').filter({
      has: second.getByText('project', { exact: true })
    });
    await expect(project.getByText('github.com/developer/project', { exact: true })).toBeVisible();
    await expect(project.getByText('Developer workspace tool', { exact: true })).toBeVisible();
    await expect(project.getByText('oss', { exact: true })).toBeVisible();
    await expect(review.getByText('Empty', { exact: true })).toBeVisible();
    await expect(review.locator('pre')).toHaveCount(0);
    await review.getByRole('button', { name: 'Download project catalog' }).click();
    await expect(restore.getByRole('heading', { name: 'Connect local folders' })).toBeFocused();
    await openView(second, 'Workspaces');
    const downloaded = second.getByRole('region', { name: 'Registered workspaces' });
    await expect(downloaded.getByText('Root unassigned')).toBeVisible();
    await expect(downloaded.getByRole('button', { name: 'Use as default' })).toHaveCount(0);
    await expect(downloaded.getByRole('link', { name: 'Assign local root' })).toBeVisible();
    await openView(second, 'Overview');
    const overview = second.locator('#overview');
    await expect(overview.getByRole('heading', { name: 'Items to review' })).toBeVisible();
    await expect(overview.getByText('Root unassigned', { exact: true })).toBeVisible();
    await expect(overview.getByRole('link', { name: 'Open projects' })).toHaveCount(0);
    await overview.getByRole('link', { name: 'Assign local root' }).click();
    await expect(second.getByLabel('Local root for Default')).toBeFocused();
    expect(existsSync(path.join(b.workspaceRoot, 'Personal'))).toBe(false);
    await openView(second, 'Workspaces');
    await second.getByRole('link', { name: 'Restore from another computer' }).click();
    await restore.getByLabel('Local root for Default').fill(b.workspaceRoot);
    await restore.getByRole('button', { name: 'Preview local root assignment' }).click();
    await restore.getByRole('button', { name: 'Connect this local folder' }).click();
    await expect(restore.getByRole('heading', { name: 'Catalog restored' })).toBeVisible();
    await second.reload();
    await expect(restore.getByRole('heading', { name: 'Catalog restored' })).toBeVisible();
    await openView(second, 'Overview');
    await expect(overview.getByText('4 awaiting placement', { exact: true })).toBeVisible();
    await overview.getByRole('link', { name: 'Review placement' }).click();
    const firstPlacement = second.locator('#catalog-sync .sync-row')
      .filter({ has: second.getByText('Empty', { exact: true }) });
    await expect(firstPlacement).toBeFocused();
    const localPlacement = second.getByRole('region', { name: 'Local folder placement', exact: true });
    const placementSearch = localPlacement.getByRole('searchbox', { name: 'Search pending placements' });
    const placementType = localPlacement.getByRole('combobox', { name: 'Placement type' });
    await expect(localPlacement.getByText('4 of 4 pending items', { exact: true })).toBeVisible();
    const widePlacement = second.viewportSize()!;
    await second.setViewportSize({ width: 390, height: 844 });
    expect(await placementSearch.evaluate(input => {
      const searchForm = input.closest('form')!;
      return searchForm.scrollWidth <= searchForm.clientWidth;
    })).toBe(true);
    await second.setViewportSize(widePlacement);
    await placementType.selectOption('repo.clone');
    await expect(localPlacement.getByRole('button', { name: 'Preview clone' })).toHaveCount(2);
    await expect(localPlacement.getByRole('button', { name: 'Preview folder placement' })).toHaveCount(0);
    await placementSearch.fill('missing repository');
    await placementSearch.press('Enter');
    await expect(localPlacement.getByText('No placements match the current search and filter.')).toBeVisible();
    await openView(second, 'Overview');
    await overview.getByRole('link', { name: 'Review placement' }).click();
    await expect(firstPlacement).toBeFocused();
    await expect(placementType).toHaveValue('');
    await expect(placementSearch).toHaveValue('');
    await localPlacement.getByRole('checkbox', { name: 'Select pending folder Empty', exact: true }).check();
    const personalSelection = localPlacement.getByRole('checkbox', { name: 'Select pending folder Personal', exact: true });
    await personalSelection.check();
    await localPlacement.getByRole('checkbox', { name: 'Select pending repository Personal/project', exact: true }).check();
    await localPlacement.getByRole('checkbox', { name: 'Select pending repository Personal/other', exact: true }).check();
    await expect(localPlacement.getByRole('status').filter({ hasText: 'Selected folders 2 · repositories 2' })).toBeVisible();
    await localPlacement.getByRole('button', { name: 'Review selected folders only' }).click();
    const batchReview = localPlacement.getByRole('region', { name: 'Review planned changes' });
    await expect(batchReview.getByText('Folders to create')).toBeVisible();
    await expect(batchReview.getByRole('listitem')).toHaveText(['Empty', 'Personal']);

    await personalSelection.uncheck();
    await localPlacement.getByRole('button', { name: 'Review selected folders only' }).click();
    await expect(batchReview.getByRole('listitem')).toHaveText(['Empty']);
    await batchReview.getByRole('button', { name: 'Apply folder placement' }).click();
    await expect(firstPlacement).toHaveCount(0);
    expect(existsSync(path.join(b.workspaceRoot, 'Personal'))).toBe(false);
    await placementType.selectOption('category.place');
    await expect(localPlacement.getByRole('status').filter({ hasText: 'Selected folders 0 · repositories 2' })).toBeVisible();
    await localPlacement.getByRole('button', { name: 'Review selected repositories to clone' }).click();
    await expect(batchReview.getByText('Personal/project', { exact: true })).toBeVisible();
    await expect(batchReview.getByText('Personal/other', { exact: true })).toBeVisible();
    await expect(batchReview.getByText('Personal', { exact: true })).toHaveCount(1);
    await expect(batchReview.getByRole('button', { name: 'Clone 2 repositories' })).toBeEnabled();
    expect(existsSync(path.join(b.workspaceRoot, 'Personal'))).toBe(false);
    await localPlacement.getByRole('button', { name: 'Clear selection', exact: true }).click();
    await placementType.selectOption('repo.clone');
    await placementSearch.fill('PERSONAL\\PROJECT');
    await localPlacement.getByRole('button', { name: 'Search', exact: true }).click();
    await expect(localPlacement.getByText('1 of 3 pending items', { exact: true })).toBeVisible();
    await expect(localPlacement.getByText('Personal/other', { exact: true })).toHaveCount(0);
    const pendingClone = second.locator('#catalog-sync .sync-row')
      .filter({ has: second.getByText('Personal/project', { exact: true }) });
    const occupiedParent = path.join(b.workspaceRoot, 'Personal');
    const existingContent = path.join(occupiedParent, 'keep.txt');
    mkdirSync(occupiedParent);
    writeFileSync(existingContent, 'current local files');
    const cloneOpener = pendingClone.getByRole('button', { name: 'Preview clone' });
    const rowReview = pendingClone.getByRole('region', { name: 'Review planned changes' });
    await cloneOpener.click();
    await expect(rowReview).toBeFocused();
    await rowReview.getByRole('button', { name: 'Close preview' }).click();
    await expect(rowReview).toHaveCount(0);
    await expect(cloneOpener).toBeFocused();
    await cloneOpener.click();
    await expect(rowReview).toBeFocused({ timeout: 15000 });
    await expect(pendingClone.getByRole('button', { name: 'Clone 1 repository' })).toBeDisabled();
    await expect(pendingClone.getByText(path.join(occupiedParent, 'project'), { exact: true })).toBeVisible();
    expect(readFileSync(existingContent, 'utf8')).toBe('current local files');
    await pendingClone.getByRole('button', { name: 'Review the existing parent folder' }).click();
    await expect(pendingClone.getByText(occupiedParent, { exact: true })).toBeVisible();
    await second.getByRole('combobox', { name: 'Language', exact: true }).selectOption('ko');
    await expect(pendingClone.getByText('폴더 확인 및 연결', { exact: true })).toBeVisible();
    await expect(pendingClone.locator('.sync-json')).toBeHidden();
    await pendingClone.getByText('기술 정보 보기 (JSON)', { exact: true }).click();
    await expect(pendingClone.locator('.sync-json')).toBeVisible();
    await second.getByRole('combobox', { name: '언어', exact: true }).selectOption('en');
    await pendingClone.getByRole('button', { name: 'Connect the verified folder' }).click();
    await expect(pendingClone.getByRole('button', { name: 'Clone 1 repository' })).toBeEnabled();
    expect(readFileSync(existingContent, 'utf8')).toBe('current local files');
    const occupiedTarget = path.join(occupiedParent, 'project');
    const existingTargetContent = path.join(occupiedTarget, 'keep.txt');
    mkdirSync(occupiedTarget);
    writeFileSync(existingTargetContent, 'existing target contents');
    await rowReview.getByRole('button', { name: 'Close preview' }).click();
    await expect(rowReview).toHaveCount(0);
    await expect(cloneOpener).toBeEnabled();
    await cloneOpener.click();
    await expect(rowReview).toBeFocused();
    await expect(pendingClone.getByRole('button', { name: 'Clone 1 repository' })).toBeDisabled();
    await pendingClone.getByRole('button', { name: 'Choose a different clone location' }).click();
    await pendingClone.getByLabel('New directory name').fill('project-alternate');
    await pendingClone.getByRole('button', { name: 'Preview new clone location' }).click();
    await expect(pendingClone.getByText(path.join(occupiedParent, 'project-alternate'), { exact: true })).toBeVisible();
    await pendingClone.getByRole('button', { name: 'Save catalog placement' }).click();
    const alternate = localPlacement.locator('.sync-row').filter({
      has: second.getByText('Personal/project-alternate', { exact: true })
    });
    await expect(alternate.getByRole('button', { name: 'Clone 1 repository' })).toBeEnabled();
    expect(readFileSync(existingTargetContent, 'utf8')).toBe('existing target contents');
    expect(existsSync(path.join(occupiedParent, 'project-alternate'))).toBe(false);
    unlinkSync(existingTargetContent);
    rmdirSync(occupiedTarget);
    execFileSync(binary, [
      'repo', 'edit', repository.id, '--workspace', ws.id,
      '--category', category.id, '--name', 'project', '--unplaced-only', '--yes', '--json'
    ], { env: { ...process.env, WARIGARI_DATA_DIR: b.dataDirectory } });
    await second.getByRole('button', { name: 'Refresh sync status' }).click();
    await placementSearch.fill('Personal/project');
    await localPlacement.getByRole('button', { name: 'Search', exact: true }).click();
    await pendingClone.getByRole('button', { name: 'Preview clone' }).click();
    await pendingClone.getByRole('button', { name: 'Clone 1 repository' }).click();
    await expect(localPlacement.getByText('0 of 1 pending items', { exact: true })).toBeVisible();
    expect(existsSync(path.join(b.workspaceRoot, 'Personal', 'project', '.git'))).toBe(true);
    await localPlacement.getByRole('button', { name: 'Clear filters', exact: true }).click();
    await expect(
      second.locator('#catalog-sync').getByRole('button', { name: 'Preview clone' })
    ).toHaveCount(1);
    expect(existsSync(path.join(b.workspaceRoot, 'Personal/other'))).toBe(false);
    const completion = localPlacement.getByRole('region', { name: 'Clone complete' });
    await expect(completion.getByText(path.join(b.workspaceRoot, 'Personal', 'project'), { exact: true })).toBeVisible();
    await second.route('**/api/v1/repository-folder', route => route.fulfill({
      json: { ok: true, data: { opened: true } }
    }));
    const opened = second.waitForRequest(request => request.url().endsWith('/api/v1/repository-folder'));
    await completion.getByRole('button', { name: 'Open cloned folder' }).click();
    expect((await opened).postDataJSON()).toEqual({ workspaceId: ws.id, repositoryId: repository.id });
    await second.unroute('**/api/v1/repository-folder');
    await completion.getByRole('link', { name: 'View in Projects' }).click();
    const git = second.locator('#git-work');
    await expect(second).toHaveURL(/repository=repo_/);
    await expect(git.locator('.git-repository[data-path="Personal/project"]')).toBeFocused();
    await expect(git.locator('.git-repository')).toHaveCount(2);
    await expect(git.locator('.project-entry[data-path="Personal/project"]')
      .getByText('Developer workspace tool', { exact: true })).toBeVisible();
    await expect(second.getByRole('combobox', { name: 'Filter by tag' })
      .getByRole('option', { name: 'oss (2)', exact: true })).toHaveCount(1);
    const restoredSearch = second.getByRole('searchbox', { name: 'Search projects' });
    await restoredSearch.fill('cli');
    await expect(second.getByRole('combobox', { name: 'Filter by tag' })
      .getByRole('option', { name: 'cli (1)', exact: true })).toHaveCount(1);
    await restoredSearch.clear();
    const unbound = git.locator('.project-entry[data-path="Personal/other"]');
    await expect(unbound.getByText('Not yet cloned on this computer', { exact: true })).toBeVisible();
    await expect(unbound.getByText('Needs review', { exact: true })).toHaveCount(0);
    await expect(unbound.getByRole('button', { name: 'Open folder for other' })).toHaveCount(0);
    const cloned = git.locator('.project-entry[data-path="Personal/project"]');
    const openFolder = cloned.getByRole('button', { name: 'Open folder for project' });
    await second.route('**/api/v1/repository-folder', route => route.fulfill({
      json: { apiVersion: 1, ok: true, data: { opened: true } }
    }), { times: 1 });
    const folderRequest = second.waitForRequest(request => request.url().endsWith('/api/v1/repository-folder'));
    await openFolder.click();
    const folder = await folderRequest;
    expect(folder.method()).toBe('POST');
    expect(folder.postDataJSON()).toEqual({ workspaceId: ws.id, repositoryId: await cloned.getAttribute('data-entity') });
    await cloned.getByLabel('More actions for project', { exact: true }).click();
    await expect(cloned.getByRole('menuitem', { name: 'View on GitHub' })).toHaveAttribute('href', new RegExp('^https://github[.]com/'));
    await expect(cloned.getByRole('menuitem', { name: 'Open in editor' })).toBeVisible();
    await expect(cloned.getByRole('menuitem', { name: 'Copy local path' })).toBeVisible();
    await second.route('**/api/v1/repository-folder', route => route.fulfill({
      json: { ok: true, data: { opened: true } }
    }), { times: 1 });
    const terminalRequest = second.waitForRequest(request => request.url().endsWith('/api/v1/repository-folder'));
    await cloned.getByRole('menuitem', { name: 'Open terminal here' }).click();
    expect((await terminalRequest).postDataJSON()).toMatchObject({ action: 'terminal', workspaceId: ws.id, repositoryId: repository.id });
    await expect(cloned.getByRole('menuitem', { name: 'Open in editor' })).toHaveCount(0);
    await unbound.getByRole('button', { name: 'Edit repository', exact: true }).click();
    await second.getByRole('combobox', { name: 'Language', exact: true }).selectOption('ko');
    const unboundEditor = second.getByRole('region', { name: '프로젝트 변경', exact: true });
    await expect(unboundEditor.getByText('아직 이 컴퓨터에 복제되지 않음', { exact: true })).toBeVisible();
    await expect(unboundEditor.getByText('A verified local binding is required.', { exact: true })).toHaveCount(0);
    await expect(unboundEditor.getByText(/업스트림/)).toHaveCount(0);
    await unboundEditor.getByRole('button', { name: '닫기', exact: true }).click();
    await second.getByRole('combobox', { name: '언어', exact: true }).selectOption('en');
    await second.getByRole('button', { name: 'Clone from GitHub', exact: true }).click();
    const cloneForm = second.getByRole('region', { name: 'Clone from GitHub', exact: true });
    await cloneForm.getByLabel('GitHub owner/repository').fill('https://github.com/Developer/Project.git');
    await expect(cloneForm.getByText('Already registered in this workspace')).toBeVisible();
    await expect(cloneForm.getByRole('radio', { name: 'Personal/other' })).toBeChecked();
    await expect(cloneForm.getByRole('link', { name: 'View in Projects' })).toBeVisible();
    await expect(cloneForm.getByText(path.join(b.workspaceRoot, 'Personal', 'other'), { exact: true })).toBeVisible();
    await cloneForm.getByRole('checkbox', { name: 'Create a separate catalog entry' }).check();
    await cloneForm.getByLabel('Optional directory name').fill('another-copy');
    await expect(cloneForm.getByText(path.join(b.workspaceRoot, 'another-copy'), { exact: true })).toBeVisible();
    await cloneForm.getByRole('checkbox', { name: 'Create a separate catalog entry' }).uncheck();
    const existingCloneRequest = second.waitForRequest(request =>
      request.url().endsWith('/api/v1/commands') && request.postDataJSON()?.command === 'repo.clone');
    await cloneForm.getByRole('button', { name: 'Preview clone using existing entry' }).click();
    expect((await existingCloneRequest).postDataJSON().arguments.repositoryIds).toEqual([await unbound.getAttribute('data-entity')]);
    await expect(cloneForm.getByRole('heading', { name: 'Review Git work' })).toBeVisible();
    expect(existsSync(path.join(b.workspaceRoot, 'Personal', 'other'))).toBe(false);
    await cloneForm.getByRole('button', { name: 'Close preview' }).click();
    await cloneForm.getByRole('button', { name: 'Link an existing folder' }).click();
    await expect(second.locator('#project-file-title')).toBeFocused();
    await second.locator('section[aria-labelledby="project-file-title"]').getByRole('button', { name: 'Close', exact: true }).click();
    await unbound.getByRole('button', { name: 'Preview clone for other' }).click();
    await expect(git.getByRole('region', { name: 'Review Git work' })).toBeFocused();
    await expect(git.getByRole('region', { name: 'Review Git work' }).getByText('Personal/other', { exact: true })).toBeVisible();
    await git.getByRole('button', { name: 'Apply Git plan' }).click();
    await expect(git.getByRole('heading', { name: 'Git result: succeeded' })).toBeVisible();
    await expect(unbound.getByText('Not yet cloned on this computer', { exact: true })).toHaveCount(0);
    expect(readFileSync(path.join(b.workspaceRoot, 'Personal/other/committed.txt'), 'utf8')).toBe(
      'shared Git content'
    );
    await openView(second, 'Catalog sync');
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
    await openView(second, 'Workspaces');
    await expect(second.locator('.workspace-list li')).toHaveCount(1);
    await openView(second, 'Projects');
    await expect(second.getByLabel('Workspace to manage')).toHaveValue(ws.id);
    await expect(second.locator(`.project-entry[data-entity="${category.id}"]`)).toBeVisible();
    await expect(
      second.locator(`.project-entry[data-entity="${repository.id}"][data-path="Personal/project"]`)
    ).toBeVisible();
    writeFileSync(path.join(b.workspaceRoot, 'Personal/project', 'b-local.txt'), 'B local work');
    // Change A's category from the UI, then carry accepted placement to B.
    await openView(page, 'Projects');
    await page
      .locator(`.project-entry[data-entity="${category.id}"]`)
      .getByRole('button', { name: 'Edit category', exact: true })
      .click();
    await page.getByLabel('Directory name', { exact: true }).fill('Clients');
    await page.getByRole('button', { name: 'Preview file change', exact: true }).click();
    await page.getByRole('button', { name: 'Apply file change', exact: true }).click();
    await transfer(page, 'upload');
    await transfer(second, 'download');
    await openView(second, 'Projects');
    await expect(
      second.locator(`.project-entry[data-entity="${category.id}"]`).getByText('Needs review')
    ).toBeVisible();
    mkdirSync(path.join(b.workspaceRoot, 'Clients'));
    writeFileSync(path.join(b.workspaceRoot, 'Clients/occupied'), 'keep');
    await openView(second, 'Catalog sync');
    await placementType.selectOption({ label: 'Repository relocation' });
    await expect(localPlacement.getByRole('button', { name: 'Preview repository relocation' }).first()).toBeVisible();
    await second.getByRole('combobox', { name: 'Language', exact: true }).selectOption('ko');
    await expect(second.getByRole('option', { name: '저장소 재배치', exact: true })).toHaveCount(1);
    await expect(second.getByRole('button', { name: '저장소 재배치 미리 보기', exact: true }).first()).toBeVisible();
    await second.getByRole('combobox', { name: '언어', exact: true }).selectOption('en');
    await localPlacement.getByRole('button', { name: 'Clear filters', exact: true }).click();
    const placement = second
      .locator('#catalog-sync .sync-row')
      .filter({ has: second.getByText('Clients', { exact: true }) });
    await placement.getByRole('button', { name: 'Preview folder placement' }).click();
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
    await placement.getByRole('button', { name: 'Preview folder placement' }).click();
    await second.getByRole('button', { name: 'Apply folder placement' }).click();
    await expect
      .poll(() => existsSync(path.join(b.workspaceRoot, 'Clients/project/b-local.txt')))
      .toBe(true);
    expect(readFileSync(path.join(b.workspaceRoot, 'Clients/project/b-local.txt'), 'utf8')).toBe(
      'B local work'
    );
    await openView(second, 'Projects');
    await expect(
      second
        .locator(`.project-entry[data-entity="${repository.id}"]`)
        .getByRole('checkbox', { name: 'Select repository Clients/project' })
    ).toBeVisible();
    // Conflicting portable edits are reviewed in the browser before B accepts A's name.
    async function renameCategory(target: Page, name: string) {
      await openView(target, 'Projects');
      await target
        .locator(`.project-entry[data-entity="${category.id}"]`)
        .getByRole('button', { name: 'Edit category', exact: true })
        .click();
      await target.getByLabel('Directory name', { exact: true }).fill(name);
      await target.getByRole('button', { name: 'Preview file change', exact: true }).click();
      await target.getByRole('button', { name: 'Apply file change', exact: true }).click();
      await expect(
        target
          .locator(`.project-entry[data-entity="${category.id}"]`)
          .getByText(name, { exact: true })
      ).toBeVisible();
    }
    await renameCategory(page, 'Alpha');
    await renameCategory(second, 'Beta');
    await transfer(page, 'upload');
    await openView(second, 'Catalog sync');
    const sync = second.locator('#catalog-sync');
    await openCatalogActions(page);
    await sync.getByRole('button', { name: 'Preview download', exact: true }).click();
    await expect(sync.getByLabel('Conflict decision')).toBeVisible();
    await expect(sync.locator('.catalog-changes div').filter({ hasText: 'Conflicts' }).locator('dd')).toHaveText('1');
    await expect(
      sync.getByRole('button', { name: 'Download project catalog' })
    ).toHaveCount(0);
    await sync.getByLabel('Conflict decision').selectOption('use-remote');
    await sync.getByRole('button', { name: 'Create resolved catalog plan' }).click();
    await sync.getByRole('button', { name: 'Download project catalog' }).click();
    await openView(second, 'Projects');
    await expect(
      second
        .locator(`.project-entry[data-entity="${category.id}"]`)
        .getByText('Alpha', { exact: true })
    ).toBeVisible();
    expect(existsSync(path.join(b.workspaceRoot, 'Beta/project/b-local.txt'))).toBe(true);
    await openView(second, 'Catalog sync');
    const alpha = sync
      .locator('.sync-row')
      .filter({ has: second.getByText('Alpha', { exact: true }) });
    await alpha.getByRole('button', { name: 'Preview folder placement' }).click();
    await sync.getByRole('button', { name: 'Apply folder placement' }).click();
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
    await openView(second, 'Projects');
    await expect(
      second.locator('#projects .project-entry').getByText('From CLI', { exact: true })
    ).toBeVisible();
    await second.getByLabel('Search projects').fill('Alpha/project');
    await expect(second.locator('#projects .project-entry')).toHaveCount(2);
    await second.getByLabel('Search projects').fill('');
    await expect(second.locator(`[data-entity="${repository.id}"]`)).toBeVisible();
    await second.getByLabel('Needs review only').check();
    await expect(second.locator('#projects .project-entry')).toHaveCount(0);
    await second.getByLabel('Needs review only').uncheck();
    await expect(second.getByRole('link', { name: 'Projects', exact: true })).toHaveAttribute(
      'aria-current',
      'page'
    );
    await second.screenshot({ path: 'test-results/phase-8-restored-desktop.png', fullPage: true });
    await second.setViewportSize({ width: 390, height: 844 });
    await expect(second.getByRole('navigation', { name: 'Main navigation' })).toBeVisible();
    expect(await second.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
      true
    );
    await second.screenshot({ path: 'test-results/phase-8-restored-mobile.png', fullPage: true });
    await openView(second, 'Diagnostics & updates');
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

test('reviewing a catalog returns to the same workspace update without approving a fetch', async ({ page }) => {
  test.setTimeout(65_000);
  const fixture = syncFixture();
  const runtime = await startRuntime({ ...fixture, environment: { ...fixture.environment, WARIGARI_UPDATE_REGISTRY: 'http://127.0.0.1:1' } });
  const cli = (...args: string[]) => JSON.parse(execFileSync(binary, [...args, '--json', '--non-interactive'], {
    encoding: 'utf8', env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory }
  })).data;
  try {
    const { workspaceId: ws } = cli('workspace', 'create', '--name', 'Development', '--root', runtime.workspaceRoot, '--yes').receipt;
    fixture.git(runtime.workspaceRoot, 'clone', fixture.project, 'project');
    cli('repo', 'add', '-w', ws, '--path', 'project', '--category', 'root', '--yes');
    cli('workspace', 'update-flow', '-w', ws, '--start', '--fetch');
    await page.goto(runtime.launchURL);
    await selectAccount(page);
    await connectCatalog(page);
    await transfer(page, 'upload');
    expect(cli('workspace', 'update-flow', '-w', ws).connectionChanged).toBe(true);
    const writer = path.join(runtime.directory, 'writer');
    fixture.git(runtime.directory, 'clone', fixture.catalog, writer);
    fixture.git(writer, '-c', 'user.name=Fixture', '-c', 'user.email=test@example.invalid', 'commit', '--allow-empty', '-m', 'new remote revision');
    fixture.git(writer, 'push', 'origin', 'main');
    const head = fixture.git(writer, 'rev-parse', 'HEAD');
    await openView(page, 'Overview');
    const panel = page.locator('.workspace-update');
    await expect(panel.locator('.resume-update')).toContainText('The catalog connection changed.');
    await panel.getByRole('button', { name: 'Fetch original targets for review' }).click();
    await expect(panel.locator('.resume-update a')).toBeVisible();
    await expect(panel.locator('.resume-update')).toBeVisible();
    const before = cli('workspace', 'update-flow', '-w', ws);
    expect(before).toMatchObject({ state: 'blocked', checkedSHA: head, projects: [] });
    await panel.locator('.resume-update a').click();
    await openCatalogActions(page);
    await page.getByRole('button', { name: 'Preview download', exact: true }).click();
    await page.getByRole('button', { name: 'Download project catalog' }).click();
    await expect.poll(() => cli('workspace', 'update-flow', '-w', ws).acceptedSHA).toBe(head);
    await page.getByRole('link', { name: 'Return to workspace update' }).click();
    await expect(panel.locator('.resume-update')).toContainText('Review original targets');
    expect(cli('workspace', 'update-flow', '-w', ws)).toMatchObject({ intentId: before.intentId, projects: [] });
    await panel.getByRole('button', { name: 'Fetch original targets for review' }).click();
    await expect(panel.locator('article')).toHaveCount(1);
    expect(cli('workspace', 'update-flow', '-w', ws)).toMatchObject({ intentId: before.intentId, checkedSHA: head, acceptedSHA: head });
  } finally { await runtime.stop(); fixture.stop(); }
});
