import type { ContourRequest, ContourResponse } from './contours.worker';

/*
 * Contour line tiles of a terrain archive, read by MapLibre as
 * offline-contours://<terrain file>/{z}/{x}/{y} and traced in
 * contours.worker.ts.
 */

export function contourTileUrl(dem: string): string {
  return `offline-contours://${dem}/{z}/{x}/{y}`;
}

let worker: Worker | null = null;
let nextId = 0;
const pending = new Map<number, (response: ContourResponse) => void>();

function contourWorker(): Worker {
  if (!worker) {
    worker = new Worker(new URL('./contours.worker.ts', import.meta.url), { type: 'module' });
    worker.onmessage = ({ data }: MessageEvent<ContourResponse>) => pending.get(data.id)?.(data);
  }
  return worker;
}

/** The contour tile at an offline-contours:// URL, as a vector tile. */
export function contourTile(url: string, signal: AbortSignal): Promise<ArrayBuffer> {
  const match = /^offline-contours:\/\/([^/]+)\/(\d+)\/(\d+)\/(\d+)$/.exec(url);
  if (!match) {
    return Promise.reject(new Error(`Not a contour tile: ${url}`));
  }
  const [, dem, z, x, y] = match;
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
    post({ id, dem, z: Number(z), x: Number(x), y: Number(y) });
  });
}
