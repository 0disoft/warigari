import { expect, test } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { mkdirSync, renameSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { binary, startRuntime } from '../support/runtime.mjs';
import { openView } from '../support/browser-navigation';

test('Overview matches CLI coverage and only offers location review for a missing checkout', async ({
  page
}) => {
  test.setTimeout(120_000);
  const runtime = await startRuntime({ uiArgs: ['--no-auto-sync'] });
  const env = { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory };
  const cli = (...args: string[]) =>
    JSON.parse(
      execFileSync(binary, [...args, '--json', '--non-interactive'], { encoding: 'utf8', env })
    ).data;
  try {
    const { workspaceId } = cli(
      'workspace',
      'create',
      '--root',
      runtime.workspaceRoot,
      '--yes'
    ).receipt;
    for (let i = 0; i < 11; i++) {
      const name = 'local-' + i;
      const cwd = path.join(runtime.workspaceRoot, name);
      mkdirSync(cwd);
      const git = (...args: string[]) => execFileSync('git', args, { cwd, env });
      git('init', '--initial-branch=main');
      git('remote', 'add', 'origin', 'https://github.com/example/' + name + '.git');
      cli('repo', 'add', '-w', workspaceId, '--path', name, '--category', 'root', '--yes');
    }
    for (const [start, count] of [
      [0, 100],
      [100, 83]
    ]) {
      const file = path.join(runtime.directory, start + '.repos');
      writeFileSync(
        file,
        'repositories:\n' +
          Array.from(
            { length: count },
            (_, i) =>
              `  other-${i + start}:\n    type: git\n    url: https://github.com/example/other-${i + start}.git\n`
          ).join('')
      );
      const args = ['workspace', 'repos-import', file, '-w', workspaceId];
      cli(...args, '--expect-review', cli(...args).review, '--yes');
    }
    const scope = () => cli('workspace', 'update-scope', '-w', workspaceId);
    const initial = scope();
    expect(initial).toMatchObject({
      total: 194,
      linked: 11,
      unlinked: 183,
      excluded: 0,
      review: 0
    });
    await page.goto(runtime.launchURL);
    await openView(page, 'Overview');
    const panel = page.locator('.update-scope');
    await expect(panel.locator('[data-scope="linked"] dd')).toHaveText('11');
    await expect(panel.locator('[data-scope="unlinked"] dd')).toHaveText('183');
    const excluded = initial.projects.find((p: { path: string }) => p.path === 'other-0');
    cli(
      'workspace',
      'exclude',
      excluded.repositoryId,
      '-w',
      workspaceId,
      '--expect-revision',
      'initial',
      '--yes'
    );
    const local = (n: number) => path.join(runtime.workspaceRoot, 'local-' + n);
    renameSync(local(0), path.join(runtime.workspaceRoot, 'moved'));
    mkdirSync(path.join(local(1), '.git', 'worktrees'));
    writeFileSync(path.join(local(2), '.git', 'index.lock'), '');
    const mixed = scope();
    expect(mixed).toMatchObject({ total: 194, linked: 8, unlinked: 182, excluded: 1, review: 3 });
    await panel.getByRole('button', { name: 'Recheck folders' }).click();
    await expect(panel.locator('strong')).toContainText('194');
    for (const key of ['linked', 'unlinked', 'excluded', 'review']) {
      await expect(panel.locator(`[data-scope="${key}"] dd`)).toHaveText(String(mixed[key]));
    }
    await expect(panel.locator('.hold')).toHaveCount(3);
    await expect(panel.locator('.hold button')).toHaveCount(1);
    await expect(panel).toContainText('Special Git layout');
    await expect(panel).toContainText('Git operation or lock');
    await page.setViewportSize({ width: 390, height: 844 });
    expect(await panel.evaluate((el) => el.scrollWidth <= el.clientWidth + 1)).toBe(true);
    const scan = page.waitForRequest(
      (r) => r.url().endsWith('/api/v1/commands') && r.postDataJSON().arguments?.locations
    );
    await panel.locator('.hold button').click();
    expect((await scan).postDataJSON().arguments.repositoryIds).toEqual([
      mixed.projects.find((p: { reason?: string }) => p.reason === 'missing').repositoryId
    ]);
    await expect(page.locator('details.locations')).toHaveAttribute('open', '');
  } finally {
    await runtime.stop();
  }
});
