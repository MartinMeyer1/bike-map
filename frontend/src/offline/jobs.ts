import { useSyncExternalStore } from 'react';
import { downloadArea, type AreaPart } from './area';
import { getOffline, setOffline } from './store';
import { syncTrails } from './trails';

/*
 * The downloads in progress, outside React: they outlive the dialog that
 * started them, and the area picker starts one with the dialog closed.
 */

export interface Transfer {
  label: string;
  received: number;
  total: number;
}

export interface Job {
  transfer: Transfer | null;
  error: string | null;
}

export interface Jobs {
  area: Job;
  trails: Job;
}

const IDLE: Job = { transfer: null, error: null };
let jobs: Jobs = { area: IDLE, trails: IDLE };
const listeners = new Set<() => void>();
let areaAbort: AbortController | null = null;

function set(name: keyof Jobs, job: Job): void {
  jobs = { ...jobs, [name]: job };
  listeners.forEach((listener) => listener());
}

export function useJobs(): Jobs {
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    () => jobs,
  );
}

function message(error: unknown): string | null {
  if (error instanceof DOMException && error.name === 'AbortError') {
    return null;
  }
  return error instanceof Error ? error.message : String(error);
}

/** Asks the browser not to evict the archives under storage pressure. */
function persist(): void {
  void navigator.storage?.persist?.();
}

const PART_LABELS: Record<AreaPart, string> = { osm: 'base map', dem: 'terrain' };

export async function updateTrails(): Promise<void> {
  if (jobs.trails.transfer) {
    return;
  }
  set('trails', { transfer: { label: 'trails', received: 0, total: 0 }, error: null });
  persist();
  try {
    await syncTrails((received, total) =>
      set('trails', { transfer: { label: 'trails', received, total }, error: null }),
    );
    set('trails', IDLE);
  } catch (error) {
    set('trails', { transfer: null, error: message(error) });
  }
}

export async function getArea(bbox: string, token: string): Promise<void> {
  if (jobs.area.transfer) {
    return;
  }
  areaAbort = new AbortController();
  set('area', { transfer: { label: PART_LABELS.osm, received: 0, total: 0 }, error: null });
  persist();
  try {
    await downloadArea(
      bbox,
      token,
      (part, received, total) =>
        set('area', { transfer: { label: PART_LABELS[part], received, total }, error: null }),
      areaAbort.signal,
    );
    set('area', IDLE);
  } catch (error) {
    set('area', { transfer: null, error: message(error) });
    return;
  } finally {
    areaAbort = null;
  }
  // An area without its trails is not much of a riding map.
  await updateTrails();
}

export function cancelArea(): void {
  areaAbort?.abort();
}

/**
 * At launch: with no network the map draws the stored area; with network,
 * the stored trails are brought up to date (free when nothing changed).
 */
export function atLaunch(): void {
  const { area, trails } = getOffline();
  if (!navigator.onLine) {
    if (area) {
      setOffline({ mode: true });
    }
    return;
  }
  if (trails) {
    void updateTrails();
  }
}
