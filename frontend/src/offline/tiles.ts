import { addProtocol } from 'maplibre-gl';
import { PMTiles, type RangeResponse, type Source } from 'pmtiles';
import { openFile } from './files';

/*
 * Tiles of the stored archives, read by MapLibre as
 * offline://<file>/{z}/{x}/{y}. A protocol handler, on the page's thread,
 * rather than the service worker: MapLibre fetches tiles from its own
 * workers, and whether a service worker sees those requests differs between
 * browsers.
 */

export function tileUrl(file: string): string {
  return `offline://${file}/{z}/{x}/{y}`;
}

/** An OPFS file as a PMTiles source, opened at the first read. */
class OpfsSource implements Source {
  private file: Promise<File> | null = null;

  constructor(private readonly name: string) {}

  getKey(): string {
    return this.name;
  }

  async getBytes(offset: number, length: number): Promise<RangeResponse> {
    this.file ??= openFile(this.name);
    const file = await this.file;
    return { data: await file.slice(offset, offset + length).arrayBuffer() };
  }
}

const archives = new Map<string, PMTiles>();

/** The tile at an offline:// URL, or null if the archive has none there. */
export async function readTile(url: string, signal?: AbortSignal): Promise<ArrayBuffer | null> {
  const match = /^offline:\/\/([^/]+)\/(\d+)\/(\d+)\/(\d+)$/.exec(url);
  if (!match) {
    throw new Error(`Not an offline tile: ${url}`);
  }
  const [, name, z, x, y] = match;
  let archive = archives.get(name);
  if (!archive) {
    archive = new PMTiles(new OpfsSource(name));
    archives.set(name, archive);
  }
  const tile = await archive.getZxy(Number(z), Number(x), Number(y), signal);
  return tile?.data ?? null;
}

let registered = false;

/** Lets MapLibre read offline:// tiles. Before the first map; idempotent. */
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
}
