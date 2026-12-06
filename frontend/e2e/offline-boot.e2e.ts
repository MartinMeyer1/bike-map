import { expect, test } from '@playwright/test';

// Guarantees the app opens with no signal at all once it was opened online
// once: on a ride, the rider launches it where there is no network.
test('after a first visit, the app opens without network', async ({ page, context }) => {
  await page.goto('/');
  await expect(page.getByTitle('Base map')).toBeVisible();
  await expect
    .poll(() => page.evaluate(() => navigator.serviceWorker.controller !== null), {
      message: 'a service worker controls the page',
    })
    .toBe(true);

  await context.setOffline(true);
  await page.reload();

  await expect(page.getByTitle('Base map')).toBeVisible();
});
