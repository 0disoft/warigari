import { expect, test } from '@playwright/test';
import { openView } from '../support/browser-navigation';
import { startRuntime } from '../support/runtime.mjs';

test('GitHub account setup shows login instructions and keeps repository previews tied to the account', async ({ page }) => {
  const runtime = await startRuntime();
  let signedIn = false;
  let selected: string | null = null;
  const logins = ['dev-personal', 'dev-team'];
  const writes: Record<string, string>[] = [];
  try {
    await page.route('**/api/v1/commands', async route => {
      const request = route.request().postDataJSON();
      let data: unknown;
      switch (request.command) {
        case 'auth.status':
          data = {
            accounts: signedIn ? logins.map(login => ({ login, active: login === (selected ?? logins[0]), state: 'authenticated', storage: 'keyring' })) : [],
            selected,
            accountChanged: false
          };
          break;
        case 'auth.select':
          selected = request.arguments.account;
          data = { selected };
          break;
        case 'github.list':
          data = { repositories: [{ nameWithOwner: 'dev-team/catalog', isPrivate: true, viewerPermission: 'ADMIN' }], limit: 100, mayHaveMore: false };
          break;
        case 'github.create':
          if (request.mode === 'plan') {
            data = { ...request.arguments, account: selected, visibility: 'private' };
          } else {
            writes.push(request.arguments);
            data = { nameWithOwner: 'dev-team/new-catalog', isPrivate: true, viewerPermission: 'ADMIN' };
          }
          break;
        default:
          await route.continue();
          return;
      }
      await route.fulfill({ json: { apiVersion: 1, ok: true, data } });
    });

    await page.goto(runtime.launchURL);
    await openView(page, 'GitHub account');
    const accounts = page.getByRole('region', { name: 'Authenticated accounts' });
    const repositories = page.getByRole('region', { name: 'Private repositories' });
    const signIn = page.getByRole('region', { name: 'Sign in to a GitHub account' });
    const inspect = accounts.getByRole('button', { name: 'Inspect GitHub accounts' });
    await expect(accounts.getByText('gh auth login --hostname github.com --web')).toBeVisible();
    await expect(repositories.getByLabel('GitHub owner login')).toBeVisible();
    await expect(repositories.getByRole('button', { name: 'List private repositories' })).toBeDisabled();

    signedIn = true;
    await inspect.click();
    await expect(accounts.getByText('dev-team', { exact: true })).toBeVisible();
    await expect(signIn).toBeVisible();
    await expect(accounts.getByText('gh auth login --hostname github.com --web')).toHaveCount(0);
    await accounts.getByRole('button', { name: 'Use this account (dev-team)' }).click();
    await expect(accounts.getByRole('listitem').filter({ hasText: 'dev-team' }).getByText('Selected')).toBeVisible();

    await repositories.getByLabel('GitHub owner login').fill('dev-team');
    await repositories.getByRole('button', { name: 'List private repositories' }).click();
    const results = repositories.getByRole('region', { name: 'Repository results' });
    await expect(results.getByText(/dev-team\/catalog/)).toBeVisible();
    await expect(results.getByRole('status')).toHaveText('1 repository found');
    await repositories.getByLabel('New private repository name').fill('new-catalog');
    const preview = repositories.getByRole('button', { name: 'Preview creation' });
    const create = repositories.getByRole('button', { name: 'Create this private repository' });
    await preview.click();
    await expect(create).toBeVisible();
    expect(writes).toEqual([]);

    await accounts.getByRole('button', { name: 'Use this account (dev-personal)' }).click();
    await expect(create).toHaveCount(0);
    await expect(repositories.getByText(/dev-team\/catalog/)).toHaveCount(0);
    await accounts.getByRole('button', { name: 'Use this account (dev-team)' }).click();
    await preview.click();
    await create.click();
    await expect(repositories.getByRole('status')).toContainText('Private repository created.');
    expect(writes).toEqual([{ owner: 'dev-team', name: 'new-catalog' }]);
  } finally {
    await runtime.stop();
  }
});
