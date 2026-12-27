import { expect, test } from '@playwright/test';
import { execFileSync, spawnSync } from 'node:child_process';
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { openView } from '../support/browser-navigation';
import { binary, startRuntime } from '../support/runtime.mjs';

test('a shared restore profile binds a pinned checkout and records its approved outcome', async ({ page }) => {
  test.setTimeout(60_000);
  const runtime = await startRuntime();
  const workspace = 'ws_00000000-0000-4000-8000-000000000001';
  const placement = 'repo_00000000-0000-4000-8000-000000000001';
  const source = 'src_00000000-0000-4000-8000-000000000001';
  const cli = (...args: string[]) => JSON.parse(execFileSync(binary, [...args, '--json', '--non-interactive'], {
    encoding: 'utf8', env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory }
  })).data;

  try {
    const checkout = path.join(runtime.workspaceRoot, 'project');
    mkdirSync(checkout);
    const git = (...args: string[]) => execFileSync('git', args, { cwd: checkout, encoding: 'utf8' }).trim();
    git('init', '--initial-branch=main');
    git('remote', 'add', 'origin', 'https://github.com/example/project.git');
    writeFileSync(path.join(checkout, 'README.md'), '# Fixture\n');
    git('add', 'README.md');
    git('-c', 'user.name=Fixture', '-c', 'user.email=fixture@example.invalid', 'commit', '-m', 'Initial commit');
    const commit = git('rev-parse', 'HEAD');
    const uncommitted = path.join(checkout, 'notes.txt');
    writeFileSync(uncommitted, 'local-only');

    const transfer = path.join(runtime.directory, 'workspace.json');
    writeFileSync(transfer, JSON.stringify({
      format: 'warigari.workspace-transfer', schemaVersion: 2,
      catalog: {
        format: 'warigari.catalog', schemaVersion: 2,
        sources: [{ id: source, origin: { provider: 'github', project: 'example/project' } }],
        workspaces: [{
          id: workspace, name: 'Profile fixture', scan: { defaultExclusionsDisabled: [], ignorePatterns: [] },
          categories: [], placements: [{ id: placement, sourceId: source, categoryId: null, directoryName: 'project' }]
        }]
      }
    }));
    const { review } = cli('workspace', 'import', transfer);
    cli('workspace', 'import', transfer, '--expect-review', review, '--yes');
    cli('workspace', 'attach', '--workspace', workspace, '--root', runtime.workspaceRoot, '--yes');

    await page.goto(runtime.launchURL);
    await openView(page, 'Catalog sync');
    await expect(page.getByRole('button', { name: 'Refresh sync status' })).toBeEnabled();
    await page.getByText('Shared restore profiles', { exact: true }).click();
    await page.getByText('Edit restore profile', { exact: true }).click();
    await page.getByLabel('Profile name', { exact: true }).fill('Pinned development');
    await page.getByLabel('Placement JSON, restore manifest, or workspace bundle').setInputFiles({
      name: 'pins.json', mimeType: 'application/json',
      buffer: Buffer.from(JSON.stringify([{ placementId: placement, sourceId: source, role: 'origin', commit }]))
    });
    await page.getByRole('button', { name: 'Review profile change' }).click();
    await page.getByRole('button', { name: 'Save reviewed profile' }).click();
    await page.getByRole('button', { name: 'Review profile restore' }).click();
    const plan = page.getByRole('region', { name: 'Review profile restore' });
    await expect(plan).toContainText('Bind existing checkout');
    await expect(plan).toContainText('Profile fixture');

    const savedProfile = cli('profile', 'list').profiles[0];
    const original = cli('profile', 'restore-overview', savedProfile.id);
    const policy = cli('workspace', 'exclude', placement, '--workspace', workspace, '--expect-revision', 'initial');
    const blocked = spawnSync(binary, ['profile', 'restore-overview', savedProfile.id, '--json'], {
      encoding: 'utf8', env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory }
    });
    expect(JSON.parse(blocked.stdout).errors[0]).toMatchObject({ code: 'PLAN_BLOCKED', message: expect.stringContaining('excluded on this device') });
    cli('workspace', 'exclude', placement, '--workspace', workspace, '--undo', '--expect-revision', policy.revision);
    expect(cli('profile', 'restore-overview', savedProfile.id).review).not.toBe(original.review);
    await page.getByRole('button', { name: 'Review profile restore' }).click();
    await expect(plan).toContainText('Bind existing checkout');

    let skippedStatus = false;
    let starts = 0;
    await page.route('**/api/v2/jobs', async route => {
      const request = route.request().postDataJSON();
      if (request.action === 'run') starts++;
      if (!skippedStatus && request.action === 'show') {
        skippedStatus = true;
        await route.fulfill({
          status: 409,
          json: { apiVersion: 2, ok: false, errors: [{ code: 'STATE_LOCKED', message: 'The store is busy.' }] }
        });
        return;
      }
      await route.continue();
    });
    const accepted = page.waitForResponse(response => response.url().endsWith('/api/v2/jobs') &&
      response.request().postDataJSON().action === 'submit');
    await plan.getByRole('button', { name: 'Restore reviewed placements' }).click();
    const { data: job } = await (await accepted).json();
    const progress = page.getByRole('region', { name: 'Recorded restore progress' });
    await expect(progress).toContainText('Completed', { timeout: 20_000 });
    expect(skippedStatus).toBe(true);
    expect(starts).toBe(1);
    expect(cli('profile', 'progress', job.id)).toMatchObject({ items: [{ placementId: placement, action: 'bind', state: 'succeeded' }] });
    const profile = cli('profile', 'list').profiles[0];
    expect(profile.revisions[0].name).toBe('Pinned development');
    expect(cli('profile', 'progress', profile.id).jobId).toBe(job.id);
    expect(readFileSync(uncommitted, 'utf8')).toBe('local-only');
    expect(git('rev-parse', 'HEAD')).toBe(commit);
    await page.reload();
    await expect(page.getByRole('button', { name: 'Refresh sync status' })).toBeEnabled();
    await page.getByText('Shared restore profiles', { exact: true }).click();
    await page.getByRole('combobox', { name: 'Restore profile', exact: true }).selectOption(profile.id);
    await page.getByRole('button', { name: 'Recorded restore progress' }).click();
    await expect(progress).toContainText('Completed', { timeout: 20_000 });
    const environmentPanel = progress.locator('.environment-panel');
    await environmentPanel.locator('summary').click();
    await environmentPanel.getByRole('button', { name: 'Verify environment' }).click();
    await expect(environmentPanel).toContainText('Ready 1 / 1', { timeout: 15000 });
    await expect(environmentPanel).toContainText('Pin ' + commit);
    expect(readFileSync(uncommitted, 'utf8')).toBe('local-only');
    await progress.getByRole('button', { name: 'Review remaining projects' }).click();
    await expect(plan.getByRole('checkbox', { name: 'Show remaining placements only' })).toBeChecked();
    await plan.getByRole('checkbox', { name: 'Show remaining placements only' }).uncheck();
    await expect(plan).toContainText('Reuse checkout');
    expect(cli('profile', 'restore-overview', profile.id)).toMatchObject({
      rows: [{ repositoryId: placement, state: 'connected', previous: { state: 'complete', jobId: job.id } }]
    });
  } finally {
    await runtime.stop();
  }
});
