import { expect, test } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, readdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { binary, root, startRuntime } from '../support/runtime.mjs';
import { openView } from '../support/browser-navigation';

test('rehearse a bundle in empty and dirty roots before handing it to import review', async ({ page }) => {
  const runtime = await startRuntime({ uiArgs: ['--no-auto-sync'] });
  const empty = path.join(runtime.workspaceRoot, 'empty');
  const existing = path.join(runtime.workspaceRoot, 'existing');
  const checkout = path.join(existing, 'project');
  for (const target of [empty, checkout]) mkdirSync(target, { recursive: true });
  const git = (...args: string[]) => execFileSync('git', args, { cwd: checkout, encoding: 'utf8' }).trim();
  try {
    git('init', '--template=', '--initial-branch=main');
    git('remote', 'add', 'origin', 'https://github.com/example/project.git');
    writeFileSync(path.join(checkout, 'tracked.txt'), 'committed');
    git('add', 'tracked.txt');
    git('-c', 'user.name=Fixture', '-c', 'user.email=fixture@example.invalid', 'commit', '-m', 'initial');
    const bundle = JSON.parse(readFileSync(path.join(root, 'contracts/examples/workspace-bundle.json'), 'utf8'));
    bundle.manifest.entries[0].revision = git('rev-parse', 'HEAD');
    writeFileSync(path.join(checkout, 'tracked.txt'), 'keep the local edit');
    writeFileSync(path.join(checkout, 'package.json'), JSON.stringify({ engines: { node: '>=24' } }));

    await page.goto(runtime.launchURL);
    await openView(page, 'Catalog sync');
    const rehearsal = page.locator('details.rehearsal');
    await rehearsal.getByText('Migration rehearsal', { exact: true }).click();
    await rehearsal.getByLabel('Workspace bundle', { exact: true }).setInputFiles({
      name: 'workspace-bundle.json', mimeType: 'application/json', buffer: Buffer.from(JSON.stringify(bundle))
    });
    const directory = rehearsal.getByLabel('Target folder (absolute path)');
    const report = rehearsal.getByRole('region', { name: 'Migration rehearsal results' });
    await directory.fill(empty);
    await rehearsal.getByRole('button', { name: 'Run rehearsal' }).click();
    await expect(report.getByText('Clone needed')).toBeVisible();
    await expect(report.getByText('Remote access: unverified.')).toBeVisible();
    expect(readdirSync(empty)).toEqual([]);

    await directory.fill(existing);
    await rehearsal.getByRole('button', { name: 'Run rehearsal' }).click();
    await expect(report.getByText('Matching checkout can be linked')).toBeVisible();
    await expect(report.getByText('Uncommitted changes')).toBeVisible();
    await expect(report.getByText('package.json', { exact: true })).toBeVisible();
    expect(readFileSync(path.join(checkout, 'tracked.txt'), 'utf8')).toBe('keep the local edit');

    const transfer = page.locator('details.transfer');
    const input = transfer.getByLabel('Workspace JSON file', { exact: true });
    await input.setInputFiles({
      name: 'previous.json', mimeType: 'application/json', buffer: Buffer.from('{}')
    });
    await rehearsal.getByRole('button', { name: 'Continue to bundle import review' }).click();
    await expect(transfer.getByRole('button', { name: 'Apply workspace import' })).toBeVisible();
    await expect(input).toHaveValue(/workspace-bundle\.json$/);
    expect(await input.evaluate(async (element: HTMLInputElement) => element.files?.[0]?.text())).toBe(JSON.stringify(bundle));
    const listing = JSON.parse(execFileSync(binary, ['workspace', 'list', '--json'], {
      encoding: 'utf8', env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory }
    })).data;
    expect(listing.workspaces).toEqual([]);
    expect(existsSync(path.join(empty, 'project'))).toBe(false);
  } finally {
    await runtime.stop();
  }
});

test('review only selected rehearsal projects and recheck occupied destinations', async ({ page }) => {
  const runtime = await startRuntime({ uiArgs: ['--no-auto-sync'] });
  function cli(...args: string[]) {
    return JSON.parse(execFileSync(binary, [...args, '--json', '--non-interactive'], {
      encoding: 'utf8', env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory }
    })).data;
  }
  try {
    const { workspace } = JSON.parse(readFileSync(path.join(root, 'contracts/examples/workspace-bundle.json'), 'utf8'));
    const ws = workspace.catalog.workspaces[0];
    const project = ws.repositories[0];
    ws.repositories.push({ ...project, id: 'repo_00000000-0000-4000-8000-000000000002',
      directoryName: 'second', github: { ...project.github, name: 'second' } });
    const file = path.join(runtime.directory, 'workspace.json');
    writeFileSync(file, JSON.stringify(workspace));
    const { review } = cli('workspace', 'import', file);
    cli('workspace', 'import', file, '--expect-review', review, '--yes');
    cli('workspace', 'attach', '--workspace', ws.id, '--root', runtime.workspaceRoot, '--yes');
    await page.goto(runtime.launchURL);
    await openView(page, 'Catalog sync');
    const panel = page.locator('details.rehearsal');
    await panel.locator('summary').click();
    await panel.getByLabel('Rehearsal source').selectOption(ws.id);
    await panel.getByRole('button', { name: 'Run rehearsal' }).click();
    await panel.getByRole('checkbox', { name: 'second', exact: true }).uncheck();
    const reviewButton = panel.getByRole('button', { name: 'Review existing checkouts and clone options' });
    await reviewButton.click();
    const batch = panel.locator('.batch-review');
    await expect(batch.getByRole('button', { name: 'Preview 1 new clone' })).toBeVisible();
    await expect(batch).not.toContainText('second');
    mkdirSync(path.join(runtime.workspaceRoot, 'project'));
    await reviewButton.click();
    await expect(batch).toBeVisible();
    await expect(batch.getByRole('button', { name: 'Preview 1 new clone' })).toHaveCount(0);
    expect(readdirSync(runtime.workspaceRoot)).toEqual(['project']);
  } finally {
    await runtime.stop();
  }
});
