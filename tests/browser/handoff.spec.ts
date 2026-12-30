import { expect, test } from '@playwright/test';
import { readFileSync } from 'node:fs';
import { sessionFixture } from '../support/session-fixture';
import path from 'node:path';
import { openView } from '../support/browser-navigation';

test('inspect recorded activity, review and save a session, then reopen its pins', async ({ page }) => {
  test.setTimeout(100_000);
  const { runtime, cli, git, checkout, workspaceId } = await sessionFixture();
  try {
    const calls: string[] = [];
    page.on('request', req => {
      if (req.url().endsWith('/api/v1/commands')) calls.push(req.postDataJSON().command);
    });
    await page.goto(runtime.launchURL);
    await openView(page, 'Set up this computer');
    const setup = page.locator('#setup');
    await setup.getByLabel('Setup mode').selectOption('selected');
    await setup.getByRole('checkbox', { name: 'project', exact: true }).check();
    await setup.getByRole('button', { name: 'Review setup' }).click();
    await expect(setup.getByRole('status')).toContainText('Ready', { timeout: 15000 });
    await page.reload();
    await setup.getByRole('button', { name: 'Resume setup' }).click();
    await expect(setup.getByRole('status')).toContainText('Ready', { timeout: 15000 });
    await setup.getByRole('button', { name: 'Stop setup' }).click();
    await expect(setup.getByRole('heading', { name: /Setup stopped/ })).toBeVisible();
    expect(git('status', '--porcelain')).toBe('');
    await openView(page, 'Overview');
    const health = page.locator('.workspace-health');
    await expect(health).toContainText('Unchecked 1');
    await health.getByRole('button', { name: 'Unchecked 1' }).click();
    await expect(health.locator('.project')).toContainText('Inspect project');
    expect(calls).not.toContain('repo.status');
    await health.getByRole('button', { name: 'Inspect workspace' }).click();
    await expect(health.locator('.project')).toContainText('Ready', { timeout: 15000 });
    await expect(health.locator('.project a')).toHaveAttribute('href', /projects.*repository=/);
    await health.getByLabel('Vault names to check').fill('MISSING_TOKEN');
    await health.getByRole('button', { name: 'Inspect workspace' }).click();
    await expect(health.locator('.project')).toContainText('Environment', { timeout: 15000 });
    await health.getByRole('button', { name: 'Recorded data only' }).click();
    await expect(health).toContainText('Unchecked 1');
    const panel = page.locator('.git-activity');
    await panel.locator('summary').click();
    await expect(panel.getByRole('checkbox', { name: 'project' })).toBeVisible();
    expect(calls).not.toContain('repo.status');
    await panel.getByRole('checkbox', { name: 'project' }).check();
    await panel.getByRole('button', { name: 'Refresh Git status' }).click();
    await expect(panel).toContainText('main', { timeout: 15000 });
    const tools = panel.locator('.environment-panel');
    await tools.locator('summary').click();
    await tools.getByRole('button', { name: 'Verify environment' }).click();
    await expect(tools).toContainText('Ready 1 / 1', { timeout: 15000 });
    const saved = page.waitForEvent('download');
    await tools.getByRole('button', { name: 'Save JSON' }).click();
    const report = JSON.parse(readFileSync(await (await saved).path(), 'utf8'));
    expect(report.checks[0]).toMatchObject({ head: git('rev-parse', 'HEAD'), dirty: false, issues: [] });
    await tools.getByLabel('Optional vault entry names').fill('MISSING_TOKEN');
    await tools.getByRole('button', { name: 'Preview installation' }).click();
    await expect(tools).toContainText('Check vault entries', { timeout: 15000 });
    expect(calls).not.toContain('environment.apply');
    await panel.getByRole('button', { name: 'Check handoff' }).click();
    await panel.getByLabel('Session name').fill('Laptop work', { timeout: 15000 });
    await panel.getByRole('button', { name: 'Preview session' }).click();
    await expect(panel).toContainText(git('rev-parse', 'HEAD'), { timeout: 15000 });
    expect(cli('session', 'list').sessions).toEqual([]);
    await panel.getByRole('button', { name: 'Save session' }).click();
    await expect(panel.getByRole('status')).toContainText('Saved locally', { timeout: 15000 });
    const [session] = cli('session', 'list').sessions;
    const rechecked = cli('workspace', 'handoff-check', '--workspace', workspaceId, '--groups');
    expect(rechecked.groups[0]).toMatchObject({ profileId: session.profileId, revision: session.revision });
    const pins = cli('session', 'compare', session.profileId, '--revision', session.revision);
    expect(pins.handoff.counts.matched).toBe(1);
    expect(pins.review).toBeUndefined();
    const overview = cli('session', 'review', session.profileId);
    expect(overview.rows[0]).toMatchObject({
      state: 'connected', savedBranch: 'main', comparison: { relation: 'same', localOnly: 0, savedOnly: 0 }
    });
    cli('session', 'resume', session.profileId, '--review', overview.review, '--yes', '--wait');
    expect(cli('profile', 'progress', session.profileId).items[0].state).toBe('reused');
    await openView(page, 'Catalog sync');
    await page.getByText('Shared restore profiles', { exact: true }).click();
    await page.getByRole('button', { name: /Laptop work/ }).click();
    const review = page.getByRole('region', { name: 'Review profile restore' });
    await expect(review).toContainText('main');
    await expect(review).toContainText('Same commit');
    const differences = review.getByRole('checkbox', { name: /Show differences only/ });
    await differences.check();
    await expect(review.locator('.pin-comparison')).toHaveCount(0);
    await differences.uncheck();
    await expect(review.locator('.pin-comparison')).toHaveCount(1);
    await openView(page, 'Set up this computer');
    await setup.getByLabel('Setup mode').selectOption('session');
    await setup.getByRole('checkbox', { name: /Laptop work/ }).check();
    await setup.getByLabel('Concurrent downloads').selectOption('0');
    await setup.getByRole('combobox', {name: 'Custom', exact: true}).selectOption('5');
    await setup.getByLabel('Setup mode').selectOption('catalog');
    await expect(setup.getByLabel('Concurrent downloads')).toHaveCount(0);
    await setup.getByLabel('Setup mode').selectOption('session');
    await expect(setup.getByLabel('Concurrent downloads')).toHaveValue('0');
    await expect(setup.getByRole('combobox', { name: 'Custom', exact: true })).toHaveValue('5');
    await setup.getByRole('checkbox', { name: /Laptop work/ }).check();
    const bundleDownload = page.waitForEvent('download');
    await setup.getByRole('button', { name: 'Save profile bundle' }).click();
    const bundlePath = await (await bundleDownload).path();
    expect(JSON.parse(readFileSync(bundlePath, 'utf8'))).toEqual({ schemaVersion: 1, profileIds: [session.profileId] });
    const combined = cli('setup', 'plan', '--workspace', workspaceId, '--bundle', bundlePath, '--network-limit', '4');
    expect(combined.ready).toBe(true);
    expect(combined.networkLimit).toBe(4);
    await setup.getByRole('button', { name: 'Review setup' }).click();
    await expect(setup.getByRole('status')).toContainText('Ready');
    await expect(setup).toContainText('Batch 1');
    const table = setup.locator('.session-comparison');
    await table.getByRole('button', {name: /Compare handoff/}).click();
    await expect(table).toContainText('Matches 1');
    await expect(table).toContainText(session.revision);
    await expect(table).toContainText('setup_');
    await expect(table).toContainText(git('rev-parse', 'HEAD'));
    expect(cli('setup', 'inspect').setups.some((r: {networkLimit?: number}) => r.networkLimit === 5)).toBe(true);
    await setup.getByLabel('Concurrent downloads').selectOption('4');
    await expect(setup.getByRole('status')).toHaveCount(0);
    await openView(page, 'Projects');
    await page.getByRole('button', { name: 'More actions for project', exact: true }).click();
    await page.getByRole('menuitem', { name: 'Preview project environment' }).click();
    const preview = page.getByRole('dialog', { name: 'Preview project environment' });
    await expect(preview).toContainText(checkout);
    await expect(preview.getByRole('button', { name: 'Open terminal here' })).toBeEnabled();
    await preview.getByRole('button', { name: 'Inspect managed runtimes' }).click();
    await expect(preview).toContainText('Estimated unreferenced bytes');
    await preview.locator('summary').filter({hasText: 'Create .warigari-environment.json'}).click();
    await preview.getByLabel('Vault names to check').fill('EXAMPLE_TOKEN');
    await preview.getByRole('button', {name: 'Create .warigari-environment.json'}).click();
    await expect(preview).toContainText('EXAMPLE_TOKEN');
    await expect(preview.getByRole('button', { name: 'Open terminal here' })).toBeDisabled();
    const spec = JSON.parse(readFileSync(path.join(checkout, '.warigari-environment.json'), 'utf8'));
    expect(spec).toEqual({schemaVersion: 1, tools: {}, requiredCredentials: ['EXAMPLE_TOKEN']});

    await page.keyboard.press('Escape');
    await expect(preview).not.toBeVisible();
    git('checkout', '-b', 'device-work');
    git('-c', 'user.name=Fixture', '-c', 'user.email=test@example.invalid', 'commit', '--allow-empty', '-m', 'device edit');
    const local = git('rev-parse', 'HEAD');
    const compared = cli('session', 'review', session.profileId);
    expect(compared.rows[0]).toMatchObject({
      state: 'attention', currentHead: local, savedBranch: 'main',
      comparison: { relation: 'ahead', localOnly: 1, savedOnly: 0 }
    });
    await openView(page, 'Catalog sync');
    const profiles = page.locator('.restore-profiles');
    if (!(await profiles.evaluate(el => el.hasAttribute('open')))) await profiles.locator('summary').first().click();
    await profiles.getByRole('button', { name: /Laptop work/ }).first().click();
    await expect(review).toContainText('This device is ahead');
    await expect(review).toContainText('device-work');
    await expect(review).toContainText('Local only 1');
    await expect(review.getByRole('button', { name: 'Restore reviewed placements' })).toBeDisabled();
    expect(git('rev-parse', 'HEAD')).toBe(local);
  } finally {
    await runtime.stop();
  }
});

