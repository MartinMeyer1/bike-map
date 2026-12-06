// The offline state when the app is open in several tabs: they share the
// stored files, so none may act on what another has replaced.
import { afterEach, describe, expect, it, vi } from 'vitest';

const KEY = 'bikemap-offline';

afterEach(() => {
  vi.unstubAllGlobals();
  vi.resetModules();
});

/** A localStorage shared by "tabs", and the storage listeners of this one. */
function stubBrowser(initial: object) {
  const items = new Map([[KEY, JSON.stringify(initial)]]);
  const listeners: ((event: { key: string | null }) => void)[] = [];
  vi.stubGlobal('localStorage', {
    getItem: (key: string) => items.get(key) ?? null,
    setItem: (key: string, value: string) => items.set(key, value),
  });
  vi.stubGlobal('window', {
    addEventListener: (type: string, listener: (event: { key: string | null }) => void) => {
      if (type === 'storage') {
        listeners.push(listener);
      }
    },
  });
  return {
    /** Another tab writes the state; the browser tells this one. */
    otherTabWrites(state: object) {
      items.set(KEY, JSON.stringify(state));
      return () => listeners.forEach((listener) => listener({ key: KEY }));
    },
    stored: () => JSON.parse(items.get(KEY)!),
  };
}

const trails = (file: string) => ({ file, etag: '"x"', bytes: 1 });
const area = { bbox: '7,46,7.1,46.1', osm: 'osm-new.pmtiles', dem: 'dem-new.pmtiles', bytes: 2 };

describe('offline store across tabs', () => {
  // Guarantees cleanup never deletes a file another tab just stored, even
  // before this tab has heard of it.
  it('counts the files another tab stored as referenced', async () => {
    const browser = stubBrowser({ trails: trails('trails-old.pmtiles') });
    const { referencedFiles } = await import('./store');

    browser.otherTabWrites({ area, trails: trails('trails-new.pmtiles') });

    expect(referencedFiles().sort()).toEqual(['dem-new.pmtiles', 'osm-new.pmtiles', 'trails-new.pmtiles']);
  });

  // Guarantees a tab saving its trails keeps the area another tab stored,
  // rather than writing back its own outdated copy of the state.
  it('keeps what another tab stored when saving', async () => {
    const browser = stubBrowser({ trails: trails('trails-old.pmtiles') });
    const { setOffline } = await import('./store');

    browser.otherTabWrites({ area, trails: trails('trails-old.pmtiles') });
    setOffline({ trails: trails('trails-new.pmtiles') });

    expect(browser.stored()).toEqual({ area, trails: trails('trails-new.pmtiles') });
  });

  // Guarantees the dialog and the map show what another tab stored.
  it('follows the state another tab writes', async () => {
    const browser = stubBrowser({ trails: null });
    const { getOffline } = await import('./store');

    browser.otherTabWrites({ area, trails: null })();

    expect(getOffline().area).toEqual(area);
  });
});
