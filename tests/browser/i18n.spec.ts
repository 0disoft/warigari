import { expect, test } from '@playwright/test';
import { startRuntime } from '../support/runtime.mjs';
import { openView } from '../support/browser-navigation';

test.use({ locale: 'ko-KR' });

test('appearance follows the system until an explicit choice is made and saved across launches', async ({ page }) => {
  await page.emulateMedia({ colorScheme: 'dark' });
  const first = await startRuntime();
  const appearance = page.getByRole('combobox', { name: '화면 테마', exact: true });
  const documentRoot = page.locator('html');
  try {
    await page.goto(first.launchURL);
    await expect(appearance).toHaveValue('system');
    await expect(documentRoot).toHaveCSS('color-scheme', 'dark');
    await openView(page, '작업공간');
    const root = page.getByLabel('작업공간 루트', { exact: true });
    await root.fill(first.workspaceRoot);

    await page.emulateMedia({ colorScheme: 'light' });
    await expect(documentRoot).toHaveCSS('color-scheme', 'light');
    await appearance.selectOption({ label: '다크' });
    await expect(documentRoot).toHaveCSS('color-scheme', 'dark');
    await expect(root).toHaveValue(first.workspaceRoot);
  } finally {
    await first.stop();
  }

  const second = await startRuntime();
  try {
    await page.goto(second.launchURL);
    await expect(appearance).toHaveValue('dark');
    await expect(documentRoot).toHaveCSS('color-scheme', 'dark');
    await appearance.selectOption({ label: '라이트' });
    await page.emulateMedia({ colorScheme: 'dark' });
    await expect(documentRoot).toHaveCSS('color-scheme', 'light');
    await appearance.selectOption('system');
    await expect(documentRoot).toHaveCSS('color-scheme', 'dark');
    await page.reload();
    await expect(appearance).toHaveValue('system');
  } finally {
    await second.stop();
  }
});

test('language follows the browser and a manual choice survives a new local UI launch', async ({ page }) => {
  const first = await startRuntime();
  try {
    await page.goto(first.launchURL);
    await expect(page.locator('html')).toHaveAttribute('lang', 'ko');
    await expect(page.getByRole('link', { name: '목록 동기화', exact: true })).toBeVisible();
    await expect(page.getByText('로컬 연결됨', { exact: true })).toBeVisible({ timeout: 20_000 });
    await openView(page, '진단 및 업데이트');
    await expect(page.getByText('설치된 도구를 확인합니다. GitHub 인증은 별도로 확인하세요.')).toBeVisible();
    await expect(page.getByRole('region', { name: '앱 디렉터리 경로' }).getByText(first.dataDirectory, { exact: true })).toBeVisible();

    await openView(page, '작업공간');
    await expect(page.getByRole('heading', { name: '첫 작업공간 설정' })).toBeVisible();
    await page.getByLabel('작업공간 이름', { exact: true }).fill('My projects');
    await page.getByLabel('작업공간 루트', { exact: true }).fill(first.workspaceRoot);
    await page.getByRole('button', { name: '작업공간 미리 보기', exact: true }).click();
    await expect(page.getByRole('heading', { name: '작업공간 변경 검토' })).toBeVisible();

    await page.getByRole('combobox', { name: '언어', exact: true }).selectOption('en');
    await expect(page.locator('html')).toHaveAttribute('lang', 'en');
    await expect(page.getByRole('heading', { name: 'Review workspace change' })).toBeVisible();
    await expect(page.getByLabel('Workspace name', { exact: true })).toHaveValue('My projects');
    await expect(page.getByLabel('Workspace root', { exact: true })).toHaveValue(first.workspaceRoot);
    await page.getByRole('button', { name: 'Apply plan', exact: true }).click();
    await expect(page.getByText('Workspace settings saved.', { exact: true })).toBeVisible();

    await page.getByRole('combobox', { name: 'Language', exact: true }).selectOption('ko');
    await expect(page.getByText('작업공간 설정을 저장했습니다.', { exact: true })).toBeVisible();
    await openView(page, '프로젝트');
    await page.getByLabel('관리할 작업공간', { exact: true }).selectOption({ label: 'My projects' });
    await page.getByRole('button', { name: '폴더 스캔', exact: true }).click();
    await expect(page.getByRole('heading', { name: 'My projects에서 프로젝트 찾기' })).toBeVisible();
    await page.getByRole('combobox', { name: '언어', exact: true }).selectOption('en');
  } finally {
    await first.stop();
  }

  const second = await startRuntime();
  try {
    await page.goto(second.launchURL);
    await expect(page.locator('html')).toHaveAttribute('lang', 'en');
    await expect(page.getByText('Connected locally', { exact: true })).toBeVisible({ timeout: 20_000 });
    const language = page.getByRole('combobox', { name: 'Language', exact: true });
    await expect(language).toHaveValue('en');
    await language.selectOption('ko');
    await openView(page, '작업공간');
    await expect(page.getByRole('heading', { name: '첫 작업공간 설정' })).toBeVisible();
    await page.reload();
    await expect(page.getByRole('combobox', { name: '언어', exact: true })).toHaveValue('ko');
  } finally {
    await second.stop();
  }
});

const additionalLanguages = [
  { browserLocale: 'es-MX', locale: 'es', language: 'Idioma', catalog: 'Sincronización del catálogo' },
  { browserLocale: 'hi-IN', locale: 'hi', language: 'भाषा', catalog: 'कैटलॉग सिंक' },
  { browserLocale: 'zh-CN', locale: 'zh-Hans', language: '语言', catalog: '目录同步' },
  { browserLocale: 'fr-CA', locale: 'fr', language: 'Langue', catalog: 'Synchronisation du catalogue' }
];

for (const { browserLocale, locale, language, catalog } of additionalLanguages) {
  test.describe(browserLocale, () => {
    test.use({ locale: browserLocale });

    test('uses the translated workbench and preserves manual language selection', async ({ page }) => {
      const runtime = await startRuntime();
      try {
        await page.goto(runtime.launchURL);
        await expect(page.locator('html')).toHaveAttribute('lang', locale);
        await expect(page.getByRole('link', { name: catalog, exact: true })).toBeVisible();
        const picker = page.getByRole('combobox', { name: language, exact: true });
        await expect(picker).toHaveValue(locale);

        await picker.selectOption('en');
        await expect(page.getByRole('combobox', { name: 'Language', exact: true })).toHaveValue('en');
        await page.reload();
        await expect(page.locator('html')).toHaveAttribute('lang', 'en');

        await page.getByRole('combobox', { name: 'Language', exact: true }).selectOption(locale);
        await expect(picker).toHaveValue(locale);
        await expect(page.getByRole('link', { name: catalog, exact: true })).toBeVisible();
      } finally {
        await runtime.stop();
      }
    });
  });
}
