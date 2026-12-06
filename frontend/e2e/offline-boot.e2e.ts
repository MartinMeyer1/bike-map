import { expect } from '@playwright/test';
import { signIn, test, waitUntilInstalled } from './app';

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

// Guarantees opening the app with no network keeps the rider signed in:
// only the server saying the session is over ends it, not a failed request.
test('opening the app offline keeps the rider signed in', async ({ page, context, request }) => {
  await signIn(page, request);
  await page.goto('/');
  await expect(page.getByRole('button', { name: 'Rider' })).toBeVisible();
  await waitUntilInstalled(page);

  await context.setOffline(true);
  const refresh = page.waitForEvent('requestfailed', (r) => r.url().includes('/auth-refresh'));
  await page.reload();
  await refresh;

  await context.setOffline(false);
  await page.reload();
  await expect(page.getByRole('button', { name: 'Rider' })).toBeVisible();
});

// Guarantees a session the server refuses still ends.
test('a session the server refuses signs the rider out', async ({ page, request }) => {
  await signIn(page, request);
  await page.goto('/');
  await expect(page.getByRole('button', { name: 'Rider' })).toBeVisible();

  await page.evaluate(() => {
    const auth = JSON.parse(localStorage.getItem('pocketbase_auth')!);
    // Still well formed and unexpired, so only the server can refuse it.
    const [header, payload] = auth.token.split('.');
    localStorage.setItem('pocketbase_auth', JSON.stringify({ ...auth, token: `${header}.${payload}.forged` }));
  });
  await page.reload();
  await expect(page.getByRole('button', { name: 'SIGN IN WITH GOOGLE' })).toBeVisible();
});
