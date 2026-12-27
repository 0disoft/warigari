import { expect, test } from '@playwright/test';
import { startRuntime } from '../support/runtime.mjs';
import { openView } from '../support/browser-navigation';

test('the vault dashboard registers, edits and deletes names without revealing stored values', async ({ page }) => {
  const runtime = await startRuntime();
  const actions: Array<{ action: string; name?: string; newName?: string; value?: string; confirmed?: boolean }> = [];
  let entries: string[] = [];
  let revision = 1;
  try {
    await page.route('**/api/v1/vault', async (route) => {
      const request = route.request();
      const data = {
        scope: 'github.com/developer/catalog#main',
        initialized: true, localChanges: entries.length > 0, remembered: true, canRemember: true,
        namedEntryFormat: entries.length > 0,
        revision: String(revision), outcome: 'status'
      };
      if (request.method() === 'GET') {
        await route.fulfill({ json: { ok: true, data } });
        return;
      }
      const body = request.postDataJSON();
      actions.push(body);
      if (body.action === 'add') entries.push(body.name);
      if (body.action === 'update') entries = entries.map(name => name === body.name ? body.newName : name);
      if (body.action === 'remove') entries = entries.filter(name => name !== body.name);
      if (body.action !== 'list') revision++;
      await route.fulfill({ json: { ok: true, data: {
        ...data, revision: String(revision), entryNames: entries,
        localChanges: entries.length > 0, namedEntryFormat: entries.length > 0
      } } });
    });
    await page.goto(runtime.launchURL);
    await expect(page.getByText('Connected locally', { exact: true })).toBeVisible();
    await openView(page, 'Credential vault');
    const vault = page.getByRole('region', { name: 'Credential vault' });
    await vault.getByRole('button', { name: 'Add entry' }).click();
    await vault.getByLabel('Environment variable name').fill('SERVICE_TOKEN');
    const value = vault.getByLabel('Value', { exact: true });
    await expect(value).toHaveAttribute('type', 'password');
    await value.fill('fake-initial-token');
    await vault.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(vault.getByText('SERVICE_TOKEN', { exact: true })).toBeVisible();
    expect(actions.at(-1)).toMatchObject({ action: 'add', name: 'SERVICE_TOKEN', value: 'fake-initial-token' });
    await vault.getByRole('button', { name: 'Upload vault', exact: true }).click();
    await expect(vault.getByText(/Update any other device that still runs v0.5.0/)).toBeVisible();
    expect(actions.at(-1)?.action).toBe('add');
    await vault.getByRole('button', { name: 'Confirm', exact: true }).click();
    await expect.poll(() => actions.at(-1)).toMatchObject({ action: 'upload', confirmed: true, revision: '2' });

    await vault.getByRole('button', { name: 'Edit' }).click();
    await expect(vault.getByLabel('New value (leave blank to keep the current value)')).toHaveValue('');
    await vault.getByLabel('Environment variable name').fill('NEW_SERVICE_TOKEN');
    await vault.getByLabel('New value (leave blank to keep the current value)').fill('fake-replacement-token');
    await vault.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(vault.getByText('NEW_SERVICE_TOKEN', { exact: true })).toBeVisible();
    expect(actions.at(-1)).toMatchObject({ action: 'update', name: 'SERVICE_TOKEN', newName: 'NEW_SERVICE_TOKEN', value: 'fake-replacement-token' });
    await expect(vault).not.toContainText('fake-replacement-token');

    await vault.getByRole('button', { name: 'Delete', exact: true }).click();
    await expect(vault.getByText('Delete NEW_SERVICE_TOKEN from the local vault?')).toBeVisible();
    expect(actions.at(-1)?.action).toBe('update');
    await vault.getByRole('button', { name: 'Confirm', exact: true }).click();
    await expect(vault.getByText('No entries yet.')).toBeVisible();
    expect(actions.at(-1)).toMatchObject({ action: 'remove', name: 'NEW_SERVICE_TOKEN', confirmed: true });
  } finally {
    await runtime.stop();
  }
});

