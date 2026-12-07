// What the page answers MapLibre for contour tiles when the contour worker fails.
import { afterEach, expect, it, vi } from 'vitest';

afterEach(() => {
  vi.unstubAllGlobals();
  vi.resetModules();
});

/** A Worker that never answers; `fail` makes it error, as a crash or a script that cannot load. */
class FailingWorker {
  static last: FailingWorker;
  onerror: ((event: unknown) => void) | null = null;
  onmessage: unknown = null;
  constructor() {
    FailingWorker.last = this;
  }
  postMessage() {}
  terminate() {}
  fail() {
    this.onerror?.({ message: 'boom' });
  }
}

// Guarantees a failed worker fails its tiles: left pending, MapLibre would
// wait for them forever and the contours would silently never draw.
it('a failed contour worker rejects the tiles it was tracing', async () => {
  vi.stubGlobal('Worker', FailingWorker);
  const { contourTile } = await import('./contours');

  const tile = contourTile('offline-contours://dem-a.pmtiles/14/8524/5813', new AbortController().signal);
  FailingWorker.last.fail();

  await expect(tile).rejects.toThrow();
});

// Guarantees one failure does not end contours for the session: the next
// tile starts a new worker.
it('the tile after a failure gets a new worker', async () => {
  vi.stubGlobal('Worker', FailingWorker);
  const { contourTile } = await import('./contours');

  const first = contourTile('offline-contours://dem-a.pmtiles/14/8524/5813', new AbortController().signal);
  const failed = FailingWorker.last;
  failed.fail();
  await expect(first).rejects.toThrow();

  void contourTile('offline-contours://dem-a.pmtiles/14/8525/5813', new AbortController().signal).catch(() => {});
  expect(FailingWorker.last).not.toBe(failed);
});
