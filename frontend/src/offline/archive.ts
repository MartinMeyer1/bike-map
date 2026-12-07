import { PMTiles, type RangeResponse, type Source } from 'pmtiles';

/*
 * The stored archives, read from the origin private file system, and the
 * URLs MapLibre asks their tiles by: <scheme>://<file>/{z}/{x}/{y}. Free of
 * MapLibre: the contour worker reads terrain through it too.
 */

export function tileUrl(file: string, scheme = 'offline'): string {
  return `${scheme}://${file}/{z}/{x}/{y}`;
}

/** The file and tile of a tileUrl, or null if the URL is not one of `scheme`. */
export function parseTileUrl(url: string, scheme = 'offline'): { file: string; z: number; x: number; y: number } | null {
  const match = /^([a-z-]+):\/\/([^/]+)\/(\d+)\/(\d+)\/(\d+)$/.exec(url);
  if (!match || match[1] !== scheme) {
    return null;
  }
  const [, , file, z, x, y] = match;
  return { file, z: Number(z), x: Number(x), y: Number(y) };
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

/** A stored archive, opened once per file. */
export function archive(file: string): PMTiles {
  let archive = archives.get(file);
  if (!archive) {
    archive = new PMTiles(new OpfsSource(file));
    archives.set(file, archive);
  }
  return archive;
}

/** The tile at an offline:// URL, or null if the archive has none there. */
export async function readTile(url: string, signal?: AbortSignal): Promise<ArrayBuffer | null> {
  const tile = parseTileUrl(url);
  if (!tile) {
    throw new Error(`Not an offline tile: ${url}`);
  }
  return (await archive(tile.file).getZxy(tile.z, tile.x, tile.y, signal))?.data ?? null;
}
