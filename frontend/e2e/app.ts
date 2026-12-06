import { test as base, expect, type APIRequestContext, type Page } from '@playwright/test';
import type { Map } from 'maplibre-gl';

const API = 'http://127.0.0.1:18092';

/**
 * Playwright's WebKit gives no origin private file system to a throwaway
 * context; Safari, with its profile on disk, does. WebKit tests get a context
 * with a profile on disk too.
 */
export const test = base.extend({
  context: async ({ context, browserName, playwright }, provide, testInfo) => {
    if (browserName !== 'webkit') {
      await provide(context);
      return;
    }
    const { baseURL, viewport, userAgent, deviceScaleFactor, isMobile, hasTouch } = testInfo.project.use;
    const persistent = await playwright.webkit.launchPersistentContext(testInfo.outputPath('profile'), {
      baseURL,
      viewport,
      userAgent,
      deviceScaleFactor,
      isMobile,
      hasTouch,
    });
    await provide(persistent);
    await persistent.close();
  },
});

/**
 * Signs the page in as a new rider. Riders sign in with Google only, so the
 * tests' superuser opens password sign-in on this throwaway database.
 */
export async function signIn(page: Page, request: APIRequestContext): Promise<void> {
  const admin = await request.post(`${API}/api/collections/_superusers/auth-with-password`, {
    data: { identity: 'admin@e2e.test', password: 'e2e-admin-password' },
  });
  const headers = { Authorization: (await admin.json()).token };
  expect(
    (
      await request.patch(`${API}/api/collections/users`, {
        headers,
        data: { passwordAuth: { enabled: true, identityFields: ['email'] } },
      })
    ).ok(),
  ).toBe(true);

  const email = `rider-${crypto.randomUUID()}@e2e.test`;
  const password = 'rider-password';
  expect(
    (
      await request.post(`${API}/api/collections/users/records`, {
        headers,
        data: { email, password, passwordConfirm: password, name: 'Rider' },
      })
    ).ok(),
  ).toBe(true);
  const auth = await (
    await request.post(`${API}/api/collections/users/auth-with-password`, {
      data: { identity: email, password },
    })
  ).json();

  await page.addInitScript((value) => {
    localStorage.setItem('pocketbase_auth', value);
  }, JSON.stringify({ token: auth.token, record: auth.record }));
}

declare global {
  interface Window {
    /** The app's MapLibre map, exposed by e2e builds (VITE_E2E). */
    __map: Map;
  }
}

/** Waits for the app's map; read it in `page.evaluate` as `window.__map`. */
export async function mapReady(page: Page): Promise<void> {
  await page.waitForFunction(() => window.__map !== undefined);
}

/** Waits until the service worker controls the page: then it opens offline. */
export async function waitUntilInstalled(page: Page): Promise<void> {
  await expect
    .poll(() => page.evaluate(() => navigator.serviceWorker.controller !== null), {
      message: 'a service worker controls the page',
    })
    .toBe(true);
}
