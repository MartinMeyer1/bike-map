import { API_BASE_URL } from '../utils/apiBaseUrl';
import { download, refusal, type Progress } from './download';
import { newName, removeUnreferenced } from './files';
import { getOffline, setOffline } from './store';

let running: Promise<boolean> | null = null;

/**
 * Brings the stored trails up to date: every trail of the world, one file
 * (docs/offline-maps.md). Free when nothing changed: the server answers 304
 * to the stored ETag. Resolves whether a new file was stored. Calls made
 * while one runs share it.
 */
export function syncTrails(onProgress?: Progress): Promise<boolean> {
  running ??= fetchTrails(onProgress).finally(() => {
    running = null;
  });
  return running;
}

async function fetchTrails(onProgress?: Progress): Promise<boolean> {
  const stored = getOffline().trails;
  const file = newName('trails');
  try {
    const result = await download(`${API_BASE_URL}/api/offline/trails.pmtiles`, file, {
      headers: stored ? { 'If-None-Match': stored.etag } : {},
      onProgress,
    });
    if (result.status === 304) {
      return false;
    }
    if (result.status !== 200) {
      throw refusal(
        result,
        result.status === 503 ? 'the trails are being prepared, try again in a minute' : 'the trails could not be downloaded',
      );
    }
    setOffline({ trails: { file, etag: result.etag ?? '', bytes: result.bytes } });
    return true;
  } finally {
    await removeUnreferenced(['trails']);
  }
}

export async function removeTrails(): Promise<void> {
  setOffline({ trails: null });
  await removeUnreferenced(['trails']);
}
