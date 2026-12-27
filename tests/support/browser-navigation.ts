import { expect, type Page } from '@playwright/test';

export async function openView(page: Page, name: string) {
  const navigation = page.getByRole('navigation');
  const menu = navigation.getByRole('combobox');
  if (await menu.isVisible()) {
    await menu.selectOption({ label: name });
    await expect(page.getByRole('heading', { name, level: 1, exact: true })).toBeVisible();
    return;
  }
  const link = navigation.getByRole('link', { name, exact: true });
  await link.click();
  await expect(link).toHaveAttribute('aria-current', 'page');
}

export async function openCatalogActions(page: Page) {
  const menu = page.locator('#catalog-sync .transfer-menu');
  await expect(menu).toBeVisible();
  await expect(menu.locator('.sync-transfer button')).toHaveCount(2);
  for (const button of await menu.locator('.sync-transfer button').all()) await expect(button).toBeVisible();
}
