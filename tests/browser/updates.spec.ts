import { test, expect } from '@playwright/test';
import { createServer } from 'node:http';
import { startRuntime } from '../support/runtime.mjs';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { root } from '../support/runtime.mjs';

test('the installed UI notifies about a compatible release and hands off to the CLI', async ({
  page
}) => {
  const latest = '99.0.0';
  const host = '@warigari/cli-' + process.platform + '-' + process.arch;
  const manifest = JSON.parse(
    readFileSync(path.join(root, 'packages/launcher/package.json'), 'utf8')
  );
  const targets = Object.fromEntries(
    Object.keys(manifest.optionalDependencies).map((name) => [name, latest])
  );
  let reads = 0;
  const server = createServer((request, response) => {
    reads++;
    const pathname = decodeURIComponent(request.url ?? '');
    const records: Record<string, unknown> = {
      '/-/package/warigari/dist-tags': { latest },
      ['/warigari/' + latest]: {
        name: 'warigari',
        version: latest,
        warigariApiVersion: 1,
        warigariSchemaVersion: 1,
        optionalDependencies: targets
      },
      ['/' + host + '/' + latest]: {
        name: host,
        version: latest,
        os: [process.platform],
        cpu: [process.arch]
      }
    };
    response.writeHead(records[pathname] ? 200 : 404, { 'Content-Type': 'application/json' });
    response.end(JSON.stringify(records[pathname] ?? {}));
  });
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
  let runtime;
  try {
    const address = server.address();
    if (!address || typeof address === 'string') throw new Error('Missing loopback address');
    runtime = await startRuntime({
      environment: {
        WARIGARI_UPDATE_REGISTRY: 'http://127.0.0.1:' + address.port,
        WARIGARI_PACKAGE_LAUNCH: path.join(root, 'packages/launcher')
      }
    });
    await page.goto(runtime.launchURL);
    const banner = page.getByRole('link', { name: 'Warigari ' + latest + ' is available' });
    await expect(banner).toBeVisible();
    await banner.click();
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Diagnostics & updates');
    await expect(page.locator('#updates')).toBeVisible();
    await expect(page.locator('#updates')).toContainText('wrgr upgrade --yes');
    await expect(page.getByTestId('app-version')).not.toHaveText(latest);
    await page.getByRole('button', { name: 'Check for updates' }).click();
    await expect(page.locator('#updates').getByText(`Version ${latest} is available.`)).toBeVisible();
    expect(reads).toBe(6);
    await page.locator('#updates').screenshot({ path: 'test-results/phase-10-update-panel.png' });
  } finally {
    if (runtime) await runtime.stop();
    server.closeAllConnections();
    await new Promise<void>((resolve) => server.close(() => resolve()));
  }
});
