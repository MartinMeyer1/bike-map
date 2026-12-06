import { useSyncExternalStore } from 'react';

/*
 * What is stored for offline use, kept in localStorage. The archives
 * themselves are files of the origin private file system (files.ts), each
 * named once and never rewritten: a new download is a new name, so a map
 * reading the old file never sees half of the new one.
 */

export interface StoredArea {
  /** minLon,minLat,maxLon,maxLat */
  bbox: string;
  /** Base map and terrain archives. */
  osm: string;
  dem: string;
  bytes: number;
}

export interface StoredTrails {
  file: string;
  etag: string;
  bytes: number;
}

export interface OfflineState {
  area: StoredArea | null;
  trails: StoredTrails | null;
}

const KEY = 'bikemap-offline';
const EMPTY: OfflineState = { area: null, trails: null };

let state = read();
const listeners = new Set<() => void>();

function read(): OfflineState {
  try {
    return { ...EMPTY, ...JSON.parse(localStorage.getItem(KEY) ?? '{}') };
  } catch {
    return EMPTY;
  }
}

export function getOffline(): OfflineState {
  return state;
}

/*
 * Other tabs share the files: saving merges into what is stored now, not
 * into this tab's copy, and their changes reach this tab's components.
 */
export function setOffline(patch: Partial<OfflineState>): void {
  state = { ...read(), ...patch };
  localStorage.setItem(KEY, JSON.stringify(state));
  listeners.forEach((listener) => listener());
}

window.addEventListener('storage', (event) => {
  if (event.key === KEY) {
    state = read();
    listeners.forEach((listener) => listener());
  }
});

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function useOffline(): OfflineState {
  return useSyncExternalStore(subscribe, getOffline);
}

/**
 * The files the stored state points to: every other one is a leftover. Read
 * from storage, not this tab's copy, which may not have heard of a file
 * another tab just stored.
 */
export function referencedFiles(): string[] {
  const { area, trails } = read();
  return [area?.osm, area?.dem, trails?.file].filter((f): f is string => !!f);
}
