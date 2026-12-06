import { expect } from '@playwright/test';
import { mapReady, signIn, test, waitUntilInstalled } from './app';

// Guarantees the whole offline chain: a rider frames an area, downloads it,
// and with no network the map still draws its streets and its terrain (the
// contour lines are traced from the terrain archive) from the phone alone.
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
  const offlineMode = page.getByLabel('Use the stored map');
  await expect(offlineMode).toBeEnabled({ timeout: 30_000 });
  await offlineMode.check();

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
});
