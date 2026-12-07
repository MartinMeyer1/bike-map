import { parseTileUrl, tileUrl } from './archive';
import type { ContourRequest, ContourResponse } from './contours.worker';

/*
 * Contour line tiles of a terrain archive, read by MapLibre as
 * offline-contours://<terrain file>/{z}/{x}/{y}: the page passes each
 * request to contours.worker.ts, which traces it.
 */

const SCHEME = 'offline-contours';

export function contourTileUrl(dem: string): string {
  return tileUrl(dem, SCHEME);
}

let worker: Worker | null = null;
let nextId = 0;
const pending = new Map<number, (response: ContourResponse) => void>();

/** The contour worker, started at the first tile and again after a failure. */
function contourWorker(): Worker {
  if (!worker) {
    worker = new Worker(new URL('./contours.worker.ts', import.meta.url), { type: 'module' });
    worker.onmessage = ({ data }: MessageEvent<ContourResponse>) => pending.get(data.id)?.(data);
    // A crash, or a script that cannot load: fail the tiles it had, or
    // MapLibre waits for them forever.
    worker.onerror = (event) => {
      worker?.terminate();
      worker = null;
      for (const [id, answer] of pending) {
        answer({ id, error: `Contour worker failed: ${event.message}` });
      }
    };
  }
  return worker;
}

/** The contour tile at an offline-contours:// URL, as a vector tile. */
export function contourTile(url: string, signal: AbortSignal): Promise<ArrayBuffer> {
  const tile = parseTileUrl(url, SCHEME);
  if (!tile) {
    return Promise.reject(new Error(`Not a contour tile: ${url}`));
  }
  const id = nextId++;
  const post = (request: ContourRequest) => contourWorker().postMessage(request);
  return new Promise((resolve, reject) => {
    const cancel = () => {
      pending.delete(id);
      post({ id, cancel: true });
      reject(signal.reason);
    };
    signal.addEventListener('abort', cancel, { once: true });
    pending.set(id, (response) => {
      pending.delete(id);
      signal.removeEventListener('abort', cancel);
      if ('data' in response) {
        resolve(response.data);
      } else {
        reject(new Error(response.error));
      }
    });
    post({ id, dem: tile.file, z: tile.z, x: tile.x, y: tile.y });
  });
}
