import { expect } from '@playwright/test';
import {
  downloadTestArea,
  mapReady,
  offlineBaseMap,
  offlineSection,
  openOfflineSettings,
  signIn,
  test,
  waitUntilInstalled,
} from './app';

// Guarantees the whole offline chain: a rider frames an area, downloads it,
// and with no network the map still draws its streets, its terrain (the
// contour lines are traced from the terrain archive) and its labels (the
// fonts were stored with the area) from the phone alone, opening on it by
// itself.
test('a downloaded area draws with no network', async ({ page, context, request }) => {
  await signIn(page, request);
  await page.goto('/');
  await waitUntilInstalled(page);
  await downloadTestArea(page);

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
  await downloadTestArea(page);

  const section = (name: string) => offlineSection(page, name);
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

// Guarantees the stored map is chosen like any other base map: greyed out
// until an area is stored, drawn when chosen, and gone with its area.
test('the Offline map is chosen like the others', async ({ page, request }) => {
  await signIn(page, request);
  await page.goto('/');
  await mapReady(page);
  await expect(await offlineBaseMap(page)).toBeDisabled();
  await page.getByRole('button', { name: 'Close modal' }).click();

  await downloadTestArea(page);
  await page.getByRole('button', { name: 'Close modal' }).click();
  const offline = await offlineBaseMap(page);
  await expect(offline).toBeEnabled();
  await offline.click();
  await expect
    .poll(() => page.evaluate(() => window.__map.querySourceFeatures('protomaps', { sourceLayer: 'earth' }).length))
    .toBeGreaterThan(0);
  await expect(await offlineBaseMap(page)).toHaveAttribute('aria-pressed', 'true');
  await page.getByRole('button', { name: 'Close modal' }).click();

  await openOfflineSettings(page);
  await offlineSection(page, 'AREA').getByRole('button', { name: 'REMOVE' }).click();
  await page.getByRole('button', { name: 'Close modal' }).click();
  await expect.poll(() => page.evaluate(() => window.__map.getSource('protomaps') === undefined)).toBe(true);
  await expect(await offlineBaseMap(page)).toBeDisabled();
});
