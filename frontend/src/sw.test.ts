// The service worker's update: a deploy must not pull the files of the build
// a page is running out from under it.
import { afterEach, describe, expect, it, vi } from 'vitest';

afterEach(() => {
  vi.unstubAllGlobals();
  vi.resetModules();
});

describe('service worker', () => {
  // Guarantees a new version waits until the pages of the old one are closed:
  // taking over at once deletes the old build's cache, and an open page then
  // fails to load the files it fetches late (the download worker), which the
  // server no longer has either.
  it('leaves open pages on their version until they close', async () => {
    const handlers: Record<string, (event: unknown) => void> = {};
    const skipWaiting = vi.fn(async () => {});
    vi.stubGlobal('__PRECACHE__', { version: 'new', files: ['/'] });
    vi.stubGlobal('caches', { open: async () => ({ addAll: async () => {} }) });
    vi.stubGlobal('self', {
      addEventListener: (type: string, handler: (event: unknown) => void) => {
        handlers[type] = handler;
      },
      skipWaiting,
    });

    // @ts-expect-error -- sw.ts is a script, not a module: run for its listeners.
    await import('./sw');
    const pending: Promise<unknown>[] = [];
    handlers.install({ waitUntil: (promise: Promise<unknown>) => pending.push(promise) });
    await Promise.all(pending);

    expect(skipWaiting).not.toHaveBeenCalled();
  });
});
