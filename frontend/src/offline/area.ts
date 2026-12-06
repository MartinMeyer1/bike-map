import { API_BASE_URL } from '../utils/apiBaseUrl';
import { removeAssets, storeAssets } from './assets';
import { download, refusal, type Progress } from './download';
import { newName, removeUnreferenced } from './files';
import { setOffline } from './store';

/** What is being downloaded, for the progress bar. */
export type AreaPart = 'osm' | 'dem';

/**
 * Downloads the fonts and sprites, then the base map and the terrain of
 * `bbox` (extracted by the server, docs/offline-maps.md) and makes them the
 * stored area, replacing any other.
 * One after the other: the server allows one extract per rider at a time.
 */
export async function downloadArea(
  bbox: string,
  token: string,
  onProgress: (part: AreaPart, ...progress: Parameters<Progress>) => void,
  signal: AbortSignal,
): Promise<void> {
  const files = { osm: newName('osm'), dem: newName('dem') };
  let bytes = 0;
  try {
    await storeAssets();
    for (const part of ['osm', 'dem'] as const) {
      onProgress(part, 0, 0);
      const result = await download(
        `${API_BASE_URL}/api/offline/${part}.pmtiles?bbox=${bbox}`,
        files[part],
        {
          headers: { Authorization: token },
          onProgress: (received, total) => onProgress(part, received, total),
          signal,
        },
      );
      if (result.status !== 200) {
        throw refusal(result, 'the area could not be downloaded');
      }
      bytes += result.bytes;
    }
    setOffline({ area: { bbox, ...files, bytes } });
  } finally {
    await removeUnreferenced(['osm', 'dem']);
  }
}

/** Forgets the stored area and deletes its files. */
export async function removeArea(): Promise<void> {
  setOffline({ area: null, mode: false });
  await removeUnreferenced(['osm', 'dem']);
  await removeAssets();
}
