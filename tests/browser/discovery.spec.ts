import { test, expect } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { startRuntime, binary } from '../support/runtime.mjs';
import { openView } from '../support/browser-navigation';

test('the scan registers a fork only after choosing its catalog remote', async ({ page }) => {
  const runtime = await startRuntime();
  try {
    const dir = path.join(runtime.workspaceRoot, 'fork');
    execFileSync('git', ['init', '--template=', '--initial-branch=main', dir]);
    execFileSync('git', ['-C', dir, 'remote', 'add', 'origin', 'https://github.com/example/fork.git']);
    execFileSync('git', ['-C', dir, 'remote', 'add', 'upstream', 'https://github.com/parent/project.git']);
    const config = path.join(dir, '.git', 'config');
    const reviewedConfig = readFileSync(config, 'utf8');
    writeFileSync(path.join(dir, 'draft.txt'), 'keep this draft');
    const created = JSON.parse(execFileSync(binary, ['workspace', 'create', '--root', runtime.workspaceRoot, '--yes', '--json'], {
      encoding: 'utf8', env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory }
    }));
    await page.goto(runtime.launchURL);
    await openView(page, 'Projects');
    await page.getByLabel('Workspace to manage').selectOption(created.data.receipt.workspaceId);
    await page.getByRole('button', { name: 'Scan folders', exact: true }).click();
    await page.getByRole('button', { name: 'Start scan', exact: true }).click();
    const row = page.locator('.scan-candidate').filter({ has: page.getByLabel('Catalog repository for fork') });
    await expect(row.getByRole('checkbox')).toBeDisabled();
    await row.getByLabel('Catalog repository for fork').selectOption('origin');
    await row.getByRole('checkbox').check();
    await page.getByRole('button', { name: 'Preview registration (1)', exact: true }).click();
    await page.getByRole('button', { name: 'Apply registration', exact: true }).click();
    await expect(page.getByText('Selected folders registered. Project files stay in place.')).toBeVisible();
    const state = JSON.parse(readFileSync(path.join(runtime.dataDirectory, 'state.json'), 'utf8'));
    expect(state.catalog.workspaces[0].repositories[0].github).toEqual({
      host: 'github.com', owner: 'example', name: 'fork'
    });
    expect(readFileSync(config, 'utf8')).toBe(reviewedConfig);
    expect(readFileSync(path.join(dir, 'draft.txt'), 'utf8')).toBe('keep this draft');
  } finally {
    await runtime.stop();
  }
});

