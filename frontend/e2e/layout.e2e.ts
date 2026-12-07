import { expect, type Locator } from '@playwright/test';
import { mapReady, signIn, test } from './app';

/**
 * Entirely on screen and the one thing a tap there hits: nothing (another
 * panel, the sheet, the edge of the screen) covers it.
 */
async function expectReachable(control: Locator): Promise<void> {
  await expect(control).toBeInViewport({ ratio: 1 });
  const hit = await control.evaluate((element) => {
    const box = element.getBoundingClientRect();
    const top = document.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2);
    return top !== null && (element.contains(top) || top.contains(element));
  });
  expect(hit, 'a tap on it reaches it').toBe(true);
}

const screens = {
  'small phone': { width: 375, height: 667 },
  'phone in landscape': { width: 844, height: 390 },
};

for (const [screen, size] of Object.entries(screens)) {
  // Guarantees the map controls, the offline dialog and the area picker can
  // be used on small and sideways screens, in every engine.
  test(`offline maps can be used on a ${screen}`, async ({ page, request }) => {
    await page.setViewportSize(size);
    await signIn(page, request);
    await page.goto('/');
    await mapReady(page);

    await expectReachable(page.getByTitle('Base map'));
    await expectReachable(page.getByTitle('Click to get current location'));

    await page.getByTitle('Base map').click();
    await expectReachable(page.getByRole('button', { name: 'OFFLINE', exact: true }));
    await page.getByRole('button', { name: 'Offline settings' }).click();
    // The dialog may scroll; each control must be reachable once there.
    for (const control of [
      page.getByRole('button', { name: 'DOWNLOAD' }),
      page.getByRole('button', { name: 'CHOOSE AREA' }),
      page.getByRole('button', { name: 'Close modal' }),
    ]) {
      await control.scrollIntoViewIfNeeded();
      await expectReachable(control);
    }

    await page.getByRole('button', { name: 'CHOOSE AREA' }).click();
    await expectReachable(page.getByRole('button', { name: 'USE THIS VIEW' }));
    await expectReachable(page.getByRole('button', { name: 'CANCEL' }));
  });
}

// Guarantees that beside the trail panel, the area picker frames and
// downloads the map one can see, not the strip under the panel too.
test('the area picker takes only the map beside the panel', async ({ page, context, request, isMobile }) => {
  test.skip(isMobile, 'the panel is beside the map on desktop only');
  await signIn(page, request);
  // The download runs in a worker: routed on the context, as in
  // offline-refusals.e2e.ts. Only its bbox matters here.
  let bbox = '';
  await context.route('**/api/offline/osm.pmtiles?*', (route) => {
    bbox = new URL(route.request().url()).searchParams.get('bbox') ?? '';
    return route.abort();
  });
  await page.goto('/');
  await mapReady(page);
  await page.getByTitle('Base map').click();
  await page.getByRole('button', { name: 'Offline settings' }).click();
  await page.getByRole('button', { name: 'CHOOSE AREA' }).click();

  const picker = page.getByRole('dialog', { name: 'Choose an area to download' });
  const frame = picker.locator('xpath=preceding-sibling::div[1]');
  const panel = await page.evaluate(() =>
    Number.parseFloat(getComputedStyle(document.documentElement).getPropertyValue('--bm-sidebar-width')),
  );
  expect(panel).toBeGreaterThan(0);
  expect((await frame.boundingBox())?.x).toBe(panel);

  const visible = await page.evaluate((left) => {
    const map = window.__map;
    const { clientWidth, clientHeight } = map.getContainer();
    const sw = map.unproject([left, clientHeight]);
    const ne = map.unproject([clientWidth, 0]);
    return [sw.lng, sw.lat, ne.lng, ne.lat];
  }, panel);
  await page.getByRole('button', { name: 'USE THIS VIEW' }).click();
  await expect.poll(() => bbox).not.toBe('');
  const picked = bbox.split(',').map(Number);
  for (const [i, edge] of visible.entries()) {
    expect(picked[i]).toBeCloseTo(edge, 4);
  }
});
