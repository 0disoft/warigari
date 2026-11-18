import { test, expect } from '@playwright/test';
import { existsSync } from 'node:fs';
import path from 'node:path';
import { startRuntime } from '../support/runtime.mjs';
test('manual synchronization explains separate placement and requires explicit account setup', async ({ page }) => {
 const runtime = await startRuntime(); const errors: string[] = []; page.on('pageerror', e => errors.push(e.message));
 try { await page.goto(runtime.launchURL); const sync = page.locator('#catalog-sync'); await expect(sync.getByRole('heading', { name: 'Your layout across computers' })).toBeVisible(); await expect(sync.getByText(/No catalog repository is connected/)).toBeVisible(); await sync.getByText('Connect or create a private catalog repository', { exact: true }).click(); await sync.getByLabel('Catalog GitHub owner').fill('developer'); await sync.getByLabel('Catalog repository name', { exact: true }).fill('catalog'); await sync.getByRole('button', { name: 'Preview catalog connection' }).click(); await expect(sync.getByRole('alert')).toContainText('select a GitHub account'); expect(existsSync(path.join(runtime.dataDirectory, 'state.json'))).toBe(false); await page.evaluate(() => window.scrollTo(0, 0)); await page.screenshot({ path: 'test-results/phase-7-sync-desktop.png', fullPage: true }); await page.setViewportSize({ width: 390, height: 844 }); expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true); await page.screenshot({ path: 'test-results/phase-7-sync-mobile.png', fullPage: true }); expect(errors).toEqual([]);
 } finally { await runtime.stop(); }
});
