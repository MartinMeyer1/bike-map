/// <reference lib="webworker" />

/*
 * Streams an HTTP response into an OPFS file. A worker, because Safari only
 * writes OPFS files through a sync access handle, which exists in workers
 * only; it also keeps a 300 MB download off the UI thread.
 */

export interface DownloadRequest {
  url: string;
  name: string;
  headers: Record<string, string>;
}

export type DownloadMessage =
  | { type: 'progress'; received: number; total: number }
  | { type: 'done'; status: number; etag: string | null; bytes: number; message: string }
  | { type: 'error'; message: string };

const worker = self as unknown as DedicatedWorkerGlobalScope;
const post = (message: DownloadMessage) => worker.postMessage(message);

worker.onmessage = async ({ data }: MessageEvent<DownloadRequest>) => {
  try {
    const response = await fetch(data.url, { headers: data.headers, cache: 'no-store' });
    if (response.status !== 200 || !response.body) {
      // The backend's refusals carry a message for the rider.
      const body = await response.json().catch(() => null);
      post({ type: 'done', status: response.status, etag: null, bytes: 0, message: body?.message ?? '' });
      return;
    }

    const total = Number(response.headers.get('Content-Length')) || 0;
    const dir = await navigator.storage.getDirectory();
    const file = await dir.getFileHandle(data.name, { create: true });
    const handle = await file.createSyncAccessHandle();
    let received = 0;
    try {
      const reader = response.body.getReader();
      for (;;) {
        const { done, value } = await reader.read();
        if (done) {
          break;
        }
        handle.write(value, { at: received });
        received += value.byteLength;
        post({ type: 'progress', received, total });
      }
      // The server cuts an extract that fails midway short of its length;
      // the file is left for removeUnreferenced.
      if (total && received !== total) {
        throw new Error('The download was interrupted');
      }
      handle.flush();
    } finally {
      handle.close();
    }
    post({ type: 'done', status: 200, etag: response.headers.get('ETag'), bytes: received, message: '' });
  } catch (error) {
    post({ type: 'error', message: error instanceof Error ? error.message : String(error) });
  }
};
