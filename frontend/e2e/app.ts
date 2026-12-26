import { test as base, expect, type APIRequestContext, type Locator, type Page } from '@playwright/test';
import type { Map } from 'maplibre-gl';

/**
 * Playwright's WebKit gives no origin private file system to a throwaway
 * context; Safari, with its profile on disk, does. WebKit tests get a context
 * with a profile on disk too.
 */
export const test = base.extend({
  context: async ({ context, browserName, playwright, baseURL }, provide, testInfo) => {
    if (browserName !== 'webkit') {
      await provide(context);
      return;
    }
    const { viewport, userAgent, deviceScaleFactor, isMobile, hasTouch } = testInfo.project.use;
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

async function superuser(request: APIRequestContext): Promise<Record<string, string>> {
  const admin = await request.post('/api/collections/_superusers/auth-with-password', {
    data: { identity: 'admin@e2e.test', password: 'e2e-admin-password' },
  });
  return { Authorization: (await admin.json()).token };
}

/**
 * Signs the page in as a new rider and returns the rider's id. Riders sign in
 * with Google only, so the tests' superuser opens password sign-in on this
 * throwaway database.
 */
export async function signIn(page: Page, request: APIRequestContext): Promise<string> {
  const headers = await superuser(request);
  expect(
    (
      await request.patch('/api/collections/users', {
        headers,
        data: { passwordAuth: { enabled: true, identityFields: ['email'] } },
      })
    ).ok(),
  ).toBe(true);

  const email = `rider-${crypto.randomUUID()}@e2e.test`;
  const password = 'rider-password';
  expect(
    (
      await request.post('/api/collections/users/records', {
        headers,
        data: { email, password, passwordConfirm: password, name: 'Rider' },
      })
    ).ok(),
  ).toBe(true);
  const auth = await (
    await request.post('/api/collections/users/auth-with-password', {
      data: { identity: email, password },
    })
  ).json();

  // Once per tab, not at every load: a reload must find what the app left.
  await page.addInitScript((value) => {
    if (!sessionStorage.getItem('e2e-signed-in')) {
      localStorage.setItem('pocketbase_auth', value);
      sessionStorage.setItem('e2e-signed-in', '1');
    }
  }, JSON.stringify({ token: auth.token, record: auth.record }));
  return auth.record.id;
}

/** A Node Buffer, which Playwright wants for files (no Node types here). */
function nodeBuffer(text: string) {
  return (globalThis as unknown as { Buffer: { from(text: string): never } }).Buffer.from(text);
}

/**
 * Uploads a trail across the test archives' area, owned by `owner`. Only on a
 * server of the test's own: on the shared one, it would show up in the others.
 */
export async function createTrail(request: APIRequestContext, name: string, owner: string): Promise<void> {
  const gpx = `<?xml version="1.0"?>
<gpx version="1.1" creator="e2e" xmlns="http://www.topografix.com/GPX/1/1">
  <trk><name>${name}</name><trkseg>
    <trkpt lat="46.102" lon="7.302"/><trkpt lat="46.104" lon="7.306"/><trkpt lat="46.106" lon="7.310"/>
  </trkseg></trk>
</gpx>`;
  const response = await request.post('/api/collections/trails/records', {
    headers: await superuser(request),
    multipart: {
      name,
      level: 'S1',
      owner,
      ridden: 'true',
      file: { name: 'trail.gpx', mimeType: 'application/gpx+xml', buffer: nodeBuffer(gpx) },
    },
  });
  expect(response.ok(), await response.text()).toBe(true);
}

/** The ETag of the server's trail archive, once it is built. */
export async function trailArchiveETag(request: APIRequestContext): Promise<string> {
  let etag = '';
  await expect
    .poll(
      async () => {
        const response = await request.head('/api/offline/trails.pmtiles');
        etag = response.headers()['etag'] ?? '';
        return response.status();
      },
      { message: 'the trail archive is built', intervals: [2_000], timeout: 60_000 },
    )
    .toBe(200);
  return etag;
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

/** The offline settings: Base map, then the settings beside Offline. */
export async function openOfflineSettings(page: Page): Promise<void> {
  await page.getByTitle('Base map').click();
  await page.getByRole('button', { name: 'Offline settings' }).click();
}

/** A section of the offline settings, by its heading. */
export function offlineSection(page: Page, heading: string): Locator {
  return page.locator('section').filter({ has: page.getByRole('heading', { name: heading, exact: true }) });
}

/** Frames the test archives' area and downloads it; the settings stay open. */
export async function downloadTestArea(page: Page): Promise<void> {
  await mapReady(page);
  // The test archives cover 7.300-7.312 E, 46.100-46.108 N.
  await page.evaluate(() => window.__map.jumpTo({ center: [7.306, 46.104], zoom: 14 }));
  await openOfflineSettings(page);
  await page.getByRole('button', { name: 'CHOOSE AREA' }).click();
  await page.getByRole('button', { name: 'USE THIS VIEW' }).click();
  await expect(offlineSection(page, 'AREA').getByRole('button', { name: 'REMOVE' })).toBeVisible({
    timeout: 60_000,
  });
}

/** The Offline choice of the base map picker, the picker open. */
export async function offlineBaseMap(page: Page): Promise<Locator> {
  await page.getByTitle('Base map').click();
  return page.getByRole('region', { name: 'Offline' }).getByRole('button', { name: 'Offline', exact: true });
}
