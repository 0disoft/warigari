import { expect, test } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { mkdirSync } from 'node:fs';
import path from 'node:path';
import { binary, startRuntime } from '../support/runtime.mjs';
import { openView } from '../support/browser-navigation';

test('offline setup verifies a real local package and rejects damaged input', async ({ page }) => {
  test.setTimeout(150_000);
  const runtime = await startRuntime({ uiArgs: ['--no-auto-sync'] });
  const env = { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory, GIT_ALLOW_PROTOCOL: 'file' };
  const cli = (...args: string[]) => JSON.parse(execFileSync(binary, [...args, '--json', '--non-interactive'], {
    encoding: 'utf8', env
  })).data;
  try {
    const cwd = path.join(runtime.workspaceRoot, 'sample');
    mkdirSync(cwd);
    const git = (...args: string[]) => execFileSync('git', args, { cwd, env });
    git('init', '--initial-branch=main');
    git('remote', 'add', 'origin', 'https://github.com/example/sample.git');
    git('-c','user.name=Fixture','-c','user.email=test@example.invalid','commit','--allow-empty','-m','initial');
    const { workspaceId } = cli('workspace','create','--root',runtime.workspaceRoot,'--yes').receipt;
    cli('repo','add','--workspace',workspaceId,'--path','sample','--category','root','--yes');
    const id = cli('workspace','health','--workspace',workspaceId).projects[0].repositoryId;
    const file = path.join(runtime.directory,'sample.warigari');
    const args = ['transfer','export','--workspace',workspaceId,'--repo',id,'--output',file];
    const { review } = cli(...args);
    cli(...args,'--review',review,'--yes');
    await page.goto(runtime.launchURL);
    await openView(page, 'Set up this computer');
    const panel = page.locator('#setup details').filter({hasText:'Offline Git package'}).first();
    await panel.locator('summary').first().click();
    const input = panel.locator('input[type=file]').first();
    await input.setInputFiles(file);
    await panel.getByRole('button',{name:/SHA256/}).click();
    await expect(panel.locator('strong')).toContainText('✓ SHA256 · 1', { timeout: 30000 });
    await panel.getByRole('button',{name:'Verify setup'}).click();
    await expect(panel.locator('ul')).toContainText('Compare pinned commit · 1 / 1', {timeout:30000});
    const target = await startRuntime({ uiArgs: ['--no-auto-sync'] });
    try {
      await page.goto(target.launchURL);
      await openView(page, 'Set up this computer');
      await panel.locator('summary').first().click();
      await input.setInputFiles(file);
      await panel.getByRole('button', {name: 'Review metadata import'}).click();
      const approve = async () => {
        const check = panel.getByRole('checkbox');
        await expect(check).toBeVisible({timeout: 30000});
        await check.check();
        await panel.getByRole('button',{name:'Apply reviewed step'}).click();
        await expect(panel.locator('progress')).toHaveCount(0, {timeout:30000});
        await expect(panel.getByRole('alert')).toHaveCount(0);
      };
      await approve();
      await expect(panel.getByRole('status')).toContainText('Workspace metadata imported.');
      execFileSync(binary, ['workspace','attach','--workspace',workspaceId,'--root',target.workspaceRoot,'--yes','--json'], {
        env: {...env, WARIGARI_DATA_DIR:target.dataDirectory}
      });
      await panel.getByRole('button',{name:'Review missing clones or resume'}).click();
      await approve();
      await expect(panel.locator('ul')).toContainText('restored');
      await panel.getByRole('button',{name:'Verify setup'}).click();
      await expect(panel.locator('ul')).toContainText('Compare pinned commit · 1 / 1', {timeout:30000});
      await input.setInputFiles({name:'bad.warigari',mimeType:'application/octet-stream',buffer:Buffer.from('bad')});
      await panel.getByRole('button',{name:/SHA256/}).click();
      await expect(panel.getByRole('alert')).toBeVisible();
      await expect(panel.getByRole('button',{name:'Apply reviewed step'})).toHaveCount(0);
    } finally { await target.stop(); }
  } finally { await runtime.stop(); }
});
