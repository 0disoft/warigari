import { test, expect } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { existsSync } from 'node:fs';
import path from 'node:path';
import { binary, startRuntime } from '../support/runtime.mjs';
import { openView } from '../support/browser-navigation';

const project = 'team/subgroup/private-project';
for (const { hasGlab, branch, title } of [
  { hasGlab: true, branch: 'feature/review', title: 'browse GitLab projects and review an explicit branch independently of Git authentication' },
  { hasGlab: false, branch: 'feature/review', title: 'review a manual GitLab project when glab is missing' },
  { hasGlab: true, branch: 'feature/review\u3000', title: 'preserve a selected GitLab branch ending in Unicode whitespace' }
]) {
  test(title, async ({ page }) => {
    const runtime = await startRuntime({
      uiArgs: ['--no-auto-sync'],
      prepare({ dataDirectory, workspaceRoot }) {
        execFileSync(binary, ['workspace', 'create', '--name', 'Development', '--root', workspaceRoot, '--json', '--yes'], {
          env: { ...process.env, WARIGARI_DATA_DIR: dataDirectory }
        });
      }
    });
    try {
      await page.route('**/api/v1/commands', async route => {
        const request = route.request().postDataJSON();
        const respond = (data: unknown) => route.fulfill({
          json: { apiVersion: 1, ok: true, status: 'success', requestId: request.requestId, data, errors: [] }
        });
        switch (request.command) {
          case 'gitlab.account':
            if (hasGlab) return respond({ account: 'reviewer' });
            return route.fulfill({ json: {
              apiVersion: 1, ok: false, status: 'failed', requestId: request.requestId, data: null,
              errors: [{ code: 'DEPENDENCY_MISSING', message: 'GitLab CLI (glab) is not available.' }]
            } });
          case 'gitlab.projects':
            expect(request.arguments).toMatchObject({ account: 'reviewer', search: 'private' });
            return respond(request.arguments.page === 1
              ? { account: 'reviewer', page: 1, projects: [{ project: 'team/first', private: false }], hasNext: true }
              : { account: 'reviewer', page: 2, projects: [{ project, private: true }], hasNext: false });
          case 'gitlab.branches':
            expect(request.arguments).toMatchObject({ account: 'reviewer', project, page: 1 });
            return respond({ account: 'reviewer', project, page: 1, branches: [{ name: branch, default: false }], hasNext: false });
          case 'gitlab.access':
            expect(request.arguments).toEqual({ project, transport: 'ssh' });
            return respond({ project, transport: 'ssh', state: 'authentication-required' });
          default:
            return route.continue();
        }
      });
      await page.goto(runtime.launchURL);
      await openView(page, 'Projects');
      await page.getByRole('button', { name: 'Clone from GitLab' }).click();
      const panel = page.getByRole('region', { name: 'Clone from GitLab' });
      await panel.getByText('Browse GitLab.com', { exact: true }).click();
      await panel.getByRole('button', { name: 'Check GitLab API account' }).click();
      if (hasGlab) {
        await expect(panel.getByText('reviewer', { exact: true })).toBeVisible();
        await panel.getByLabel('Search GitLab projects').fill('private');
        await panel.getByRole('button', { name: 'List projects' }).click();
        await expect(panel.getByRole('button', { name: 'team/first' })).toBeVisible();
        await panel.getByRole('button', { name: 'Next', exact: true }).click();
        await panel.getByRole('button', { name: project, exact: true }).click();
        await panel.getByRole('button', { name: 'List branches' }).click();
        await panel.getByRole('button', { name: branch, exact: true }).click();
      } else {
        await expect(panel.getByRole('alert')).toContainText('GitLab CLI (glab) is not available.');
        await panel.getByLabel('Namespace/project').fill('https://gitlab.com/' + project + '.git');
        await panel.getByLabel('Branch (optional)').fill(branch);
      }
      await panel.getByLabel('Clone transport').selectOption('ssh');
      await panel.getByRole('button', { name: 'Check Git transport access' }).click();
      await expect(panel.getByText('Git authentication is required')).toBeVisible();
      const response = page.waitForResponse(result => {
        if (!result.url().endsWith('/api/v1/commands') || result.request().method() !== 'POST') return false;
        const request = result.request().postDataJSON();
        return request.command === 'repo.clone' && request.mode === 'plan';
      });
      await panel.getByRole('button', { name: 'Preview clone' }).click();
      const plan = await (await response).json();
      expect(plan.ok).toBe(true);
      expect(plan.data.arguments).toMatchObject({ gitlab: project, branch, transport: 'ssh' });
      expect(plan.data.targets[0]).toMatchObject({ gitlab: project, path: 'private-project', error: null });
      const review = panel.getByRole('region', { name: 'Review Git work' });
      await expect(review.getByText(branch, { exact: true })).toBeVisible();
      expect(existsSync(path.join(runtime.workspaceRoot, 'private-project'))).toBe(false);
    } finally {
      await runtime.stop();
    }
  });
}
