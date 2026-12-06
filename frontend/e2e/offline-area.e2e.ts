import { expect } from '@playwright/test';
import { mapReady, signIn, test, waitUntilInstalled } from './app';

// Guarantees the whole offline chain: a rider frames an area, downloads it,
// and with no network the map still draws its streets, its terrain (the
// contour lines are traced from the terrain archive) and its labels (the
// fonts were stored with the area) from the phone alone, opening on it by
// itself.
test('a downloaded area draws with no network', async ({ page, context, request }) => {
  await signIn(page, request);
  await page.goto('/');
  await waitUntilInstalled(page);
  // The test archives cover 7.300-7.312 E, 46.100-46.108 N.
  await mapReady(page);
  await page.evaluate(() => window.__map.jumpTo({ center: [7.306, 46.104], zoom: 14 }));

  await page.getByTitle('Base map').click();
  await page.getByRole('button', { name: 'OFFLINE MAPS' }).click();
  await page.getByRole('button', { name: 'CHOOSE AREA' }).click();
  await page.getByRole('button', { name: 'USE THIS VIEW' }).click();
  await expect(page.getByLabel('Use the stored map')).toBeEnabled({ timeout: 30_000 });

  // Opened later with no network: the app switches to the stored map itself.
  // Its style was never drawn online, so nothing of it is in the HTTP cache.

  // Fonts and sprites: MapLibre still draws a label it has no font for, as
  // nothing, so their requests are what tells.
  const assets = { loaded: 0, failed: [] as string[] };
  const isAsset = (url: string) => url.includes('/basemaps-assets/');
  page.on('requestfinished', (request) => {
    if (isAsset(request.url())) assets.loaded++;
  });
  page.on('requestfailed', (request) => {
    if (isAsset(request.url())) assets.failed.push(request.url());
  });

  await context.setOffline(true);
  await page.reload();

  for (const [source, layer] of [
    ['protomaps', 'earth'],
    ['offline-contours', 'contours'],
  ]) {
    await expect
      .poll(
        () =>
          page.evaluate(
            ([source, sourceLayer]) => window.__map?.querySourceFeatures(source, { sourceLayer }).length ?? 0,
            [source, layer],
          ),
        { message: `${source} draws offline`, timeout: 15_000 },
      )
      .toBeGreaterThan(0);
  }

  expect(assets.failed, 'fonts and sprites load offline').toEqual([]);
  expect(assets.loaded).toBeGreaterThan(0);
});

// Guarantees the storage figure follows a removal at once: it used to be
// read before the files were deleted, and was right only once the dialog
// was opened again.
test('removing an area frees its storage on screen', async ({ page, request }) => {
  await signIn(page, request);
  await page.goto('/');
  await waitUntilInstalled(page);
  await mapReady(page);
  await page.evaluate(() => window.__map.jumpTo({ center: [7.306, 46.104], zoom: 14 }));
  await page.getByTitle('Base map').click();
  await page.getByRole('button', { name: 'OFFLINE MAPS' }).click();
  await page.getByRole('button', { name: 'CHOOSE AREA' }).click();
  await page.getByRole('button', { name: 'USE THIS VIEW' }).click();
  await expect(page.getByLabel('Use the stored map')).toBeEnabled({ timeout: 30_000 });

  const section = (name: string) =>
    page.locator('section').filter({ has: page.getByRole('heading', { name, exact: true }) });
  // The bar is usage over quota; the browser's own figures are the truth.
  const shownVersusActual = async () => {
    const style = await section('STORAGE').locator('[style*="width"]').getAttribute('style');
    const { usage = 0, quota = 1 } = await page.evaluate(() => navigator.storage.estimate());
    return Math.abs(parseFloat(style!.replace('width:', '')) - (usage / quota) * 100);
  };

  await section('AREA').getByRole('button', { name: 'REMOVE' }).click();
  await expect(section('AREA').getByRole('button', { name: 'CHOOSE AREA' })).toBeVisible();
  await expect.poll(shownVersusActual, { message: 'the bar shows the usage left' }).toBeLessThan(0.001);
});
