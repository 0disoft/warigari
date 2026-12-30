import { expect, test, type Page } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, renameSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { root, startRuntime } from '../support/runtime.mjs';
import { syncFixture } from '../support/sync-fixture.mjs';
import { validateContract } from '../../scripts/contract-validator.mjs';

async function restoreFixture(attach = true, secondClone = false, gitLab = false, rootProject = false) {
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
    if (rootProject) project.categoryId = null;
    project.github = gitLab ? null : { host: 'github.com', owner: 'developer', name: 'project' };
    const otherProject = workspace.repositories[3];
    if (secondClone) otherProject.github = project.github;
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
    return { fixture, runtime, project, otherProject, workspaceId: workspace.id };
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
  const request = page.waitForResponse(response => response.url().endsWith('/api/v1/commands') &&
    response.request().method() === 'POST' && response.request().postDataJSON().command === 'workspace.restore-next');
  await page.getByRole('button', { name: 'Check expected folders' }).click();
  const preferred = await (await request).json();
  expect(validateContract('workspace-restore-next', preferred.data)).toEqual([]);
  expect(preferred.data.cloneGroups).toEqual([]);
  expect(preferred.data.actions[0].alternativeClone).toBeUndefined();
  const full = page.waitForResponse(response => response.url().endsWith('/api/v1/commands') &&
    response.request().method() === 'POST' && response.request().postDataJSON().command === 'workspace.restore-next');
  await page.getByRole('button', { name: 'Review this project' }).click();
  const response = await full;
  expect(response.ok()).toBe(true);
  const result = (await response.json()).data;
  expect(validateContract('workspace-restore-next', result)).toEqual([]);
  return result.actions[0];
}

function commandResponse(page: Page, command: string, mode: string) {
  return page.waitForResponse(response => {
    if (!response.url().endsWith('/api/v1/commands') || response.request().method() !== 'POST') return false;
    const body = response.request().postDataJSON();
    return body.command === command && body.mode === mode;
  }, { timeout: 60_000 });
}

