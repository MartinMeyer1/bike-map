import { expect } from '@playwright/test';
import { test } from './app';

const HINT = /Add BikeMap to your Home Screen/;

async function openOfflineMaps(page: import('@playwright/test').Page): Promise<void> {
  await page.goto('/');
  await page.getByTitle('Base map').click();
  await page.getByRole('button', { name: 'OFFLINE MAPS' }).click();
}

// Guarantees iPhone riders learn that Safari deletes the stored maps of a
// site not on the Home Screen after 7 days without a visit; installed, or on
// other systems, they are not bothered with it. Safari sets
// navigator.standalone, false in a tab and true once installed; Playwright's
// WebKit does not, so it is set here.
for (const standalone of [false, true]) {
  test(`iPhone ${standalone ? 'app' : 'tab'}: the Home Screen hint is ${standalone ? 'hidden' : 'shown'}`, async ({ page }) => {
    await page.addInitScript((value) => {
      Object.defineProperty(navigator, 'standalone', { value });
    }, standalone);
    await openOfflineMaps(page);
    await expect(page.getByText(HINT)).toHaveCount(standalone ? 0 : 1);
  });
}

test('no Home Screen hint off iOS', async ({ page }) => {
  await openOfflineMaps(page);
  await expect(page.getByText(HINT)).toHaveCount(0);
});

// Guarantees the app can be installed (Android asks for a manifest with a
// name, a start URL, standalone display and a large icon) and that the
// manifest and icon open offline.
test('the app is installable', async ({ page, context }) => {
  await page.goto('/');
  const href = await page.locator('link[rel=manifest]').getAttribute('href');
  expect(href).toBeTruthy();
  const manifest = await (await page.request.get(href!)).json();
  expect(manifest).toMatchObject({ name: 'BikeMap', start_url: '/', display: 'standalone' });
  expect(manifest.icons).toContainEqual(expect.objectContaining({ sizes: '512x512' }));

  await expect
    .poll(() => page.evaluate(() => navigator.serviceWorker.controller !== null))
    .toBe(true);
  await context.setOffline(true);
  for (const url of [href!, manifest.icons[0].src]) {
    expect(await page.evaluate(async (url) => (await fetch(url)).ok, url)).toBe(true);
  }
});
