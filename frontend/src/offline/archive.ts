import { PMTiles, type RangeResponse, type Source } from 'pmtiles';

/*
 * Tiles of the stored archives, read from the origin private file system.
 * Free of MapLibre: the contour worker reads terrain through it too.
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
    this.file ??= navigator.storage.getDirectory().then(async (dir) => (await dir.getFileHandle(this.name)).getFile());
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
