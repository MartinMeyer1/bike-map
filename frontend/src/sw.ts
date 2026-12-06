/// <reference lib="webworker" />

/*
 * The service worker: it keeps the app shell so the app opens with no
 * network. The build (`precache` in vite.config.ts) replaces __PRECACHE__
 * with every file of the build and a version that changes with any of them.
 *
 * Cache first: a rider in the mountains often has a signal that answers
 * nothing, and waiting on it would leave the screen blank. A new deploy
 * installs a new worker in the background; the app updates at the next
 * launch.
 */

declare const __PRECACHE__: { version: string; files: string[] };
// The app's tsconfig types `self` as a window.
const sw = self as unknown as ServiceWorkerGlobalScope;

const { version, files } = __PRECACHE__;
const CACHE = `app-${version}`;
const SHELL = '/';
const precached = new Set(files);

sw.addEventListener('install', (event) => {
  event.waitUntil(
    caches
      .open(CACHE)
      .then((cache) => cache.addAll(files))
      .then(() => sw.skipWaiting()),
  );
});

sw.addEventListener('activate', (event) => {
  event.waitUntil(
    caches
      .keys()
      .then((keys) =>
        Promise.all(
          keys.filter((key) => key.startsWith('app-') && key !== CACHE).map((key) => caches.delete(key)),
        ),
      )
      .then(() => sw.clients.claim()),
  );
});

sw.addEventListener('fetch', (event) => {
  const request = event.request;
  const url = new URL(request.url);
  if (request.method !== 'GET' || url.origin !== sw.location.origin) {
    return;
  }

  let path = url.pathname;
  if (!precached.has(path)) {
    // Any other page is a route of the app; the API and the PocketBase
    // dashboard are not.
    const appRoute =
      request.mode === 'navigate' && !path.startsWith('/api/') && !path.startsWith('/_/');
    if (!appRoute) {
      return;
    }
    path = SHELL;
  }
  event.respondWith(
    caches.match(path, { cacheName: CACHE }).then((cached) => cached ?? fetch(request)),
  );
});