test('the browser previews and registers selected discoveries while retaining project content', async ({
  page
}) => {
  const runtime = await startRuntime();
  const errors: string[] = [];
  page.on('pageerror', (error) => errors.push(error.message));
  try {
    const repo = path.join(runtime.workspaceRoot, 'personal', 'project');
    mkdirSync(repo, { recursive: true });
    const gitEnv = Object.fromEntries(
      Object.entries(process.env).filter(([key]) => !key.toUpperCase().startsWith('GIT_'))
    );
    execFileSync('git', ['init', '--template=', '--initial-branch=main', repo], { env: gitEnv });
    writeFileSync(
      path.join(repo, '.git', 'config'),
      '[core]\n repositoryformatversion = 0\n bare = false\n[remote "origin"]\n url = git@github.com:example/project.git\n'
    );
    mkdirSync(path.join(repo, 'src', 'hidden-inside-repo'), { recursive: true });
    mkdirSync(path.join(runtime.workspaceRoot, 'empty'));
    mkdirSync(path.join(runtime.workspaceRoot, 'node_modules', 'ignored'), { recursive: true });
    const marker = path.join(repo, 'uncommitted.txt');
    writeFileSync(marker, 'preserved content');
    const created = JSON.parse(
      execFileSync(
        binary,
        ['workspace', 'create', '--root', runtime.workspaceRoot, '--yes', '--json'],
        { encoding: 'utf8', env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory } }
      )
    );
    await page.goto(runtime.launchURL);
    await openView(page, 'Projects');
    await page.getByLabel('Workspace to manage').selectOption(created.data.receipt.workspaceId);
    await page.getByRole('button', { name: 'Scan folders', exact: true }).click();
    await expect(page.getByRole('region', { name: /Discover projects in/ }).getByText(runtime.workspaceRoot, { exact: true })).toBeVisible();
    await expect(page.getByLabel('Additional ignore patterns, one per line')).toBeHidden();
    await page.getByText('Scan exclusions', { exact: true }).click();
    await expect(page.getByLabel('Additional ignore patterns, one per line')).toBeVisible();
    await page.getByText('Scan exclusions', { exact: true }).click();
    await page.getByRole('button', { name: 'Start scan', exact: true }).click();
    await expect(page.getByText(/Discovery complete/)).toBeVisible();
    await expect(page.getByRole('status').filter({ hasText: 'Folder scan complete.' })).toBeVisible();
    await expect(page.locator('.scan-candidate')).toHaveCount(3);
    await expect(
      page.locator('.scan-candidate').filter({ hasText: 'hidden-inside-repo' })
    ).toHaveCount(0);
    const repository = page
      .locator('.scan-candidate')
      .filter({ has: page.getByText('personal/project', { exact: true }) });
    await page.getByLabel('Result type').selectOption('repository');
    await expect(page.locator('.scan-candidate')).toHaveCount(1);
    await page.getByRole('searchbox', { name: 'Search scan results' }).fill('example/project');
    await expect(repository).toBeVisible();
    await page.getByRole('checkbox', { name: 'Select visible items ready to register' }).check();
    await expect(repository.getByRole('checkbox')).toBeChecked();
    await page.getByRole('searchbox', { name: 'Search scan results' }).fill('missing');
    await expect(page.getByText('No results match these filters.')).toBeVisible();
    await page.getByRole('button', { name: 'Preview registration (1)', exact: true }).click();
    await expect(page.getByRole('heading', { name: 'Review selected registration' })).toBeVisible();
    await expect(page.getByRole('region', { name: 'Review selected registration' })).toBeFocused();
    await expect(page.getByText('Resulting registered paths (2)')).toBeVisible();
    await page.screenshot({
      path: 'test-results/phase-4-registration-preview.png',
      fullPage: true
    });
    await page.getByRole('button', { name: 'Apply registration', exact: true }).click();
    await expect(
      page.getByText('Selected folders registered. Project files stay in place.')
    ).toBeVisible();
    await openView(page, 'Workspaces');
    await expect(page.getByRole('status').filter({ hasText: 'Project registration complete.' })).toBeVisible();
    await expect(page.getByText('1 categories · 1 repositories · 2 bound folders')).toBeVisible();
    expect(readFileSync(marker, 'utf8')).toBe('preserved content');
    await openView(page, 'Projects');
    await page.getByRole('button', { name: 'Scan folders', exact: true }).click();
    await expect(page.getByLabel('Additional ignore patterns, one per line')).toBeHidden();
    await page.getByRole('button', { name: 'Start scan', exact: true }).click();
    await page.getByLabel('Registration status').selectOption('existing');
    await expect(page.getByText('Already registered', { exact: true })).toHaveCount(2);
    await expect(page.getByRole('checkbox', { name: 'Select visible items ready to register' })).toBeDisabled();
    await expect(page.locator('.scan-candidate input:disabled')).toHaveCount(2);
    await page.setViewportSize({ width: 390, height: 844 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
      true
    );
    await page.screenshot({ path: 'test-results/phase-4-discovery-mobile.png', fullPage: true });
    expect(errors).toEqual([]);
  } finally {
    await runtime.stop();
  }
});

