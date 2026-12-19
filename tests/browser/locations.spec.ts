import { expect, test } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { mkdirSync, readFileSync, renameSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { binary, startRuntime } from '../support/runtime.mjs';
import { openView } from '../support/browser-navigation';

test('compare moved repositories and approve one checkout without changing local work', async ({ page }) => {
  const runtime = await startRuntime();
  const env = { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory };
  const cli = (...args: string[]) => JSON.parse(execFileSync(binary, [...args, '--json', '--non-interactive'], {
    encoding: 'utf8', env
  })).data;
  try {
    const original = path.join(runtime.workspaceRoot, 'original');
    const moved = path.join(runtime.workspaceRoot, 'moved');
    mkdirSync(original);
    const git = (...args: string[]) => execFileSync('git', args, { cwd: original, env });
    git('init', '--template=', '--initial-branch=main');
    git('remote', 'add', 'origin', 'https://github.com/example/project.git');
    git('-c', 'user.name=Fixture', '-c', 'user.email=test@example.invalid', 'commit', '--allow-empty', '-m', 'first');
    const { workspaceId } = cli('workspace', 'create', '--root', runtime.workspaceRoot, '--yes').receipt;
    cli('repo', 'add', '--workspace', workspaceId, '--path', 'original', '--category', 'root', '--yes');
    renameSync(original, moved);
    writeFileSync(path.join(moved, 'draft.txt'), 'local edit');
    const health = () => cli('workspace', 'health', '--workspace', workspaceId, '--locations').locations;
    expect(health().projects[0]).toMatchObject({ state: 'missing', actualPath: 'original', reconnect: ['moved'] });
    await page.goto(runtime.launchURL);
    await openView(page, 'Overview');
    const panel = page.locator('.workspace-health .locations');
    await panel.locator('summary').click();
    await panel.getByRole('button', { name: 'Compare locations' }).click();
    await panel.getByRole('button', { name: 'Missing folder (1)' }).click();
    await expect(panel.locator('article')).toContainText('Uncommitted changes');
    await panel.getByRole('button', { name: 'Review this folder' }).click();
    const review = panel.getByRole('region', { name: 'Review connection' });
    await expect(review).toContainText('original → moved');
    expect(cli('repo', 'list', '--workspace', workspaceId).repositories[0].actualPath).toBe('original');
    await review.getByRole('button', { name: 'Connect this folder' }).click();
    await expect(panel.getByRole('status')).toContainText('Folder connected');
    expect(health().projects[0]).toMatchObject({ state: 'verified', actualPath: 'moved', reconnect: [] });
    expect(readFileSync(path.join(moved, 'draft.txt'), 'utf8')).toBe('local edit');
  } finally {
    await runtime.stop();
  }
});
