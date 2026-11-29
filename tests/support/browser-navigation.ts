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