test('the browser registers a GitLab.com project selected from mixed remotes', async ({ page }) => {
  const runtime = await startRuntime();
  try {
    const dir = path.join(runtime.workspaceRoot, 'mixed');
    execFileSync('git', ['init', '--template=', '--initial-branch=main', dir]);
    execFileSync('git', ['-C', dir, 'remote', 'add', 'origin', 'git@gitlab.com:team/subgroup/project.git']);
    execFileSync('git', ['-C', dir, 'remote', 'add', 'upstream', 'https://github.com/example/project.git']);
    const env = { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory };
    const created = JSON.parse(execFileSync(binary, ['workspace', 'create', '--root', runtime.workspaceRoot, '--yes', '--json'], {
      encoding: 'utf8', env
    }));
    const workspaceId = created.data.receipt.workspaceId;
    await page.goto(runtime.launchURL);
    await openView(page, 'Projects');
    await page.getByLabel('Workspace to manage').selectOption(workspaceId);
    await page.getByRole('button', { name: 'Scan folders', exact: true }).click();
    await page.getByRole('button', { name: 'Start scan', exact: true }).click();
    await page.getByRole('searchbox', { name: 'Search scan results' }).fill('team/subgroup/project');
    const choice = page.getByLabel('Catalog repository for mixed');
    const row = page.locator('.scan-candidate').filter({ has: choice });
    await expect(row.getByRole('checkbox')).toBeDisabled();
    await choice.selectOption({ label: 'origin · GitLab · team/subgroup/project' });
    await row.getByRole('checkbox').check();
    await page.getByRole('button', { name: 'Preview registration (1)', exact: true }).click();
    await page.getByRole('button', { name: 'Apply registration', exact: true }).click();
    await expect(page.getByText('Selected folders registered. Project files stay in place.')).toBeVisible();
    const state = JSON.parse(readFileSync(path.join(runtime.dataDirectory, 'state.json'), 'utf8'));
    const repository = state.catalog.workspaces[0].repositories[0];
    expect(repository.github).toBeNull();
    const mapping = JSON.parse(execFileSync(binary, ['repo', 'gitlab', repository.id, '--workspace', workspaceId, '--json'], {
      encoding: 'utf8', env
    }));
    expect(mapping.data.project).toBe('team/subgroup/project');
  } finally {
    await runtime.stop();
  }
});

test('exclude targets only the chosen path, including pattern characters', async ({ page }) => {
  const runtime = await startRuntime();
  try {
    const targets = ['[ab]', '#notes', '!keep', 'demo'];
    const others = ['a', 'team', 'team/demo'];
    for (const name of [...targets, ...others]) mkdirSync(path.join(runtime.workspaceRoot, name), { recursive: true });
    execFileSync(binary, ['workspace', 'create', '--root', runtime.workspaceRoot, '--yes', '--json'], {
      env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory }
    });
    await page.goto(runtime.launchURL);
    await openView(page, 'Projects');
    await page.getByRole('button', { name: 'Scan folders', exact: true }).click();
    const scan = page.getByRole('button', { name: 'Start scan', exact: true });
    await scan.click();
    const rows = page.locator('.scan-candidate');
    await expect(rows).toHaveCount(targets.length + others.length);
    for (const name of targets) {
      await rows.filter({ has: page.getByText(name, { exact: true }) }).getByRole('button', { name: 'Exclude' }).click();
    }
    await scan.click();
    await expect(page.getByText(/Discovery complete/)).toBeVisible();
    await expect.poll(async () => (await rows.locator('strong').allTextContents()).sort()).toEqual(others);
  } finally {
    await runtime.stop();
  }
});