test('a lost session save response rechecks just that batch and recovers its saved revision', async ({page}) => {
  test.setTimeout(60_000);
  const {runtime, cli} = await sessionFixture();
  try {
    let writes = 0;
    await page.route('**/api/v1/commands', async route => {
      const body = route.request().postDataJSON();
      if (body.command === 'session.save' && body.mode === 'execute') {
        writes++;
        const saved = await route.fetch();
        expect((await saved.json()).ok).toBe(true);
        return route.abort();
      }
      await route.continue();
    });
    await page.goto(runtime.launchURL);
    await openView(page, 'Overview');
    const panel = page.locator('.git-activity');
    await panel.locator('summary').click();
    await panel.getByRole('checkbox', {name:'project'}).check();
    await panel.getByRole('button', { name: 'Check handoff' }).click();
    await panel.getByLabel('Session name').fill('Retry');
    const group = panel.locator('.group');
    await group.getByRole('button', {name:'Preview session'}).click();
    await group.getByRole('button', {name:'Save session'}).click();
    await expect(panel.getByRole('alert')).toBeVisible();
    const refreshed = page.waitForResponse(response =>
      response.url().endsWith('/api/v1/commands') && response.request().postDataJSON().command === 'workspace.activity');
    await page.getByRole('button', { name: 'Refresh workbench' }).click();
    await refreshed;
    await expect(panel.getByRole('alert')).toBeVisible();
    const {sessions} = cli('session','list');
    expect(sessions).toHaveLength(1);
    await group.getByRole('button', {name:'Check handoff'}).click();
    await expect(group).toContainText(sessions[0].profileId);
    await expect(group).toContainText(sessions[0].revision);
    await expect(group.getByRole('button')).toHaveCount(0);
    expect(writes).toBe(1);
  } finally {
    await runtime.stop();
  }
});
