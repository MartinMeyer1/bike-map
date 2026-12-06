import type { DownloadMessage, DownloadRequest } from './download.worker';

export interface Downloaded {
  status: number;
  etag: string | null;
  bytes: number;
  /** The server's reason when status is not 200. */
  message: string;
}

export type Progress = (received: number, total: number) => void;

/**
 * Downloads `url` into the OPFS file `name` (see download.worker.ts). Only a
 * 200 writes the file. Aborting stops the worker; the partial file is left
 * for removeUnreferenced.
 */
export function download(
  url: string,
  name: string,
  options: { headers?: Record<string, string>; onProgress?: Progress; signal?: AbortSignal } = {},
): Promise<Downloaded> {
  return new Promise((resolve, reject) => {
    const worker = new Worker(new URL('./download.worker.ts', import.meta.url), { type: 'module' });
    const finish = () => {
      worker.terminate();
      options.signal?.removeEventListener('abort', abort);
    };
    const abort = () => {
      finish();
      reject(new DOMException('Download cancelled', 'AbortError'));
    };
    if (options.signal?.aborted) {
      abort();
      return;
    }
    options.signal?.addEventListener('abort', abort);

    worker.onmessage = ({ data }: MessageEvent<DownloadMessage>) => {
      if (data.type === 'progress') {
        options.onProgress?.(data.received, data.total);
        return;
      }
      finish();
      if (data.type === 'error') {
        reject(new Error(data.message));
      } else {
        resolve(data);
      }
    };
    worker.onerror = (event) => {
      finish();
      reject(new Error(event.message || 'Download failed'));
    };
    worker.postMessage({ url, name, headers: options.headers ?? {} } satisfies DownloadRequest);
  });
}

/** A refusal or failure, worded for the rider. */
export class OfflineError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message);
  }
}

export function refusal(result: Downloaded, fallback: string): OfflineError {
  const text = result.message || fallback;
  return new OfflineError(result.status, text.charAt(0).toUpperCase() + text.slice(1) + '.');
}
