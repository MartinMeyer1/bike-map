import { expect, type Page } from '@playwright/test';
import {
  createTrail,
  downloadTestArea,
  mapReady,
  offlineBaseMap,
  signIn,
  test,
  trailArchiveETag,
  waitUntilInstalled,
} from './app';

// A server per device (playwright.config.ts): the trails added here change the
// trail count on every screen, and the archive that must not change below.
const PORTS: Record<string, number> = { desktop: 18093, android: 18094, iphone: 18095 };
test.use({
  baseURL: async ({ browserName: _ }, provide, testInfo) => {
    await provide(`http://127.0.0.1:${PORTS[testInfo.project.name]}`);
  },
});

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
  test.setTimeout(300_000);
  const rider = await signIn(page, request);
  await trailArchiveETag(request);

  await page.goto('/');
  await waitUntilInstalled(page);
  await downloadTestArea(page);
  await page.getByRole('button', { name: 'Close modal' }).click();
  await (await offlineBaseMap(page)).click();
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
    .poll(() => drawnTrails(page, name), { message: 'the new trail reaches the phone', timeout: 60_000 })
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
  await expect.poll(() => drawnTrails(page, name), { message: 'the trail draws offline', timeout: 60_000 }).toBeGreaterThan(0);
});
