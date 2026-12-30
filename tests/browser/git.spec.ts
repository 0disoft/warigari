import { test, expect } from '@playwright/test';
import { mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { startRuntime } from '../support/runtime.mjs';
import { fixture } from '../support/git-fixture.mjs';
import { openView } from '../support/browser-navigation';

function mockProjectPage<T extends { id: string }>(repositories: T[], args: { page?: number; selected?: string[] }) {
  const pageCount = Math.max(1, Math.ceil(repositories.length / 40));
  const page = Math.min(args.page ?? 1, pageCount);
  const selected = (args.selected ?? []).filter(id => repositories.some(repo => repo.id === id));
  return {
    page, pageCount, pageSize: 40, total: repositories.length, repositoryCount: repositories.length,
    linkedCount: repositories.length, hasGitHub: false, hasTags: false, tags: [], ancestors: [],
    rows: repositories.slice((page - 1) * 40, page * 40).map(repository => ({ kind: 'repo', depth: 0, repository })),
    selected, selectedLinked: selected, canExpand: false, canCollapse: false, focusParents: []
  };
}

for (const size of [100, 500]) {
  test(`renders the first project page before refreshing Git status for ${size} repositories`, async ({ page }) => {
    const runtime = await startRuntime();
    const gate = Promise.withResolvers<void>();
    const scopes: { cached?: boolean; all?: boolean; repositoryIds?: string[] }[] = [];
    try {
      const f = fixture(runtime);
      const repos = Array.from({ length: size }, (_, index) => ({
        id: 'repo-fixture-' + index, directoryName: 'project-' + index,
        desiredPath: 'project-' + index, actualPath: 'project-' + index,
        categoryId: null, identityVerified: true, unapplied: false
      }));
      await page.route('**/api/v1/commands', async route => {
        const request = route.request().postDataJSON();
        if (request.workspaceId !== f.workspace) return route.continue();
        if (request.command === 'workspace.project-tree') {
          return route.fulfill({ json: { apiVersion: 1, requestId: request.requestId, ok: true, status: 'succeeded',
            errors: [], data: mockProjectPage(repos, request.arguments) } });
        }
        if (request.command !== 'repo.status') return route.continue();
        scopes.push(request.arguments);
        await gate.promise;
        const rows = (request.arguments.repositoryIds ?? repos.map(repo => repo.id)).map((repositoryId: string) => ({
          repositoryId, branch: 'main', upstream: 'origin/main', incoming: 0, outgoing: 0,
          state: request.arguments.cached ? 'stale' : 'fresh', fetchedAt: null, dirty: false, error: null
        }));
        return route.fulfill({ json: {
          apiVersion: 1, requestId: request.requestId, ok: true, status: 'succeeded', errors: [], data: { repositories: rows }
        } });
      });
      await page.goto(runtime.launchURL);
      await openView(page, 'Projects');
      await page.getByLabel('Workspace to manage').selectOption(f.workspace);
      const table = page.getByRole('table', { name: 'Project hierarchy' });
      await expect(table.locator('.git-repository')).toHaveCount(40);
      await expect(table.getByText('unknown', { exact: true }).first()).toBeVisible();
      await expect.poll(() => scopes[0]?.repositoryIds?.length).toBe(40);
      gate.resolve();
      await expect.poll(() => scopes.filter(scope => !scope.cached).length).toBeGreaterThanOrEqual(1);
      expect(scopes[0].repositoryIds).toEqual(repos.slice(0, 40).map(repo => repo.id));
      const pagination = page.getByRole('navigation', { name: 'Project list pages' }).first();
      await pagination.getByRole('button', { name: 'Next' }).click();
      await expect(table.locator('.git-repository').first()).toHaveAttribute('data-path', 'project-40');
      await expect.poll(() => scopes.some(scope => !scope.cached && scope.repositoryIds?.includes('repo-fixture-40'))).toBe(true);
      expect(scopes.every(scope => scope.repositoryIds?.length === 40)).toBe(true);
      await page.getByRole('button', { name: 'Refresh Git status', exact: true }).click();
      await expect.poll(() => scopes.some(scope => scope.all === true)).toBe(true);
    } finally {
      gate.resolve();
      await page.unrouteAll({ behavior: 'wait' });
      await runtime.stop();
    }
  });
}

test('Fetch all processes the repositories after the first bounded batch', async ({ page }) => {
  const runtime = await startRuntime();
  const requests: string[][] = [];
  let releaseLast!: () => void;
  const lastAllowed = new Promise<void>(resolve => { releaseLast = resolve; });
  try {
    const f = fixture(runtime);
    const repositories = Array.from({ length: 129 }, (_, index) => ({
      id: 'repo-fixture-' + index,
      directoryName: 'project-' + index,
      desiredPath: 'project-' + index,
      actualPath: 'project-' + index,
      categoryId: null,
      identityVerified: true,
      unapplied: false
    }));
    await page.route('**/api/v1/commands', async route => {
      const request = route.request().postDataJSON();
      if (request.workspaceId !== f.workspace) return route.continue();
      const envelope = { apiVersion: 1, requestId: request.requestId, ok: true, status: 'succeeded', errors: [] };
      if (request.command === 'workspace.project-tree') {
        const data = request.arguments.view === 'linked'
          ? { repositoryIds: repositories.map(repo => repo.id) }
          : mockProjectPage(repositories, request.arguments);
        return route.fulfill({ json: { ...envelope, data } });
      }
      if (request.command !== 'repo.fetch') return route.continue();
      const ids: string[] = request.arguments.repositoryIds;
      requests.push(ids);
      const first = requests.length === 1;
      if (!first) await lastAllowed;
      return route.fulfill({ json: {
        ...envelope,
        ...(first ? { ok: false, status: 'partially-succeeded', errors: [{ code: 'PARTIAL_FAILURE', message: 'One fixture failed' }] } : {}),
        data: {
          id: 'op-fixture-' + requests.length,
          state: first ? 'partially-succeeded' : 'succeeded',
          items: ids.map((entityId, index) => ({ entityId, status: first && index === 0 ? 'failed' : 'succeeded', error: null }))
        }
      } });
    });
    await page.goto(runtime.launchURL);
    await openView(page, 'Projects');
    await page.getByLabel('Workspace to manage').selectOption(f.workspace);
    const panel = page.locator('#git-work');
    await panel.getByRole('button', { name: 'Fetch all', exact: true }).click();
    await expect(panel.getByText('128 of 129 repositories finished')).toBeVisible();
    await expect.poll(() => requests.length).toBe(2);
    expect(requests.map(ids => ids.length)).toEqual([128, 1]);
    expect(requests.flat()).toEqual(repositories.map(repo => repo.id));
    releaseLast();
    await expect(panel.getByText('129 of 129 repositories finished')).toBeVisible();
    await expect(panel.getByText('Succeeded: 128 · Failed: 1 · Cancelled: 0')).toBeVisible();
  } finally {
    releaseLast();
    await page.unrouteAll({ behavior: 'wait' });
    await runtime.stop();
  }
});

test('the UI previews Git fetch, reports counts, and preserves dirty work on pull', async ({
  page
}) => {
  const runtime = await startRuntime();
  const errors: string[] = [];
  page.on('pageerror', (e) => errors.push(e.message));
  try {
    const f = fixture(runtime);
    const statusRequests: boolean[] = [];
    page.on('request', request => {
      if (!request.url().endsWith('/api/v1/commands')) return;
      const body = request.postDataJSON();
      if (body?.command === 'repo.status' && body.workspaceId === f.workspace) {
        statusRequests.push(body.arguments.cached === true);
      }
    });
    await page.clock.install();
    await page.goto(runtime.launchURL);
    await openView(page, 'Projects');
    await page.getByLabel('Workspace to manage').selectOption(f.workspace);
    const panel = page.locator('#git-work');
    await expect(panel.getByText(/Incoming known: 0 · Outgoing known: 0/)).toBeVisible();
    await expect(panel.getByRole('button', { name: 'Preview selected Git work' })).toBeDisabled();
    await panel.getByRole('checkbox', { name: 'Select all visible repositories' }).check();
    await expect(panel.getByRole('checkbox', { name: 'Select repository project' })).toBeChecked();
    await panel.getByLabel('Search projects').fill('hidden-by-search');
    await expect(panel.getByRole('button', { name: 'Preview selected Git work' })).toBeEnabled();
    await panel.getByLabel('Search projects').clear();
    await panel.locator('.git-repository input[type=checkbox]').check();
    await panel.getByRole('button', { name: 'Preview selected Git work' }).click();
    await expect(panel.getByRole('heading', { name: 'Review Git work' })).toBeVisible();
    await expect(panel.getByRole('region', { name: 'Review Git work' })).toBeFocused();
    expect(statusRequests).toEqual([true, false]);
    statusRequests.length = 0;
    let deliver: () => void;
    const allowed = new Promise<void>(resolve => { deliver = resolve; });
    const recorded = Promise.withResolvers<void>();
    const deferResult = async (route: import('@playwright/test').Route) => {
      if (route.request().postDataJSON()?.command !== 'plan.apply') return route.continue();
      const response = await route.fetch();
      recorded.resolve();
      await allowed;
      await route.fulfill({ response });
    };
    await page.route('**/api/v1/commands', deferResult);
    try {
      await panel.getByRole('button', { name: 'Apply Git plan' }).click();
      const progress = panel.getByRole('region', { name: 'Git progress' });
      await expect(progress.getByText('project', { exact: true })).toBeVisible();
      await recorded.promise;
      await page.clock.runFor(1600);
      await expect(progress.getByText('1 of 1 repositories finished')).toBeVisible();
    } finally {
      deliver!();
    }
    await expect(panel.getByRole('heading', { name: 'Git result: succeeded' })).toBeVisible();
    await page.unroute('**/api/v1/commands', deferResult);
    await expect(page.getByRole('status').filter({ hasText: 'Git fetch complete.' })).toBeVisible();
    await expect.poll(() => statusRequests.length).toBe(1);
    await expect(panel.getByRole('button', { name: 'Refresh Git status' })).toBeEnabled();
    // The debounced invalidation must not queue a second full refresh.
    await page.clock.runFor(360);
    expect(statusRequests).toEqual([false]);
    await expect(panel.getByText('Git status checked', { exact: false }).locator('time')).toHaveAttribute('datetime', /^\d{4}-/);
    await expect(panel.getByText('Project paths checked', { exact: false }).locator('time')).toHaveAttribute('datetime', /^\d{4}-/);
    await expect(panel.getByRole('button', { name: 'Refresh Git status' })).toHaveAttribute('title', /local Git status/);
    await expect(panel.getByRole('button', { name: 'Refresh project paths' })).toHaveAttribute('title', /local folder bindings/);
    await panel.getByRole('button', { name: 'Refresh Git status' }).click();
    await expect(panel.locator('.git-repository').getByText('Clean', { exact: true })).toBeVisible();
    writeFileSync(path.join(f.directory, 'untracked'), 'preserved');
    await panel.getByLabel('Git operation').selectOption('pull');
    await panel.getByRole('button', { name: 'Preview selected Git work' }).click();
    await panel.getByRole('button', { name: 'Apply Git plan' }).click();
    await expect(panel.getByRole('heading', { name: 'Git result: failed' })).toBeVisible();
    await expect(page.getByRole('status').filter({ hasText: 'Git pull failed.' })).toBeVisible();
    await expect(panel.getByRole('alert')).toBeVisible();
    await page.getByRole('button', { name: 'Dismiss Git pull notification' }).click();
    await expect(panel.getByRole('alert')).toBeVisible();
    await expect(panel.getByText('Succeeded: 0 · Failed: 1 · Cancelled: 0')).toBeVisible();
    await panel.getByRole('button', { name: 'Preview failed items retry' }).click();
    await expect(panel.getByRole('heading', { name: 'Preview failed items retry' })).toBeVisible();
    await expect(panel.getByRole('region', { name: 'Review Git work' }).getByText('project', { exact: true })).toBeVisible();
    await panel.getByRole('button', { name: 'Close preview' }).click();
    await panel.getByRole('link', { name: 'View this operation in history' }).click();
    await expect(page).toHaveURL(/operation=op_/);
    await page.getByRole('button', { name: 'Refresh operation history' }).click();
    const history = page.getByRole('region', { name: 'Needs attention' });
    const finished = page.getByRole('region', { name: 'Finished operations' });
    const failed = history.locator('[data-operation]').filter({ has: page.getByRole('heading', { name: 'Git Pull', exact: true }) });
    await expect(failed).toHaveCount(1);
    await expect(failed.getByRole('checkbox')).not.toBeChecked();
    await expect(failed.getByRole('button', { name: 'Preview selected retry' })).toBeDisabled();
    await expect(finished.getByRole('heading', { name: 'Git Fetch', exact: true })).toBeVisible();
    await expect(finished.getByRole('checkbox')).toHaveCount(0);
    const historySearch = finished.getByRole('searchbox', { name: 'Search finished operations' });
    await historySearch.fill('no-such-operation');
    await expect(finished.getByText('No finished operations match these filters.')).toBeVisible();
    await historySearch.fill('proje');
    await expect(finished.getByRole('heading', { name: 'Git Fetch', exact: true })).toBeVisible();
    await finished.getByLabel('From date').fill('2999-01-01');
    await expect(finished.getByText('No finished operations match these filters.')).toBeVisible();
    await finished.getByLabel('Through date').fill('2000-01-01');
    await expect(finished.getByRole('alert')).toContainText('The through date must be on or after');
    await finished.getByRole('button', { name: 'Clear filters' }).click();
    await expect(finished.getByRole('heading', { name: 'Git Fetch', exact: true })).toBeVisible();
    await failed.getByRole('checkbox').check();
    await failed.getByRole('button', { name: 'Preview selected retry' }).click();
    await expect(history.locator('.plan-preview .root-path')).toContainText('project');
    await history.getByRole('button', { name: 'Apply Git retry plan' }).click();
    await expect(failed).toHaveCount(2);
    await expect(page.getByRole('status').filter({ hasText: 'Git retry failed.' })).toBeVisible();
    await expect(history.locator('input[type=checkbox]:checked')).toHaveCount(1);

    await page.evaluate(() => window.scrollTo(0, 0));
    await page.screenshot({ path: 'test-results/phase-6-git-desktop.png', fullPage: true });
    await page.setViewportSize({ width: 390, height: 844 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
      true
    );
    await page.screenshot({ path: 'test-results/phase-6-git-mobile.png', fullPage: true });
    expect(errors).toEqual([]);
  } finally {
    await runtime.stop();
  }
});

test('project status filters distinguish outgoing, incoming, and uncommitted work', async ({ page }) => {
  const runtime = await startRuntime();
  try {
    const f = fixture(runtime);
    const workspace = ['--workspace', f.workspace];
    const remote = f.git(f.directory, ['remote', 'get-url', 'origin']);
    const author = ['-c', 'user.name=Fixture', '-c', 'user.email=fixture@example.invalid'];
    expect(f.cli(['category', 'add', '--name', 'Tools', ...workspace, '--yes']).ok).toBe(true);
    const category = f.cli(['category', 'list', ...workspace]).data.categories[0].id;
    const cloneProject = (name: string) => {
      const relative = `Tools/${name}`;
      f.git(runtime.workspaceRoot, ['clone', remote, relative]);
      expect(f.cli(['repo', 'add', '--path', relative, '--category', category, ...workspace, '--yes']).ok).toBe(true);
      return path.join(runtime.workspaceRoot, relative);
    };
    const outgoing = cloneProject('needs-push');
    const incoming = cloneProject('needs-pull');
    const dirty = cloneProject('local-edits');
    f.git(outgoing, [...author, 'commit', '--allow-empty', '-m', 'local commit']);
    f.git(dirty, ['branch', '--unset-upstream']);
    writeFileSync(path.join(dirty, 'new-file'), 'uncommitted content');
    f.git(runtime.directory, ['clone', remote, 'peer']);
    const peer = path.join(runtime.directory, 'peer');
    f.git(peer, [...author, 'commit', '--allow-empty', '-m', 'remote commit']);
    f.git(peer, ['push', 'origin', 'main']);
    f.git(incoming, ['fetch', 'origin']);

    await page.goto(runtime.launchURL);
    await openView(page, 'Projects');
    const panel = page.locator('#git-work');
    const table = panel.getByRole('table', { name: 'Project hierarchy' });
    const repoRows = table.locator('.git-repository');
    const statuses = panel.getByRole('combobox', { name: 'Filter by Git status' });
    await expect(panel.getByText(/Incoming known: 1 · Outgoing known: 1 · Unknown: 1/)).toBeVisible();
    await expect(repoRows).toHaveCount(4);
    for (const [column, highest] of [['Incoming', 'Tools/needs-pull'], ['Outgoing', 'Tools/needs-push']]) {
      const header = table.getByRole('columnheader', { name: 'Sort by ' + column });
      const sort = header.getByRole('button');
      const nested = table.locator('.git-repository[data-path^="Tools/"]');
      await sort.click();
      await expect(header).toHaveAttribute('aria-sort', 'descending');
      await expect(nested.first()).toHaveAttribute('data-path', highest);
      await sort.click();
      await expect(header).toHaveAttribute('aria-sort', 'ascending');
      await expect(nested.last()).toHaveAttribute('data-path', highest);
      await sort.click();
      await expect(header).toHaveAttribute('aria-sort', 'none');
    }
    await table.getByRole('button', { name: 'Collapse Tools', exact: true }).click();

    await statuses.selectOption({ label: 'Has outgoing commits' });
    await expect(repoRows).toHaveCount(1);
    await expect(repoRows.first()).toHaveAttribute('data-path', 'Tools/needs-push');
    await expect(table.getByRole('button', { name: 'Collapse Tools', exact: true })).toBeVisible();
    await panel.getByRole('checkbox', { name: 'Select all visible repositories' }).check();
    await expect(panel.getByRole('checkbox', { name: 'Select repository Tools/needs-push' })).toBeChecked();

    await statuses.selectOption({ label: 'Has incoming commits' });
    await expect(repoRows).toHaveCount(1);
    await expect(repoRows.first()).toHaveAttribute('data-path', 'Tools/needs-pull');
    await expect(panel.getByRole('checkbox', { name: 'Select repository Tools/needs-pull' })).not.toBeChecked();
    const search = panel.getByLabel('Search projects');
    await search.fill('needs-push');
    await expect(table.locator('tbody tr')).toHaveCount(0);
    await search.clear();

    await page.getByRole('combobox', { name: 'Language', exact: true }).selectOption('ko');
    const koreanStatuses = panel.getByRole('combobox', { name: 'Git 상태로 필터링' });
    await koreanStatuses.selectOption({ label: '커밋하지 않은 변경 있음' });
    await expect(panel.locator('.git-repository')).toHaveCount(1);
    await expect(panel.locator('.git-repository').first()).toHaveAttribute('data-path', 'Tools/local-edits');
    await koreanStatuses.selectOption({ label: '모든 Git 상태' });
    await expect(panel.getByRole('button', { name: 'Tools 펼치기', exact: true })).toBeVisible();
  } finally {
    await runtime.stop();
  }
});

function savedReport(directory: string, workspaceId: string, size: number, verified?: number) {
  const planId = 'plan_00000000-0000-4000-8000-000000000001';
  const folder = path.join(directory, 'workspace-updates');
  mkdirSync(folder, { recursive: true });
  const report = {
    planId, workspaceId, state: 'complete', catalog: 'disconnected', operations: [], concurrency: 4,
    projects: Array.from({ length: size }, (_, i) => ({
      repositoryId: 'repo_00000000-0000-4000-8000-' + String(i).padStart(12, '0'),
      path: 'development/project-' + i, state: verified !== undefined || i % 2 ? 'current' : 'updated',
      branch: 'main', upstream: 'origin/main', head: i.toString(16).padStart(40, '0'), outgoing: 0, incoming: 0
    }))
  };
  const intent = verified === undefined ? undefined : {
    Version: 1, ID: planId, Workspace: workspaceId, Fetch: true, Concurrency: 4,
    Targets: Object.fromEntries(report.projects.map(row => [row.repositoryId, 'original'])),
    Observations: report.projects.map(({repositoryId}, i) => ({
      repositoryId, state: 'current', remote: i < verified ? 'verified' : 'unchecked',
      remoteCheckedAt: i < verified ? '2026-11-20T10:00:00Z' : undefined
    }))
  };
  writeFileSync(path.join(folder, planId + '.json'), JSON.stringify({ Version: 1, Report: report, Groups: [], intent }));
}

test('remote coverage includes the last page and survives filtering', async ({ page }) => {
  const runtime = await startRuntime();
  try {
    const f = fixture(runtime);
    savedReport(runtime.dataDirectory, f.workspace, 13, 12);
    const base = ['workspace', 'update-page', '-w', f.workspace];
    const report = f.cli(base).data;
    expect(report).not.toHaveProperty('coverage');
    const totals = { total: 13, verified: 12, failed: 0, unchecked: 1, legacy: false, latestVerifiedAt: '2026-11-20T10:00:00Z' };
    expect(f.cli([...base, '--include-coverage']).data.coverage).toEqual(totals);
    expect(f.cli(['workspace', 'update-flow', '-w', f.workspace, '--report', report.planId, '--include-coverage']).data.coverage).toEqual(totals);
    await page.goto(runtime.launchURL);
    await openView(page, 'Overview');
    const panel = page.locator('.workspace-update');
    const last = panel.getByRole('button', { name: 'Last update report' });
    await last.click();
    const summary = panel.locator('.coverage');
    await expect(summary).toContainText('Remote verified 12/13');
    await expect(summary.locator('time')).toHaveAttribute('datetime', totals.latestVerifiedAt);
    await expect(panel).not.toContainText('No repositories to pull.');
    await panel.getByRole('button', { name: 'Matches tracking branch (13)' }).click();
    await panel.getByRole('button', { name: 'Next', exact: true }).click();
    await expect(panel.locator('article')).toHaveCount(1);
    await expect(summary).toContainText('Remote not verified 1');
    savedReport(runtime.dataDirectory, f.workspace, 13, 13);
    await last.click();
    await expect(panel).toContainText('No repositories to pull.');
    savedReport(runtime.dataDirectory, f.workspace, 0, 0);
    await last.click();
    await expect(summary).toHaveText('No repositories were selected.');
    await expect(panel).not.toContainText('No repositories to pull.');
  } finally { await runtime.stop(); }
});

test('saved update pages use full counts, keep source order and reset on revision change', async ({ page }) => {
  const runtime = await startRuntime();
  try {
    const f = fixture(runtime);
    savedReport(runtime.dataDirectory, f.workspace, 500);
    const first = f.cli(['workspace', 'update-page', '-w', f.workspace]).data;
    expect(first.counts).toEqual({ updated: 250, current: 250 });
    const second = f.cli(['workspace', 'update-page', '-w', f.workspace, '--report', first.planId,
      '--revision', first.revision, '--page', '2', '--state', 'updated']).data;
    expect(second.projects[0].path).toBe('development/project-24');
    expect(f.cli(['workspace', 'update', '-w', f.workspace, '--latest']).data.projects).toHaveLength(500);
    await page.goto(runtime.launchURL);
    await openView(page, 'Overview');
    const panel = page.locator('.workspace-update');
    await expect(panel.getByRole('button', { name: 'Fetch and review' })).toBeVisible();
    await panel.getByRole('button', { name: 'Last update report' }).click();
    await expect(panel.locator('article')).toHaveCount(12);
    await expect(panel.locator('.coverage')).toContainText('older report');
    await expect(panel.locator('article').nth(1)).toContainText('project-1');
    await panel.getByRole('button', { name: 'Updated (250)' }).click();
    await expect(panel.locator('article').nth(1)).toContainText('project-2');
    await panel.getByRole('button', { name: 'Next', exact: true }).click();
    await expect(panel.locator('article').first()).toContainText('project-24');
    savedReport(runtime.dataDirectory, f.workspace, 100);
    await panel.getByRole('button', { name: 'Next', exact: true }).click();
    await expect(panel.locator('article').nth(1)).toContainText('project-1');
    await expect(panel.getByRole('button', { name: 'Updated (50)' })).toHaveAttribute('aria-pressed', 'false');
    await expect(panel.getByRole('button', { name: 'Previous', exact: true })).toBeDisabled();
  } finally { await runtime.stop(); }
});

test('measure click to first saved update row against a baseline executable', async ({ browser }) => {
  test.skip(!process.env.WARIGARI_UPDATE_BASELINE, 'Set WARIGARI_UPDATE_BASELINE to a local baseline executable.');
  test.setTimeout(120_000);
  const runs = [];
  try {
    for (const executable of [process.env.WARIGARI_UPDATE_BASELINE, undefined]) {
      const runtime = await startRuntime({ executable, uiArgs: ['--no-auto-sync'] });
      const page = await browser.newPage();
      const f = fixture(runtime);
      await page.goto(runtime.launchURL);
      await openView(page, 'Overview');
      const panel = page.locator('.workspace-update');
      await expect(panel).toBeVisible();
      if (await panel.evaluate(node => node instanceof HTMLDetailsElement && !node.open)) {
        await panel.locator('summary').click();
      }
      await expect(panel.getByRole('button', { name: 'Fetch and review' })).toBeVisible();
      const button = panel.getByRole('button', { name: 'Last update report' });
      await expect(button).toBeEnabled();
      runs.push({ runtime, page, button, workspace: f.workspace, times: [] as number[], requests: 0, bytes: 0 });
      const run = runs.at(-1)!;
      page.on('response', async response => {
        if (!response.url().endsWith('/api/v1/commands')) return;
        if (!['workspace.update', 'workspace.update-page'].includes(response.request().postDataJSON().command)) return;
        run.requests++;
        run.bytes = (await response.body()).length;
      });
    }
    for (const size of [100, 500, 2000]) {
      for (const r of runs) {
        r.times = []; r.requests = 0; r.bytes = 0;
        savedReport(r.runtime.dataDirectory, r.workspace, size);
      }
      for (let i = 0; i < 35; i++) {
        for (const run of i % 2 ? runs : [...runs].reverse()) {
          const elapsed = await run.button.evaluate(node => new Promise<number>(resolve => {
            const button = node as HTMLButtonElement;
            const panel = button.closest('.workspace-update')!;
            const observer = new MutationObserver(() => {
              if (button.disabled || !panel.querySelector('article a')?.textContent) return;
              observer.disconnect();
              resolve(performance.now() - start);
            });
            observer.observe(panel, { attributes: true, childList: true, subtree: true });
            const start = performance.now();
            button.click();
          }));
          if (i >= 5) run.times.push(elapsed);
        }
      }
      for (const r of runs) { expect(r.requests).toBe(35); expect(r.bytes).toBeGreaterThan(0); }
      const [full, paged] = runs.map(r => r.times.sort((a,b) => a-b)[28]);
      console.log(JSON.stringify({ size, full, paged, improvement: 100*(1-paged/full), bytes: runs.map(r => r.bytes), requests: runs.map(r => r.requests) }));
    }
  } finally {
    for (const { runtime, page } of runs) { await page.close(); await runtime.stop(); }
  }
});