test('exclude preserves leading spaces in existing scan patterns', async ({ page }) => {
  const runtime = await startRuntime();
  try {
    for (const name of [' notes', 'notes', 'other']) mkdirSync(path.join(runtime.workspaceRoot, name));
    execFileSync(binary, ['workspace', 'create', '--root', runtime.workspaceRoot, '--yes', '--json'], {
      env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory }
    });
    await page.goto(runtime.launchURL);
    await openView(page, 'Projects');
    await page.getByRole('button', { name: 'Scan folders', exact: true }).click();
    await page.getByText('Scan exclusions', { exact: true }).click();
    const patterns = page.getByLabel('Additional ignore patterns, one per line');
    await patterns.fill(' notes');
    const scan = page.getByRole('button', { name: 'Start scan', exact: true });
    const paths = page.locator('.scan-candidate strong');
    await scan.click();
    await expect.poll(async () => (await paths.allTextContents()).sort()).toEqual(['notes', 'other']);
    await page.locator('.scan-candidate').filter({ hasText: 'other' }).getByRole('button', { name: 'Exclude' }).click();
    await scan.click();
    await expect(paths).toHaveCount(1);
    expect(await paths.allTextContents()).toEqual(['notes']);
    expect((await patterns.inputValue()).split('\n')[0]).toBe(' notes');
  } finally {
    await runtime.stop();
  }
});

test('exclude overrides a later rule that re-included a folder', async ({ page }) => {
  const runtime = await startRuntime();
  try {
    mkdirSync(path.join(runtime.workspaceRoot, 'notes'));
    mkdirSync(path.join(runtime.workspaceRoot, 'other'));
    execFileSync(binary, ['workspace', 'create', '--root', runtime.workspaceRoot, '--yes', '--json'], {
      env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory }
    });
    await page.goto(runtime.launchURL);
    await openView(page, 'Projects');
    await page.getByRole('button', { name: 'Scan folders', exact: true }).click();
    await page.getByText('Scan exclusions', { exact: true }).click();
    const patterns = page.getByLabel('Additional ignore patterns, one per line');
    await patterns.fill('/notes/\n!/notes/');
    const scan = page.getByRole('button', { name: 'Start scan', exact: true });
    const rows = page.locator('.scan-candidate');
    await scan.click();
    await expect(rows).toHaveCount(2);
    const exclude = rows.filter({ hasText: 'notes' }).getByRole('button', { name: 'Exclude' });
    await exclude.click();
    await exclude.click();
    await scan.click();
    await expect.poll(() => rows.locator('strong').allTextContents()).toEqual(['other']);
    await expect(patterns).toHaveValue('/notes/\n!/notes/\n/notes/');
  } finally {
    await runtime.stop();
  }
});

test('bulk discovery selection stays partial at the limit and can be cleared', async ({ page }) => {
  const runtime = await startRuntime();
  try {
    for (let i = 0; i < 129; i++) mkdirSync(path.join(runtime.workspaceRoot, 'folder-' + i));
    const created = JSON.parse(execFileSync(binary, ['workspace', 'create', '--root', runtime.workspaceRoot, '--yes', '--json'], {
      encoding: 'utf8', env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory }
    }));
    await page.goto(runtime.launchURL);
    await openView(page, 'Projects');
    await page.getByLabel('Workspace to manage').selectOption(created.data.receipt.workspaceId);
    await page.getByRole('button', { name: 'Scan folders', exact: true }).click();
    await page.getByRole('button', { name: 'Start scan', exact: true }).click();
    const bulk = page.getByRole('checkbox', { name: 'Select visible items ready to register' });
    await expect(page.locator('.scan-candidate')).toHaveCount(129);
    await page.locator('.scan-candidate input[type=checkbox]').first().check();
    await expect(bulk).toHaveJSProperty('indeterminate', true);
    await bulk.click();
    await expect(page.locator('.scan-candidate input:checked')).toHaveCount(128);
    await expect(bulk).toHaveJSProperty('indeterminate', true);
    await expect(bulk).toHaveJSProperty('checked', false);
    await page.locator('.scan-candidate input[type=checkbox]').first().uncheck();
    await bulk.click();
    await expect(page.locator('.scan-candidate input:checked')).toHaveCount(128);
    await bulk.click();
    await expect(page.locator('.scan-candidate input:checked')).toHaveCount(0);
    await expect(bulk).not.toBeChecked();
    await expect(bulk).toHaveJSProperty('indeterminate', false);
  } finally {
    await runtime.stop();
  }
});