for (const scan of ['complete', 'incomplete'] as const) {
  test(`restore one selected project after a ${scan} scan with no matches`, async ({ page }) => {
    const { fixture, runtime, project, workspaceId } = await restoreFixture(scan === 'incomplete');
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
      const next = await reviewProject(page, runtime.launchURL, scan === 'complete',
        scan === 'complete' ? runtime.workspaceRoot : undefined);
      expect(next.kind).toBe(scan === 'complete' ? 'preview-clone' : 'scan-incomplete');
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
      if (scan === 'complete') {
        // The server commits the clone, but the browser loses the apply response.
        await page.route('**/api/v1/commands', async route => {
          const body = route.request().postDataJSON();
          if (body.command !== 'plan.apply') return route.continue();
          await route.fetch({ timeout: 60_000 });
          await route.abort();
        });
      }
      const observation = page.waitForResponse(response => response.url().endsWith('/api/v1/commands') &&
        response.request().method() === 'POST' && response.request().postDataJSON().command === 'workspace.restore-outcome' &&
        !!response.request().postDataJSON().arguments.planId);
      await page.getByRole('button', { name: 'Clone 1 repository', exact: true }).click();
      const observed = await (await observation).json();
      expect(observed.data?.clone?.items ?? observed.errors).toEqual([
        expect.objectContaining({ repositoryId: project.id, state: 'connected', path: projectPath })
      ]);
      const completion = page.getByRole('region', { name: 'Clone complete', exact: true });
      await expect(completion.getByText('company/service/frontend', { exact: true })).toBeVisible({ timeout: 20_000 });
      await expect(projectRow(page)).toContainText('Already connected');
      const savedOutcome = JSON.parse(execFileSync(fixture.executable, [
        'workspace', 'restore-outcome', '--workspace', workspaceId, '--json'
      ], { encoding: 'utf8', env: { ...process.env, ...fixture.environment, WARIGARI_DATA_DIR: runtime.dataDirectory } }));
      expect(validateContract('workspace-restore-outcome', savedOutcome.data)).toEqual([]);
      expect(savedOutcome.data.clone.items).toEqual([
        expect.objectContaining({ repositoryId: project.id, state: 'connected', path: projectPath })
      ]);
      expect(clonePlans).toEqual([[project.id]]);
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

test('binding conflict uses the replacement checkout path from the resolution', async ({ page }) => {
  const { fixture, runtime, project } = await restoreFixture(true, false, false, true);
  try {
    const checkout = path.join(runtime.workspaceRoot, 'alternate');
    fixture.git(runtime.workspaceRoot, 'clone', fixture.project, checkout);
    fixture.git(checkout, 'remote', 'set-url', 'origin', 'https://github.com/developer/project.git');
    await page.goto(runtime.launchURL);
    await page.getByRole('link', { name: 'Projects', exact: true }).first().click();
    const row = page.locator(`[data-entity="${project.id}"]`);
    await row.getByRole('button', { name: 'Edit repository', exact: true }).click();
    await page.getByLabel('Change to prepare').selectOption('repo.bind');
    await page.getByLabel('Existing repository path, relative to the workspace').fill('missing');
    await page.getByRole('button', { name: 'Preview file change' }).click();
    const review = page.locator('.plan-preview');
    await review.getByRole('textbox').fill('alternate');
    const resolved = commandResponse(page, 'plan.resolve', 'execute');
    await review.getByRole('button', { name: 'Create resolved plan' }).click();
    const response = await resolved;
    expect(response.request().postDataJSON().arguments.resolutions[0].relativePath).toBe('alternate');
    expect((await response.json()).data.plan.state).toBe('ready');
    const applied = commandResponse(page, 'plan.apply', 'execute');
    await review.getByRole('button', { name: 'Apply file change' }).click();
    expect((await (await applied).json()).ok).toBe(true);
    const snapshot = JSON.parse(readFileSync(path.join(runtime.dataDirectory, 'state.json'), 'utf8'));
    expect(snapshot.localState.workspaces[0].bindings).toContainEqual(
      expect.objectContaining({ entityId: project.id, actualRelativePath: 'alternate' })
    );
  } finally {
    await runtime.stop();
    fixture.stop();
  }
});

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
    writeFileSync(path.join(chosen, '.tool-versions'), 'go 1.27\n');
    const next = await reviewProject(page, runtime.launchURL, true);
    expect(next).toMatchObject({ repositoryId: project.id, kind: 'choose-checkout' });
    await expect(projectRow(page)).toContainText('Matching local checkout');
    const work = page.locator('li').filter({ has: page.getByText('unfinished · Local changes', { exact: true }) });
    await expect(page.getByText('main · Clean', { exact: true })).toBeVisible();
    const preview = commandResponse(page, 'repo.bind', 'plan');
    await work.getByRole('button', { name: 'Review this folder' }).click();
    expect((await (await preview).json()).ok).toBe(true);
    const review = page.getByRole('region', { name: 'Review planned changes' });
    await expect(review.getByText('work', { exact: true })).toBeVisible({ timeout: 20_000 });
    const applied = page.waitForResponse(response => response.url().endsWith('/api/v1/commands') &&
      response.request().method() === 'POST' && response.request().postDataJSON().command === 'plan.apply');
    await review.getByRole('button', { name: 'Connect this folder' }).click();
    const response = await applied;
    expect(response.ok()).toBe(true);
    expect((await response.json()).ok).toBe(true);
    await expect(page.getByText('Existing checkout connected.', { exact: false })).toBeVisible({ timeout: 20_000 });
    await expect(projectRow(page)).toContainText('Already connected');
    await expect(page.getByText('Connected at work', { exact: true })).toBeVisible();
    const snapshot = JSON.parse(readFileSync(path.join(runtime.dataDirectory, 'state.json'), 'utf8'));
    const bindings = snapshot.localState.workspaces[0].bindings;
    expect(bindings.map(b => [b.entityId, b.actualRelativePath])).toEqual([[project.id, 'work']]);
    expect(fixture.git(chosen, 'branch', '--show-current')).toBe('unfinished');
    expect(readFileSync(path.join(chosen, 'draft.txt'), 'utf8')).toBe('keep this draft');
    await page.getByRole('checkbox', { name: `Select ${projectPath} for this device`, exact: true }).check();
    await page.getByRole('button', { name: 'Save projects on this device' }).click();
    await page.getByText('Workspace readiness', { exact: true }).click();
    await page.getByRole('checkbox', { name: 'Check project tool requirements' }).check();
    await page.getByRole('button', { name: 'Check saved project readiness' }).click();
    await expect(page.getByText('go 1.27', { exact: true })).toBeVisible();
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

test('reopening project restore during a save does not mistake the local write for another session', async ({ page }) => {
  const { fixture, runtime } = await restoreFixture();
  const saved = Promise.withResolvers<void>();
  const release = Promise.withResolvers<void>();
  try {
    await page.goto(runtime.launchURL);
    await page.getByRole('link', { name: 'Catalog sync', exact: true }).first().click();
    const toggle = page.locator('summary').filter({ hasText: 'Project to restore' });
    await toggle.click();
    const pick = page.getByRole('checkbox', { name: `Select ${projectPath} for this device`, exact: true });
    await pick.check();
    await page.route('**/api/v1/restore-selection', async route => {
      const response = await route.fetch();
      expect(response.ok()).toBe(true);
      saved.resolve();
      await release.promise;
      await route.fulfill({ response });
    });
    await page.getByRole('button', { name: 'Save projects on this device' }).click();
    await saved.promise;
    await toggle.click();
    await expect(pick).toHaveCount(0);
    const refreshed = page.waitForResponse(response => response.url().endsWith('/api/v1/restore-inventory'));
    await toggle.click();
    await refreshed;
    release.resolve();
    await expect(page.getByRole('status').filter({ hasText: 'Restore selection saved on this device.' })).toBeVisible();
    await expect(pick).toBeChecked();
    await expect(page.getByRole('button', { name: 'Reload saved selection' })).toHaveCount(0);
  } finally {
    release.resolve();
    await runtime.stop();
    fixture.stop();
  }
});

async function reviewSavedProjects(page: Page, launchURL: string, projects: string[]) {
  await page.goto(launchURL);
  await page.getByRole('link', { name: 'Catalog sync', exact: true }).first().click();
  await page.locator('summary').filter({ hasText: 'Project to restore' }).click();
  for (const project of projects) {
    await page.getByRole('checkbox', { name: `Select ${project} for this device`, exact: true }).check();
  }
  await page.getByRole('button', { name: 'Save projects on this device' }).click();
  await page.getByRole('button', { name: 'Review saved projects' }).click();
  const review = page.getByRole('region', { name: 'Saved projects to restore' });
  await expect(review).toBeVisible();
  return review;
}

test('saved restore selection previews and applies two clones in an empty workspace', async ({ page }) => {
  const { fixture, runtime, project, otherProject, workspaceId } = await restoreFixture(true, true);
  try {
    const clones: string[][] = [];
    let reviews = 0;
    const sharedReview = page.waitForResponse(response => response.url().endsWith('/api/v1/commands') &&
      response.request().method() === 'POST' && response.request().postDataJSON().command === 'workspace.restore-overview');
    page.on('request', request => {
      if (request.method() !== 'POST') return;
      if (!request.url().endsWith('/api/v1/commands')) return;
      const body = request.postDataJSON();
      if (body.command === 'workspace.restore-overview') reviews++;
      if (body.command === 'repo.clone' && body.mode === 'plan') clones.push(body.arguments.repositoryIds);
    });
    const otherPath = 'company/blog-copy';
    const batch = await reviewSavedProjects(page, runtime.launchURL, [projectPath, otherPath]);
    await expect(batch.getByText('New clone', { exact: true })).toHaveCount(2);
    const response = await sharedReview;
    const guidance = (await response.json()).data;
    expect(validateContract('restore-overview', guidance)).toEqual([]);
    expect(guidance.rows.map(row => row.next)).toEqual([
      { repositoryId: project.id, kind: 'preview-clone' },
      { repositoryId: otherProject.id, kind: 'preview-clone' }
    ]);
    const cliGuidance = JSON.parse(execFileSync(fixture.executable, [
      'workspace', 'restore-overview', '--workspace', workspaceId, '--selection-revision', guidance.selectionRevision, '--json'
    ], { encoding: 'utf8', env: { ...process.env, ...fixture.environment, WARIGARI_DATA_DIR: runtime.dataDirectory } }));
    expect(cliGuidance.data).toEqual(guidance);
    const cliReview = JSON.parse(execFileSync(fixture.executable, [
      'workspace', 'restore-review', '--workspace', workspaceId, '--selection-revision', guidance.selectionRevision, '--json'
    ], { encoding: 'utf8', env: { ...process.env, ...fixture.environment, WARIGARI_DATA_DIR: runtime.dataDirectory } }));
    expect(validateContract('workspace-restore-review', cliReview.data)).toEqual([]);
    expect(cliReview.data.projects.map(row => row.id)).toEqual(guidance.rows.map(row => row.repositoryId));
    const headers = await response.request().allHeaders();
    const legacy = await page.request.post(new URL('/api/v1/restore-review', response.url()).toString(), {
      headers: { origin: new URL(response.url()).origin, 'x-warigari-csrf': headers['x-warigari-csrf'] },
      data: { workspaceId, selectionRevision: guidance.selectionRevision }
    });
    expect(legacy.ok()).toBe(true);
    expect((await legacy.json()).data).toEqual(cliReview.data);
    await page.getByText('Workspace readiness', { exact: true }).click();
    await page.getByRole('textbox', { name: 'Optional vault entry names', exact: true }).fill('PROJECT_TOKEN');
    await page.getByRole('button', { name: 'Check saved project readiness' }).click();
    await expect(page.getByText('Remote access: unverified.')).toBeVisible();
    await expect(page.getByText('Checkout needs review')).toHaveCount(2);
    await expect(page.getByText('PROJECT_TOKEN', { exact: true })).toBeVisible();
    expect(clones).toEqual([]);
    expect(existsSync(path.join(runtime.workspaceRoot, 'company'))).toBe(false);
    await batch.getByRole('button', { name: 'Preview 2 new clones' }).click();
    const plan = page.getByRole('region', { name: 'Review planned changes' });
    await expect(plan.getByText('Repositories in catalog: 4 · New clones: 2 · Folders to create: 2')).toBeVisible();
    expect(reviews).toBe(1);
    expect(clones).toEqual([[project.id, otherProject.id]]);
    expect(existsSync(path.join(runtime.workspaceRoot, 'company'))).toBe(false);
    const applied = page.waitForResponse(response => response.url().endsWith('/api/v1/commands') &&
      response.request().method() === 'POST' && response.request().postDataJSON().command === 'workspace.restore-apply');
    await plan.getByRole('button', { name: 'Clone 2 repositories', exact: true }).click();
    expect((await applied).ok()).toBe(true);
    const completion = page.getByRole('region', { name: 'Clone complete', exact: true });
    await expect(completion.getByText(projectPath, { exact: true })).toBeVisible();
    await expect(completion.getByText(otherPath, { exact: true })).toBeVisible();
    for (const relative of [projectPath, otherPath]) {
      expect(readFileSync(path.join(runtime.workspaceRoot, relative, 'committed.txt'), 'utf8')).toBe('shared Git content');
    }
    const newCheckout = path.join(runtime.workspaceRoot, projectPath);
    writeFileSync(path.join(newCheckout, 'mise.toml'), '[tools]\nnode = "24"\n');
    const readiness = page.locator('details').filter({ has: page.getByText('Workspace readiness', { exact: true }) }).last();
    if ((await readiness.getAttribute('open')) === null) {
      await readiness.getByText('Workspace readiness', { exact: true }).click();
    }
    await readiness.getByRole('checkbox', { name: 'Check project tool requirements' }).check();
    await readiness.getByRole('button', { name: 'Check saved project readiness' }).click();
    await expect(readiness.getByText('node 24', { exact: true })).toBeVisible();
    const progress = JSON.parse(execFileSync(fixture.executable, [
      'workspace', 'restore-progress', '--workspace', workspaceId, '--json'
    ], { encoding: 'utf8', env: { ...process.env, ...fixture.environment, WARIGARI_DATA_DIR: runtime.dataDirectory } }));
    expect(validateContract('workspace-restore-progress', progress.data)).toEqual([]);
    expect(progress.data.groups).toEqual([expect.objectContaining({
      state: 'complete', operationId: expect.stringMatching(/^op_/),
      items: expect.arrayContaining([expect.objectContaining({ path: projectPath, state: 'complete' }),
        expect.objectContaining({ path: otherPath, state: 'complete' })])
    })]);
    const history = JSON.parse(execFileSync(fixture.executable, ['operation', 'history', '--json'], {
      encoding: 'utf8', env: { ...process.env, ...fixture.environment, WARIGARI_DATA_DIR: runtime.dataDirectory }
    })).data.entries;
    expect(history).toEqual(expect.arrayContaining([
      expect.objectContaining({ kind: 'git', command: 'repo.clone', state: 'succeeded', actions: [] }),
      expect.objectContaining({ kind: 'sync', command: 'sync.download', state: 'succeeded', actions: [] })
    ]));
    expect(existsSync(path.join(runtime.workspaceRoot, 'personal'))).toBe(false);
    expect(existsSync(path.join(runtime.workspaceRoot, 'local-notes'))).toBe(false);
  } finally {
    await runtime.stop();
    fixture.stop();
  }
});

test('saved restore selection recovers an existing checkout binding after its response is lost', async ({ page }) => {
  const { fixture, runtime, project } = await restoreFixture();
  try {
    for (const name of ['work', 'backup']) {
      fixture.git(runtime.workspaceRoot, 'clone', fixture.project, name);
      fixture.git(path.join(runtime.workspaceRoot, name), 'remote', 'set-url', 'origin', 'git@github.com:Developer/Project.git');
    }
    const chosen = path.join(runtime.workspaceRoot, 'work');
    fixture.git(chosen, 'switch', '-c', 'unfinished');
    writeFileSync(path.join(chosen, 'draft.txt'), 'keep this draft');
    const batch = await reviewSavedProjects(page, runtime.launchURL, [projectPath, 'local-notes']);
    await expect(batch.getByText('Several local checkouts match.', { exact: false })).toBeVisible();
    await expect(batch.getByRole('button', { name: /Preview.*clone/ })).toHaveCount(0);
    await batch.getByRole('button', { name: 'Choose a local checkout' }).click();
    const work = batch.getByRole('listitem').filter({ has: page.getByText('unfinished · Local changes', { exact: true }) }).last();
    const stateFile = path.join(runtime.dataDirectory, 'state.json');
    const before = JSON.parse(readFileSync(stateFile, 'utf8'));
    expect(before.localState.workspaces[0].bindings).toHaveLength(0);
    await work.getByRole('button', { name: 'Review this folder' }).click();
    const plan = page.getByRole('region', { name: 'Review planned changes' });
    await expect(plan.getByText('work', { exact: true })).toBeVisible();
    await page.route('**/api/v1/commands', async route => {
      if (route.request().postDataJSON().command !== 'workspace.restore-apply') {
        await route.continue();
        return;
      }
      const remote = await route.fetch();
      expect((await remote.json()).ok).toBe(true);
      await route.abort();
    });
    await plan.getByRole('button', { name: 'Connect this folder' }).click();
    await expect(page.getByText('Completed group', { exact: true })).toBeVisible();
    await page.reload();
    const reopen = page.locator('summary').filter({ hasText: 'Project to restore' });
    await reopen.click();
    await expect(page.getByText('Completed group', { exact: true })).toBeVisible();
    await page.getByRole('button', { name: 'Review remaining projects', exact: true }).click();
    const resumed = page.getByRole('region', { name: 'Saved projects to restore' });
    await expect(resumed.getByText('Already connected', { exact: true })).toBeVisible();
    await expect(resumed.getByRole('button', { name: /Preview.*clone/ })).toHaveCount(0);
    const after = JSON.parse(readFileSync(stateFile, 'utf8'));
    expect(after.localState.workspaces[0].bindings.map(b => [b.entityId, b.actualRelativePath])).toEqual([[project.id, 'work']]);
    expect(fixture.git(chosen, 'branch', '--show-current')).toBe('unfinished');
    expect(readFileSync(path.join(chosen, 'draft.txt'), 'utf8')).toBe('keep this draft');
    expect(existsSync(path.join(runtime.workspaceRoot, 'company'))).toBe(false);
  } finally {
    await runtime.stop();
    fixture.stop();
  }
});

test('an incomplete saved restore scan keeps unchecked repositories out of clone groups', async ({ page }) => {
  const { fixture, runtime } = await restoreFixture();
  try {
    mkdirSync(path.join(runtime.workspaceRoot, 'unfinished-checkout', '.git'), { recursive: true });
    const batch = await reviewSavedProjects(page, runtime.launchURL, [projectPath]);
    await expect(batch.getByRole('status')).toContainText('Some locations could not be checked.');
    await expect(batch.getByRole('button', { name: /Preview.*clone/ })).toHaveCount(0);
    expect(existsSync(path.join(runtime.workspaceRoot, 'company'))).toBe(false);
  } finally {
    await runtime.stop();
    fixture.stop();
  }
});

test('readiness suggests the restore review and checks only the explicitly chosen remote', async ({ page }) => {
  const { fixture, runtime, project, workspaceId } = await restoreFixture();
  try {
    const probes: string[][] = [];
    page.on('request', request => {
      if (request.method() !== 'POST' || !request.url().endsWith('/api/v1/commands')) return;
      const body = request.postDataJSON();
      if (body.command === 'workspace.remote-access') probes.push(body.arguments.repositoryIds);
    });
    await reviewSavedProjects(page, runtime.launchURL, [projectPath, 'local-notes']);
    await page.getByText('Workspace readiness', { exact: true }).click();
    await page.getByRole('button', { name: 'Check saved project readiness', exact: true }).click();
    await expect(page.getByText('Remote access: unverified.')).toBeVisible();
    expect(probes).toEqual([]);
    const selected = page.getByRole('listitem').filter({ hasText: 'Checkout needs review' })
      .filter({ has: page.getByText(projectPath, { exact: true }) }).last();
    await expect(selected.getByRole('button', { name: 'Review existing checkouts and clone options' })).toBeVisible();
    const observation = page.waitForResponse(response => response.url().endsWith('/api/v1/commands') &&
      response.request().method() === 'POST' && response.request().postDataJSON().command === 'workspace.remote-access');
    await selected.getByRole('button', { name: 'Check remote read access' }).click();
    const data = (await (await observation).json()).data;
    expect(validateContract('workspace-remote-access', data)).toEqual([]);
    expect(data).toMatchObject({ workspaceId, transport: 'https', projects: [{ repositoryId: project.id, state: 'readable' }] });
    await expect(selected.getByText('Remote read access confirmed')).toBeVisible();
    await expect(selected.locator('time')).toHaveAttribute('datetime', data.projects[0].observedAt);
    expect(probes).toEqual([[project.id]]);

    const environment = page.locator('.environment-panel').filter({ hasText: 'Development environment' }).first();
    await environment.locator('summary').first().click();
    await environment.getByRole('button', { name: 'Verify environment' }).click();
    const checkedProject = environment.locator('summary').filter({ hasText: projectPath });
    await expect(checkedProject).toBeVisible();
    await page.getByRole('checkbox', { name: `Select ${projectPath} for this device`, exact: true }).uncheck();
    await page.getByRole('button', { name: 'Save projects on this device' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Restore selection saved on this device.' })).toBeVisible();
    await expect(selected).toHaveCount(0);
    await expect(checkedProject).toHaveCount(0);
    expect(existsSync(path.join(runtime.workspaceRoot, 'company'))).toBe(false);
  } finally {
    await runtime.stop();
    fixture.stop();
  }
});

test('a device GitLab mapping connects the selected matching checkout', async ({ page }) => {
  const { fixture, runtime, project, workspaceId } = await restoreFixture(true, false, true);
  try {
    const folder = path.join(runtime.workspaceRoot, 'existing-gitlab');
    fixture.git(runtime.workspaceRoot, 'clone', fixture.project, 'existing-gitlab');
    fixture.git(folder, 'remote', 'set-url', 'origin', 'git@gitlab.com:fixture/tools/project.git');
    writeFileSync(path.join(folder, 'local-draft.txt'), 'preserve the local edit');
    await page.goto(runtime.launchURL);
    await page.getByRole('link', { name: 'Catalog sync', exact: true }).first().click();
    await page.locator('summary').filter({ hasText: 'Project to restore' }).click();
    await projectRow(page).getByRole('button', { name: projectPath, exact: true }).click();
    await page.getByText('GitLab.com remote on this device', { exact: true }).click();
    await page.getByLabel('Namespace/project').fill('fixture/tools/project');
    await page.getByRole('button', { name: 'Save GitLab mapping' }).click();
    await expect(page.getByText('GitLab mapping saved.', { exact: true })).toBeVisible();
    const mapping = JSON.parse(execFileSync(fixture.executable, ['repo', 'gitlab', project.id, '--workspace', workspaceId, '--json'], {
      encoding: 'utf8', env: { ...process.env, ...fixture.environment, WARIGARI_DATA_DIR: runtime.dataDirectory }
    }));
    expect(mapping.data.project).toBe('fixture/tools/project');
    await page.getByRole('button', { name: 'Review this project' }).click();
    const match = page.getByRole('listitem').filter({ has: page.getByText('existing-gitlab', { exact: true }) }).last();
    await match.getByRole('button', { name: 'Review this folder' }).click();
    const plan = page.getByRole('region', { name: 'Review planned changes' });
    await plan.getByRole('button', { name: 'Connect this folder' }).click();
    await expect(page.getByText('Existing checkout connected.', { exact: false })).toBeVisible();
    const state = JSON.parse(readFileSync(path.join(runtime.dataDirectory, 'state.json'), 'utf8'));
    expect(state.catalog.workspaces[0].repositories.find(repo => repo.id === project.id).github).toBeNull();
    expect(state.localState.workspaces[0].bindings).toEqual(expect.arrayContaining([
      expect.objectContaining({ entityId: project.id, actualRelativePath: 'existing-gitlab' })
    ]));
    expect(readFileSync(path.join(folder, 'local-draft.txt'), 'utf8')).toBe('preserve the local edit');
  } finally {
    await runtime.stop();
    fixture.stop();
  }
});

test('switching restore workspaces discards the previous manifest clone plan', async ({ page }) => {
  const { fixture, runtime, project, workspaceId } = await restoreFixture();
  try {
    const commit = fixture.git(fixture.project, 'rev-parse', 'main');
    const otherRoot = path.join(runtime.directory, 'other');
    mkdirSync(otherRoot);
    const other = JSON.parse(execFileSync(fixture.executable, ['workspace', 'create', '--root', otherRoot, '--yes', '--json'], {
      encoding: 'utf8', env: { ...process.env, ...fixture.environment, WARIGARI_DATA_DIR: runtime.dataDirectory }
    })).data.receipt.workspaceId;
    await page.goto(runtime.launchURL);
    await page.getByRole('link', { name: 'Catalog sync', exact: true }).first().click();
    await page.locator('summary').filter({ hasText: 'Project to restore' }).click();
    const picker = page.getByRole('combobox', { name: 'Workspace to restore', exact: true });
    await picker.selectOption(workspaceId);
    await expect(page.getByText('Local root: ' + runtime.workspaceRoot, { exact: true }).first()).toBeVisible();
    await page.locator('summary').filter({ hasText: 'Restore exact commits' }).click();
    await page.getByLabel('Restore manifest or Git .repos file').setInputFiles({
      name: 'restore.json',
      mimeType: 'application/json',
      buffer: Buffer.from(JSON.stringify({
        format: 'warigari.restore-manifest', schemaVersion: 1,
        entries: [{ repositoryId: project.id, path: projectPath, remote: 'github.com/developer/project', revision: commit }]
      }))
    });
    await page.getByRole('button', { name: 'Review commit restore' }).click();
    await expect(page.getByText('This path is ready for a clone.')).toBeVisible();
    await page.getByRole('button', { name: 'Preview revision clone' }).click();
    const plan = page.getByRole('region', { name: 'Review planned changes' });
    const destination = path.join(runtime.workspaceRoot, ...projectPath.split('/'));
    await expect(plan.getByRole('button', { name: 'Clone 1 repository', exact: true })).toBeEnabled();
    await picker.selectOption(other);
    await expect(page.getByText('Local root: ' + otherRoot, { exact: true }).first()).toBeVisible();
    await expect(plan).toHaveCount(0);
    await picker.selectOption(workspaceId);
    await expect(page.getByText('Local root: ' + runtime.workspaceRoot, { exact: true }).first()).toBeVisible();
    await expect(plan).toHaveCount(0);
    expect(existsSync(destination)).toBe(false);
  } finally {
    await runtime.stop();
    fixture.stop();
  }
});

test('editing an alternate checkout destination invalidates the previous clone plan', async ({ page }) => {
  const { fixture, runtime, project } = await restoreFixture(true, false, false, true);
  try {
    const projectPath = project.directoryName;
    mkdirSync(path.join(runtime.workspaceRoot, projectPath));
    const commit = fixture.git(fixture.project, 'rev-parse', 'main');
    await page.goto(runtime.launchURL);
    await page.getByRole('link', { name: 'Catalog sync', exact: true }).first().click();
    await page.locator('summary').filter({ hasText: 'Project to restore' }).click();
    await page.locator('summary').filter({ hasText: 'Restore exact commits' }).click();
    await page.getByLabel('Restore manifest or Git .repos file').setInputFiles({
      name: 'restore.json',
      mimeType: 'application/json',
      buffer: Buffer.from(JSON.stringify({
        format: 'warigari.restore-manifest', schemaVersion: 1,
        entries: [{ repositoryId: project.id, path: projectPath, remote: 'github.com/developer/project', revision: commit }]
      }))
    });
    await page.getByRole('button', { name: 'Review commit restore' }).click();
    const name = page.getByRole('textbox', { name: 'Name for a separate folder in the same parent' });
    const preview = page.getByRole('button', { name: 'Preview alternate checkout' });
    const plan = page.getByRole('region', { name: 'Review planned changes' });
    await name.fill('first-destination');
    await preview.click();
    await expect(plan).toContainText('first-destination');
    await expect(plan.getByRole('button', { name: 'Clone 1 repository' })).toBeEnabled();
    await name.fill('second-destination');
    await expect(plan).toHaveCount(0);
    await preview.click();
    await expect(plan).toContainText('second-destination');
    await expect(plan).not.toContainText('first-destination');
  } finally {
    await runtime.stop();
    fixture.stop();
  }
});

test('a restore manifest previews and restores a detached checkout at the requested commit', async ({ page }) => {
  const { fixture, runtime, project } = await restoreFixture();
  try {
    const commit = fixture.git(fixture.project, 'rev-parse', 'main');
    await page.goto(runtime.launchURL);
    await page.getByRole('link', { name: 'Catalog sync', exact: true }).first().click();
    await page.locator('summary').filter({ hasText: 'Project to restore' }).click();
    await page.locator('summary').filter({ hasText: 'Restore exact commits' }).click();
    await page.getByLabel('Restore manifest or Git .repos file').setInputFiles({
      name: 'restore.json',
      mimeType: 'application/json',
      buffer: Buffer.from(JSON.stringify({
        format: 'warigari.restore-manifest', schemaVersion: 1,
        entries: [{ repositoryId: project.id, path: projectPath, remote: 'github.com/developer/project', revision: commit }]
      }))
    });
    await page.getByRole('button', { name: 'Review commit restore' }).click();
    await expect(page.getByText('This path is ready for a clone.')).toBeVisible();
    await page.getByRole('button', { name: 'Preview revision clone' }).click();
    const plan = page.getByRole('region', { name: 'Review planned changes' });
    const destination = path.join(runtime.workspaceRoot, ...projectPath.split('/'));
    await expect(plan.getByRole('button', { name: 'Clone 1 repository', exact: true })).toBeEnabled();
    expect(existsSync(destination)).toBe(false);
    await plan.getByRole('button', { name: 'Clone 1 repository', exact: true }).click();
    await expect(page.getByRole('region', { name: 'Clone complete', exact: true })).toBeVisible({ timeout: 25_000 });
    expect(fixture.git(destination, 'rev-parse', 'HEAD')).toBe(commit);
    expect(fixture.git(destination, 'branch', '--show-current')).toBe('');
  } finally {
    await runtime.stop();
    fixture.stop();
  }
});

test('a Git .repos preview preserves existing IDs and separates metadata import from checkout', async ({ page }) => {
  const { fixture, runtime, project } = await restoreFixture();
  try {
    const commit = fixture.git(fixture.project, 'rev-parse', 'main');
    await page.goto(runtime.launchURL);
    await page.getByRole('link', { name: 'Catalog sync', exact: true }).first().click();
    await page.locator('summary').filter({ hasText: 'Project to restore' }).click();
    const section = page.locator('details').filter({ has: page.locator('summary').getByText('Restore exact commits', { exact: true }) }).last();
    await section.locator('summary').click();
    await section.getByLabel('Restore manifest or Git .repos file').setInputFiles({
      name: 'projects.repos',
      mimeType: 'text/yaml',
      buffer: Buffer.from([
        'repositories:',
        '  company/service/frontend:',
        '    type: git',
        '    url: https://github.com/developer/project.git',
        '    version: ' + commit,
        '  tools/extra:',
        '    type: git',
        '    url: https://github.com/developer/project.git',
        '    version: refs/heads/main',
        ''
      ].join('\n'))
    });
    const stateFile = path.join(runtime.dataDirectory, 'state.json');
    const before = readFileSync(stateFile, 'utf8');
    const destination = path.join(runtime.workspaceRoot, 'tools', 'extra');
    const preview = commandResponse(page, 'workspace.repos-import', 'plan');
    await section.getByRole('button', { name: 'Review commit restore' }).click();
    expect((await (await preview).json()).ok).toBe(true);
    await expect(section.getByText('1 new repositories, 1 new folders, 1 existing entries')).toBeVisible({ timeout: 20_000 });
    expect(readFileSync(stateFile, 'utf8')).toBe(before);
    const metadata = commandResponse(page, 'workspace.repos-import', 'execute');
    await section.getByRole('button', { name: 'Import catalog entries' }).click();
    expect((await (await metadata).json()).ok).toBe(true);
    await expect(section.getByText('Catalog entries imported')).toBeVisible({ timeout: 20_000 });
    const snapshot = JSON.parse(readFileSync(stateFile, 'utf8'));
    expect(snapshot.catalog.workspaces[0].repositories.some(entity => entity.id === project.id)).toBe(true);
    expect(existsSync(destination)).toBe(false);
    const restored = section.getByRole('listitem').filter({ hasText: 'tools/extra' });
    const review = commandResponse(page, 'repo.clone', 'plan');
    await restored.getByRole('button', { name: 'Preview revision clone' }).click();
    expect((await (await review).json()).ok).toBe(true);
    const plan = page.getByRole('region', { name: 'Review planned changes' });
    await plan.getByRole('button', { name: 'Clone 1 repository', exact: true }).click();
    await expect(page.getByRole('region', { name: 'Clone complete', exact: true })).toBeVisible({ timeout: 25_000 });
    expect(fixture.git(destination, 'rev-parse', 'HEAD')).toBe(commit);
    expect(fixture.git(destination, 'branch', '--show-current')).toBe('');
    expect(existsSync(path.join(runtime.workspaceRoot, ...projectPath.split('/')))).toBe(false);
  } finally {
    await runtime.stop();
    fixture.stop();
  }
});

test('device setup restores a selected project only after approval and verifies it after reload', async ({ page }) => {
  const { fixture, runtime } = await restoreFixture();
  try {
    await page.goto(runtime.launchURL);
    await page.getByRole('link', { name: 'Set up this computer', exact: true }).click();
    const setup = page.locator('#setup');
    await setup.getByLabel('Setup mode').selectOption('selected');
    await setup.getByRole('checkbox', { name: projectPath, exact: true }).check();
    const setupRequest = commandResponse(page, 'setup.plan', 'execute');
    await setup.getByRole('button', { name: 'Review setup' }).click();
    const setupReport = (await (await setupRequest).json()).data;
    expect(validateContract('setup', setupReport)).toEqual([]);
    expect(setupReport.placements[0].next.kind).toBe('preview-clone');
    await expect(setup.locator('[data-next="preview-clone"]')).toContainText(projectPath);
    const apply = setup.getByRole('button', { name: 'Apply reviewed step' });
    await expect(apply).toBeDisabled();
    const checkout = path.join(runtime.workspaceRoot, projectPath, '.git');
    expect(existsSync(checkout)).toBe(false);
    await setup.getByLabel('I reviewed this step').check();
    await apply.click();
    await expect(setup.getByRole('status')).toContainText('Ready', { timeout: 20000 });
    expect(existsSync(checkout)).toBe(true);
    await page.reload();
    await setup.getByRole('button', { name: 'Resume setup' }).click();
    await expect(setup.getByRole('status')).toContainText('Ready');
    await expect(apply).toHaveCount(0);
  } finally {
    await runtime.stop();
    fixture.stop();
  }
});

test('a late saved review cannot replace a newer scan or authorize a changed selection', async ({ page }) => {
  test.setTimeout(60000);
  const { fixture, runtime } = await restoreFixture(true, true);
  const held = Promise.withResolvers<void>();
  const release = Promise.withResolvers<void>();
  const drained = Promise.withResolvers<void>();
  try {
    const batch = await reviewSavedProjects(page, runtime.launchURL, [projectPath, 'company/blog-copy']);
    let approvals = 0;
    await page.route('**/api/v1/commands', async route => {
      const body = route.request().postDataJSON();
      if (body.command === 'workspace.restore-apply') approvals++;
      if (body.command !== 'workspace.restore-overview' || !body.arguments.preferredOnly) return route.continue();
      const response = await route.fetch();
      held.resolve();
      await release.promise;
      try { await route.fulfill({ response }); } finally { drained.resolve(); }
    });
    await page.getByRole('button', { name: 'Check saved projects’ expected folders' }).click();
    await held.promise;
    await page.getByRole('button', { name: 'Review saved projects', exact: true }).click();
    await expect(batch.locator('[data-next="preview-clone"]')).toHaveCount(2);
    release.resolve();
    await drained.promise;
    await batch.getByRole('button', { name: 'Preview 2 new clones' }).click();
    const apply = page.getByRole('button', { name: 'Clone 2 repositories', exact: true });
    await expect(apply).toBeEnabled();
    const other = await page.context().newPage();
    await other.goto(page.url());
    await other.locator('summary').filter({hasText: 'Project to restore'}).click();
    const pick = other.getByRole('checkbox', { name: 'Select company/blog-copy for this device' });
    await expect(pick).toBeChecked();
    await pick.uncheck();
    await other.getByRole('button', {name: 'Save projects on this device'}).click();
    await expect(other.getByText('Restore selection saved on this device.')).toBeVisible();
    await expect(apply).toHaveCount(0, {timeout: 15000});
    await expect(batch).toHaveCount(0);
    expect(approvals).toBe(0);
    expect(existsSync(path.join(runtime.workspaceRoot, 'company'))).toBe(false);
    await other.close();
  } finally {
    release.resolve();
    await runtime.stop();
    fixture.stop();
  }
});

test('checkout evidence remains readable across six languages at phone and desktop widths', async ({page}) => {
  test.setTimeout(60000);
  const {fixture, runtime} = await restoreFixture();
  try {
    for (const name of ['alternative-worktree', 'copy']) {
      fixture.git(runtime.workspaceRoot, 'clone', fixture.project, name);
      fixture.git(path.join(runtime.workspaceRoot, name), 'remote', 'set-url', 'origin', 'git@github.com:Developer/Project.git');
    }
    const work = path.join(runtime.workspaceRoot, 'alternative-worktree');
    writeFileSync(path.join(work, 'draft.txt'), 'keep');
    const commit = fixture.git(work, 'rev-parse', 'HEAD');
    await page.route('**/api/v1/commands', async route => {
      if (route.request().postDataJSON().command !== 'workspace.restore-overview') return route.continue();
      const response = await route.fetch();
      const json = await response.json();
      const request = route.request().postDataJSON();
      expect(request.arguments.includeCheckoutHeads).toBe(true);
      expect(json.data.rows[0].checkoutHeads).toMatchObject({'alternative-worktree': commit, copy: commit});
      delete request.arguments.includeCheckoutHeads;
      const legacy = await route.fetch({ postData: request });
      const original = await legacy.json();
      expect(original.ok).toBe(true);
      expect(original.data.rows[0]).not.toHaveProperty('checkoutHeads');
      json.data.rows[0].previous = {state: 'remaining', path: 'previous-failed-location'};
      expect(validateContract('restore-overview', json.data)).toEqual([]);
      await route.fulfill({response, json});
    });
    await reviewSavedProjects(page, runtime.launchURL, [projectPath]);
    const row = page.locator('.batch-review [data-next="choose-checkout"]');
    const picker = page.locator('header select:has(option[lang="ko"])');
    for (const locale of ['en','ko','fr','es','hi','zh-Hans']) {
      await picker.selectOption(locale);
      await expect(page.locator('html')).toHaveAttribute('lang', locale);
      const text = JSON.parse(readFileSync(path.join(root,'frontend/locales',locale,'ui.json'),'utf8'));
      for (const width of [390,1365]) {
        await page.setViewportSize({width,height:900});
        await expect(row).toBeVisible();
        await expect(row).toContainText(text['restore.existingState']);
        await expect(row).toContainText(text['git.localChanges']);
        await expect(row).toContainText(text['restoreProgress.lastAttempt']);
        await expect(row).toContainText('previous-failed-location');
        await expect(row).toContainText('alternative-worktree');
        await expect(row.locator('.checkout-list li')).toHaveCount(2);
        await expect(row.getByText(commit, {exact:true})).toHaveCount(2);
        expect(await row.evaluate(el => el.scrollWidth <= el.clientWidth + 1 && el.getBoundingClientRect().right <= innerWidth + 1)).toBe(true);
      }
    }
    expect(readFileSync(path.join(work,'draft.txt'),'utf8')).toBe('keep');
  } finally {
    await runtime.stop();
    fixture.stop();
  }
});

test('leaving and returning to a workspace invalidates its in-flight saved review', async ({page}) => {
  const {fixture, runtime, workspaceId} = await restoreFixture();
  const held = Promise.withResolvers<void>();
  const release = Promise.withResolvers<void>();
  const drained = Promise.withResolvers<void>();
  try {
    const otherRoot = path.join(runtime.directory, 'other');
    mkdirSync(otherRoot);
    const other = JSON.parse(execFileSync(fixture.executable, ['workspace', 'create', '--root', otherRoot, '--yes', '--json'], {
      encoding: 'utf8', env: { ...process.env, ...fixture.environment, WARIGARI_DATA_DIR: runtime.dataDirectory }
    })).data.receipt.workspaceId;
    await page.goto(runtime.launchURL);
    await page.getByRole('link', {name:'Catalog sync', exact:true}).first().click();
    await page.locator('summary').filter({hasText:'Project to restore'}).click();
    const picker = page.getByRole('combobox', {name:'Workspace to restore'});
    await picker.selectOption(workspaceId);
    const pick = page.getByRole('checkbox', {name:'Select ' + projectPath + ' for this device'});
    await pick.check();
    await page.getByRole('button', {name:'Save projects on this device'}).click();
    await page.route('**/api/v1/commands', async route => {
      if (route.request().postDataJSON().command !== 'workspace.restore-overview') return route.continue();
      const response = await route.fetch();
      held.resolve();
      await release.promise;
      try { await route.fulfill({response}); } finally { drained.resolve(); }
    });
    await page.getByRole('button', {name:'Review saved projects', exact:true}).click();
    await held.promise;
    await picker.selectOption(other);
    await expect(pick).toHaveCount(0);
    await picker.selectOption(workspaceId);
    await expect(pick).toBeChecked();
    release.resolve();
    await drained.promise;
    await expect(page.locator('.batch-review')).toHaveCount(0);
    await expect(page.getByRole('region', {name:'Review planned changes'})).toHaveCount(0);
  } finally {
    release.resolve();
    await runtime.stop();
    fixture.stop();
  }
});
