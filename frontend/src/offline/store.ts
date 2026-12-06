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
  /** The map draws from the stored archives only. */
  mode: boolean;
}

const KEY = 'bikemap-offline';
const EMPTY: OfflineState = { area: null, trails: null, mode: false };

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

export function setOffline(patch: Partial<OfflineState>): void {
  state = { ...state, ...patch };
  localStorage.setItem(KEY, JSON.stringify(state));
  listeners.forEach((listener) => listener());
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function useOffline(): OfflineState {
  return useSyncExternalStore(subscribe, getOffline);
}

/** The files the state points to: every other one is a leftover. */
export function referencedFiles(): string[] {
  return [state.area?.osm, state.area?.dem, state.trails?.file].filter((f): f is string => !!f);
}
