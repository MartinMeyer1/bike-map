// What the download worker stores: only a whole archive.
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { DownloadMessage, DownloadRequest } from './download.worker';

afterEach(() => {
  vi.unstubAllGlobals();
  vi.resetModules();
});

/** Runs the worker on a response and returns its last message. */
async function run(response: Response): Promise<DownloadMessage> {
  const messages: DownloadMessage[] = [];
  const scope: { onmessage?: (event: { data: DownloadRequest }) => Promise<void> } = {
    postMessage: (message: DownloadMessage) => messages.push(message),
  } as never;
  vi.stubGlobal('self', scope);
  vi.stubGlobal('fetch', async () => response);
  vi.stubGlobal('navigator', {
    storage: {
      getDirectory: async () => ({
        getFileHandle: async () => ({
          createSyncAccessHandle: async () => ({ write: () => {}, flush: () => {}, close: () => {} }),
        }),
      }),
    },
  });

  await import('./download.worker');
  await scope.onmessage!({ data: { url: 'https://example.test/osm.pmtiles', name: 'osm-a.pmtiles', headers: {} } });
  return messages[messages.length - 1];
}

describe('download worker', () => {
  // Guarantees an archive cut short of its Content-Length (the server ends an
  // extract that failed midway that way) is a failed download, not a stored
  // area: the directories come first, so a truncated archive would open and
  // silently lack tiles.
  it('fails when the body ends before its Content-Length', async () => {
    const last = await run(
      new Response(new Uint8Array(4), { status: 200, headers: { 'Content-Length': '10' } }),
    );
    expect(last.type).toBe('error');
  });

  // Guarantees a whole archive is stored.
  it('stores a body of its Content-Length', async () => {
    const last = await run(
      new Response(new Uint8Array(10), { status: 200, headers: { 'Content-Length': '10' } }),
    );
    expect(last).toMatchObject({ type: 'done', status: 200, bytes: 10 });
  });
});
