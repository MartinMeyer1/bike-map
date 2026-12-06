/*
 * What an area costs, for the picker: tile counts exactly as the server
 * counts them (backend/pmtiles, tileRange), bytes from average tile sizes.
 */

/**
 * The server's limits per extract (backend/services/offline.go; kept equal
 * by TestExtractLimitsMatchTheAreaPicker).
 */
const MAX_TILES = 50_000;
const MAX_BYTES = 300 * 2 ** 20;

/** Average tile sizes of a Valais extract: 38 MB / 4585, 17 MB / 105. */
const OSM_TILE_BYTES = 8_300;
const DEM_TILE_BYTES = 162_000;

const OSM_MAX_ZOOM = 15;
const DEM_MAX_ZOOM = 12;

export interface Estimate {
  osmTiles: number;
  demTiles: number;
  bytes: number;
  squareKm: number;
  tooLarge: boolean;
}

/** `bbox` is minLon,minLat,maxLon,maxLat. */
export function estimate(bbox: string): Estimate {
  const [minLon, minLat, maxLon, maxLat] = bbox.split(',').map(Number);
  const tiles = (maxZoom: number) => {
    let count = 0;
    for (let z = 0; z <= maxZoom; z++) {
      const n = 2 ** z;
      const clamp = (v: number) => Math.min(Math.max(Math.floor(v), 0), n - 1);
      const x = (lon: number) => clamp(((lon + 180) / 360) * n);
      const y = (lat: number) => {
        const r = (lat * Math.PI) / 180;
        return clamp(((1 - Math.log(Math.tan(r) + 1 / Math.cos(r)) / Math.PI) / 2) * n);
      };
      count += (x(maxLon) - x(minLon) + 1) * (y(minLat) - y(maxLat) + 1);
    }
    return count;
  };
  const osmTiles = tiles(OSM_MAX_ZOOM);
  const demTiles = tiles(DEM_MAX_ZOOM);
  const osmBytes = osmTiles * OSM_TILE_BYTES;
  const demBytes = demTiles * DEM_TILE_BYTES;

  const km = 111.32;
  const midLat = ((minLat + maxLat) / 2) * (Math.PI / 180);
  const squareKm = (maxLon - minLon) * km * Math.cos(midLat) * (maxLat - minLat) * km;

  return {
    osmTiles,
    demTiles,
    bytes: osmBytes + demBytes,
    squareKm,
    tooLarge:
      osmTiles > MAX_TILES || demTiles > MAX_TILES || osmBytes > MAX_BYTES || demBytes > MAX_BYTES,
  };
}

export function formatBytes(bytes: number): string {
  if (bytes < 2 ** 20) {
    return `${Math.max(1, Math.round(bytes / 2 ** 10))} KB`;
  }
  return bytes < 2 ** 30 ? `${Math.round(bytes / 2 ** 20)} MB` : `${(bytes / 2 ** 30).toFixed(1)} GB`;
}

export function formatArea(squareKm: number): string {
  return squareKm < 10 ? `${squareKm.toFixed(1)} km²` : `${Math.round(squareKm).toLocaleString('en')} km²`;
}
