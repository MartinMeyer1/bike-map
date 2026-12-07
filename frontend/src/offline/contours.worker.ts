/// <reference lib="webworker" />
import mlcontour from 'maplibre-contour';
import { archive, readTile, tileUrl } from './archive';

/*
 * Traces the contour lines of a terrain archive, off the page's thread: a
 * tile takes tens of milliseconds on a phone, and on the page's thread it
 * lands between the frames of a zoom (measured in docs/offline-maps.md,
 * Smoothness). contours.ts passes MapLibre's requests here.
 */

export type ContourRequest = { id: number; dem: string; z: number; x: number; y: number } | { id: number; cancel: true };
export type ContourResponse = { id: number; data: ArrayBuffer } | { id: number; error: string };

/** [minor, major] contour spacing in metres by zoom; majors are labelled. */
const THRESHOLDS: Record<number, [number, number]> = {
  10: [500, 1000],
  11: [200, 1000],
  12: [100, 500],
  13: [100, 500],
  14: [50, 250],
  15: [20, 100],
};

/** The spacing of the highest zoom at or below z; none below the first. */
function levels(z: number): number[] {
  const at = Math.max(...Object.keys(THRESHOLDS).map(Number).filter((zoom) => zoom <= z));
  return THRESHOLDS[at] ?? [];
}

type DemManager = InstanceType<typeof mlcontour.LocalDemManager>;
const managers = new Map<string, Promise<DemManager>>();

/** The contour generator of a terrain archive, with its tile caches. */
function manager(dem: string): Promise<DemManager> {
  let manager = managers.get(dem);
  if (!manager) {
    manager = archive(dem).getHeader().then(({ maxZoom }) => new mlcontour.LocalDemManager({
      demUrlPattern: tileUrl(dem),
      cacheSize: 100,
      encoding: 'terrarium',
      maxzoom: maxZoom,
      // Past the edge of the stored area there is no terrain: trace with the
      // neighbours that exist rather than fail the edge tiles.
      sparse: true,
      timeoutMs: 10_000,
      getTile: async (url, abort) => {
        const data = await readTile(url, abort.signal);
        if (!data) {
          throw Object.assign(new Error(`No terrain tile at ${url}`), { status: 404 });
        }
        return { data: new Blob([data]) };
      },
    }));
    managers.set(dem, manager);
  }
  return manager;
}

const worker = self as unknown as DedicatedWorkerGlobalScope;
const running = new Map<number, AbortController>();

worker.onmessage = async ({ data: request }: MessageEvent<ContourRequest>) => {
  if ('cancel' in request) {
    running.get(request.id)?.abort();
    return;
  }
  const { id, dem, z, x, y } = request;
  const abort = new AbortController();
  running.set(id, abort);
  try {
    const { arrayBuffer } = await (await manager(dem)).fetchContourTile(
      z,
      x,
      y,
      {
        levels: levels(z),
        elevationKey: 'ele',
        levelKey: 'level',
        contourLayer: 'contours',
        // 512 px terrain tiles: a contour tile is traced from a quarter of its
        // parent.
        overzoom: 1,
      },
      abort,
    );
    worker.postMessage({ id, data: arrayBuffer } satisfies ContourResponse, [arrayBuffer]);
  } catch (error) {
    worker.postMessage({ id, error: String(error) } satisfies ContourResponse);
  } finally {
    running.delete(id);
  }
};
