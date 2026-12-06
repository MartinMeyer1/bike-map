import { expect, type Page } from '@playwright/test';
import { createTrail, mapReady, signIn, test, trailArchiveETag, waitUntilInstalled } from './app';

interface Stored {
  file: string;
  etag: string;
}

async function storedTrails(page: Page): Promise<Stored | null> {
  return page.evaluate(() => JSON.parse(localStorage.getItem('bikemap-offline') ?? '{}').trails ?? null);
}

async function drawnTrails(page: Page, name: string): Promise<number> {
  await mapReady(page);
  return page.evaluate(
    (name) =>
      window.__map
        .querySourceFeatures('trails', { sourceLayer: 'trails' })
        .filter((feature) => feature.properties.name === name).length,
    name,
  );
}

// Guarantees the stored trails follow the server: a trail added after the
// download reaches the phone at its next launch online and draws offline,
// and a launch when nothing changed downloads nothing (304).
test('stored trails follow the server, for free when unchanged', async ({ page, context, request }) => {
  test.setTimeout(180_000);
  const rider = await signIn(page, request);
  await trailArchiveETag(request);

  await page.goto('/');
  await waitUntilInstalled(page);
  await mapReady(page);
  await page.evaluate(() => window.__map.jumpTo({ center: [7.306, 46.104], zoom: 14 }));
  await page.getByTitle('Base map').click();
  await page.getByRole('button', { name: 'OFFLINE MAPS' }).click();
  await page.getByRole('button', { name: 'CHOOSE AREA' }).click();
  await page.getByRole('button', { name: 'USE THIS VIEW' }).click();
  await page.getByLabel('Use the stored map').check({ timeout: 30_000 });
  await expect.poll(() => storedTrails(page), { message: 'trails stored with the area' }).not.toBeNull();

  const name = `Trail ${crypto.randomUUID()}`;
  await createTrail(request, name, rider);

  // The server rebuilds its archive once trail changes settle; each launch
  // online checks the stored copy against it.
  const before = (await storedTrails(page))?.etag;
  await expect
    .poll(async () => (await trailArchiveETag(request)) !== before, {
      message: 'the server rebuilds its trail archive',
      intervals: [2_000],
      timeout: 90_000,
    })
    .toBe(true);
  await page.reload();
  await expect
    .poll(() => drawnTrails(page, name), { message: 'the new trail reaches the phone', timeout: 15_000 })
    .toBeGreaterThan(0);

  // A launch while the server's archive is the stored one asks with the
  // stored ETag and is answered 304: the file is kept, not downloaded again.
  const stored = await storedTrails(page);
  expect(stored?.etag).toBe(await trailArchiveETag(request));
  const answer = page.waitForResponse((response) => response.url().includes('/api/offline/trails.pmtiles'));
  await page.reload();
  expect((await answer).status()).toBe(304);
  expect(await storedTrails(page)).toEqual(stored);

  await context.setOffline(true);
  await page.reload();
  await expect.poll(() => drawnTrails(page, name), { message: 'the trail draws offline' }).toBeGreaterThan(0);
});
