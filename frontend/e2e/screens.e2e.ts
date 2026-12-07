import { expect } from '@playwright/test';
import { mapReady, openOfflineSettings, signIn, test } from './app';

/*
 * How the offline screens look, per device, against reference images
 * (screens.e2e.ts-snapshots/, made in the Playwright image like CI). The map
 * and the storage figures change from run to run: the map is hidden (a mask
 * would paint over the dialog too), the figures masked. After a
 * deliberate change: npm run e2e:docker -- --update-snapshots
 */

// Guarantees the base map picker, the offline dialog and the area picker
// keep their design on each device; a broken style or layout shows up as a
// diff.
test('offline screens look as designed', async ({ page, request }) => {
  await signIn(page, request);
  await page.goto('/');
  await mapReady(page);
  await page.addStyleTag({ content: '.maplibregl-canvas { visibility: hidden !important; }' });
  const options = { mask: [page.locator('section').filter({ hasText: 'STORAGE' })] };

  await page.getByTitle('Base map').click();
  await expect(page.getByRole('button', { name: 'OFFLINE', exact: true })).toBeDisabled();
  await expect(page).toHaveScreenshot('base-map-picker.png', options);
  await page.getByRole('button', { name: 'Close modal' }).click();

  await openOfflineSettings(page);
  await expect(page.getByText(/used of .* available/)).toBeVisible();
  await expect(page).toHaveScreenshot('offline-dialog.png', options);

  await page.getByRole('button', { name: 'CHOOSE AREA' }).click();
  // The figures follow the map through a React render: under load the
  // screenshot could catch those of the view before the jump.
  const area = page.getByRole('dialog', { name: 'Choose an area to download' }).getByText(/km²/);
  const before = await area.textContent();
  await page.evaluate(() => window.__map.jumpTo({ center: [7.306, 46.104], zoom: 14 }));
  await expect(area).not.toHaveText(before ?? '');
  await expect(page).toHaveScreenshot('area-picker.png', options);
});
