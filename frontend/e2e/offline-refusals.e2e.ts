import { expect, type Page } from '@playwright/test';
import { mapReady, signIn, test } from './app';

/** The archive files in the origin private file system. */
async function storedFiles(page: Page): Promise<string[]> {
  return page.evaluate(async () => {
    const names: string[] = [];
    const dir = await navigator.storage.getDirectory();
    for await (const name of (dir as unknown as { keys(): AsyncIterable<string> }).keys()) {
      names.push(name);
    }
    return names;
  });
}

async function chooseArea(page: Page): Promise<void> {
  await mapReady(page);
  await page.evaluate(() => window.__map.jumpTo({ center: [7.306, 46.104], zoom: 14 }));
  await page.getByTitle('Base map').click();
  await page.getByRole('button', { name: 'OFFLINE MAPS' }).click();
  await page.getByRole('button', { name: 'CHOOSE AREA' }).click();
  await page.getByRole('button', { name: 'USE THIS VIEW' }).click();
}

// Refusals are faked by routing the download, which runs in a worker:
// Playwright's WebKit does not route worker requests. The handling is the
// same script in every engine, and WebKit's worker downloads are covered by
// offline-area.e2e.ts against the real server.
test.describe('refused downloads', () => {
  test.skip(({ browserName }) => browserName === 'webkit', 'WebKit does not route worker requests');

  // The backend's refusals (backend/apiHandlers/offline.go), as it sends them.
  const refusals = [
    { status: 422, message: 'area too large, choose a smaller one' },
    { status: 429, message: 'too many offline downloads this hour' },
    { status: 503, message: 'too many offline downloads right now, try again in a minute' },
    { status: 502, message: 'the map source is unavailable' },
  ];

  for (const { status, message } of refusals) {
    // Guarantees a refused download tells the rider why, stores nothing and
    // leaves the button to try again.
    test(`a ${status} refusal is shown and stores nothing`, async ({ page, context, request }) => {
      await signIn(page, request);
      // On the context: downloads run in a worker, which WebKit routes there.
      await context.route('**/api/offline/osm.pmtiles?*', (route) =>
        route.fulfill({ status, json: { status, message, data: {} } }),
      );
      await page.goto('/');
      await chooseArea(page);

      const shown = message.charAt(0).toUpperCase() + message.slice(1) + '.';
      await expect(page.getByText(shown)).toBeVisible();
      await expect(page.getByLabel('Use the stored map')).toBeDisabled();
      await expect(page.getByRole('button', { name: 'CHOOSE AREA' })).toBeEnabled();
      expect(await storedFiles(page)).toEqual([]);
    });
  }

  // Guarantees a cancelled download leaves no partial file behind.
  test('a cancelled download stores nothing', async ({ page, context, request }) => {
    await signIn(page, request);
    // The base map arrives, the terrain never does.
    await context.route('**/api/offline/dem.pmtiles?*', () => new Promise(() => {}));
    await page.goto('/');
    await chooseArea(page);

    await expect(page.getByText(/Downloading the terrain/)).toBeVisible({ timeout: 30_000 });
    await page.getByRole('button', { name: 'CANCEL' }).click();

    await expect(page.getByRole('button', { name: 'CHOOSE AREA' })).toBeEnabled();
    await expect(page.getByLabel('Use the stored map')).toBeDisabled();
    await expect.poll(() => storedFiles(page)).toEqual([]);
  });
});

// Guarantees signed-out riders are told to sign in rather than refused by
// the server.
test('an area needs a signed-in rider', async ({ page }) => {
  await page.goto('/');
  await page.getByTitle('Base map').click();
  await page.getByRole('button', { name: 'OFFLINE MAPS' }).click();
  await expect(page.getByText('Sign in to download an area.')).toBeVisible();
  await expect(page.getByRole('button', { name: 'CHOOSE AREA' })).toBeDisabled();
});
