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
