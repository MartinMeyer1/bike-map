import { addProtocol } from 'maplibre-gl';
import { readTile } from './archive';
import { contourTile } from './contours';

/*
 * Tiles of the stored archives, read by MapLibre as
 * offline://<file>/{z}/{x}/{y}. A protocol handler, on the page's thread,
 * rather than the service worker: MapLibre fetches tiles from its own
 * workers, and whether a service worker sees those requests differs between
 * browsers.
 */

export { tileUrl } from './archive';

let registered = false;

/**
 * Lets MapLibre read offline:// tiles and offline-contours:// contour lines.
 * Before the first map; idempotent.
 */
export function registerOfflineTiles(): void {
  if (registered) {
    return;
  }
  registered = true;
  addProtocol('offline', async (params, abort) => ({
    // An empty vector tile draws nothing; sources carry the archive's bounds,
    // so raster tiles are not asked for outside it.
    data: (await readTile(params.url, abort.signal)) ?? new ArrayBuffer(0),
  }));
  addProtocol('offline-contours', async (params, abort) => ({ data: await contourTile(params.url, abort.signal) }));
}