test('the vault reviews each conflict and applies locally only after a choice', async ({ page }) => {
  const runtime = await startRuntime();
  const actions: unknown[] = [];
  let available = true;
  try {
    await page.route('**/api/v1/vault', async (route) => {
      const data = {
        scope: 'github.com/developer/catalog#main', initialized: true, localChanges: true,
        remembered: true, canRemember: true, revision: '2', outcome: 'status',
      };
      if (route.request().method() === 'GET') return route.fulfill({ json: { ok: true, data } });
      const action = route.request().postDataJSON();
      actions.push(action);
      if (action.action === 'merge-preview') {
        return route.fulfill({ json: { ok: true, data: {
          ...data, merge: { review: available ? 'merge-review' : 'fallback-review', available, entries: available ? [
            { name: 'SHARED_TOKEN', local: 'deleted', remote: 'updated', conflict: true },
            { name: 'NEW_TOKEN', local: 'added', remote: 'unchanged', conflict: false },
          ] : [] },
        } } });
      }
      const changed = action.action === 'merge' || action.action === 'download';
      return route.fulfill({ json: { ok: true, data: {
        ...data, ...(changed ? { revision: '3', encryptedBackup: 'credential-vault-backup-fixture.json' } : {}),
        entryNames: ['NEW_TOKEN'],
      } } });
    });
    await page.goto(runtime.launchURL);
    await expect(page.getByText('Connected locally', { exact: true })).toBeVisible();
    await openView(page, 'Credential vault');
    const vault = page.getByRole('region', { name: 'Credential vault' });
    await vault.getByRole('button', { name: 'Review vault changes' }).click();
    const preview = vault.getByRole('group', { name: 'Review vault changes' });
    await expect(preview.getByText('Local Deleted · Remote Updated')).toBeVisible();
    await expect(preview.getByText('Local Added · Remote Unchanged')).toBeVisible();
    const apply = preview.getByRole('button', { name: 'Apply merge locally' });
    await expect(apply).toBeDisabled();
    await preview.getByLabel('Choose a version for SHARED_TOKEN').selectOption('local');
    await apply.click();
    await expect(vault.getByRole('status')).toContainText('Vault changes merged on this device');
    expect(actions.at(-1)).toEqual({
      action: 'merge', confirmed: true, review: 'merge-review', choices: { SHARED_TOKEN: 'local' },
    });
    expect(actions).not.toContainEqual(expect.objectContaining({ action: 'upload' }));

    available = false;
    await vault.getByRole('button', { name: 'Review vault changes' }).click();
    await vault.getByRole('button', { name: 'Back up and download' }).click();
    expect(actions.at(-1)).toMatchObject({ action: 'merge-preview' });
    await vault.getByRole('button', { name: 'Confirm', exact: true }).click();
    await expect(vault.getByText(/Encrypted backup saved as/)).toBeVisible();
    expect(actions.at(-1)).toEqual({ action: 'download', keepBackup: true, confirmed: true, review: 'fallback-review' });
  } finally {
    await runtime.stop();
  }
});

test('a disconnected vault directs the user to catalog setup without exposing a raw error', async ({page}) => {
  const runtime = await startRuntime({ uiArgs: ['--no-auto-sync'] });
  try {
    await page.goto(runtime.launchURL);
    await openView(page, 'Credential vault');
    const vault = page.getByRole('region', { name: 'Credential vault' });
    await expect(vault.getByRole('heading', { name: 'Connect a catalog repository' })).toBeVisible();
    await expect(vault.getByRole('alert')).toHaveCount(0);
    await vault.getByRole('link', { name: 'Catalog sync' }).click();
    await expect(page.locator('#catalog-sync').getByLabel('Catalog GitHub owner')).toBeVisible();
  } finally { await runtime.stop(); }
});
