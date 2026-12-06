import { addProtocol, type LayerSpecification, type StyleSpecification } from 'maplibre-gl';
import { layers, namedFlavor } from '@protomaps/basemaps';
import mlcontour from 'maplibre-contour';
import { ASSETS } from './assets';
import type { StoredArea } from './store';
import { readTile, tileUrl } from './tiles';

/*
 * The offline base map's style, built here from the stored archives: the
 * Protomaps layers over the base map archive, and hillshade and contour
 * lines from the terrain archive. Contours are worth it: an offline map is
 * for the ride, and shading alone does not say how steep the next climb is.
 */


const OSM_MAX_ZOOM = 15; // Protomaps
const DEM_MAX_ZOOM = 12; // Mapterhorn
/** Contours are traced, so they go past the terrain's own zooms. */
const CONTOUR_MAX_ZOOM = 15;

const SOURCE_OSM = 'protomaps';
const SOURCE_DEM = 'offline-dem';
const SOURCE_CONTOURS = 'offline-contours';

/** Relief goes under the water and roads, over the ground cover. */
const RELIEF_ANCHOR = 'water';

/** [minor, major] contour spacing in metres by zoom; majors are labelled. */
const CONTOUR_THRESHOLDS: Record<number, [number, number]> = {
  10: [500, 1000],
  11: [200, 1000],
  12: [100, 500],
  13: [100, 500],
  14: [50, 250],
  15: [20, 100],
};

const ATTRIBUTION =
  '<a href="https://protomaps.com">Protomaps</a> © <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a>, ' +
  '© <a href="https://mapterhorn.com">Mapterhorn</a>';

type DemSource = InstanceType<typeof mlcontour.DemSource>;
const demSources = new Map<string, DemSource>();

/**
 * The contour generator of a terrain archive, made once per file: each
 * registers protocols with MapLibre. It traces on the page's thread
 * (`worker: false`) because it must read tiles through readTile, which its
 * worker cannot reach.
 */
function demSource(file: string): DemSource {
  let source = demSources.get(file);
  if (source) {
    return source;
  }
  source = new mlcontour.DemSource({
    id: file,
    url: tileUrl(file),
    encoding: 'terrarium',
    maxzoom: DEM_MAX_ZOOM,
    // Past the edge of the stored area there is no terrain: trace with the
    // neighbours that exist rather than fail the edge tiles.
    sparse: true,
    worker: false,
  });
  // DemSource takes no tile reader; its manager does. Not public API: check
  // it still exists at every maplibre-contour update (offline-area.e2e.ts
  // fails if contours stop drawing).
  (source.manager as unknown as { getTile: unknown }).getTile = async (url: string, abort: AbortController) => {
    const data = await readTile(url, abort.signal);
    if (!data) {
      throw Object.assign(new Error(`No terrain tile at ${url}`), { status: 404 });
    }
    return { data: new Blob([data]) };
  };
  source.setupMaplibre({ addProtocol });
  demSources.set(file, source);
  return source;
}

export function buildOfflineStyle(area: StoredArea): StyleSpecification {
  const dem = demSource(area.dem);
  const bounds = area.bbox.split(',').map(Number) as [number, number, number, number];

  return {
    version: 8,
    glyphs: `${ASSETS}/fonts/{fontstack}/{range}.pbf`,
    sprite: `${ASSETS}/sprites/v4/light`,
    sources: {
      [SOURCE_OSM]: {
        type: 'vector',
        tiles: [tileUrl(area.osm)],
        maxzoom: OSM_MAX_ZOOM,
        bounds,
        attribution: ATTRIBUTION,
      },
      [SOURCE_DEM]: {
        type: 'raster-dem',
        // Shared with the contours: each terrain tile is read and decoded once.
        tiles: [dem.sharedDemProtocolUrl],
        tileSize: 512,
        maxzoom: DEM_MAX_ZOOM,
        bounds,
        encoding: 'terrarium',
      },
      [SOURCE_CONTOURS]: {
        type: 'vector',
        tiles: [
          dem.contourProtocolUrl({
            thresholds: CONTOUR_THRESHOLDS,
            elevationKey: 'ele',
            levelKey: 'level',
            contourLayer: 'contours',
            // 512 px terrain tiles: a contour tile is traced from a quarter of
            // its parent.
            overzoom: 1,
          }),
        ],
        maxzoom: CONTOUR_MAX_ZOOM,
        bounds,
      },
    },
    layers: withRelief(layers(SOURCE_OSM, namedFlavor('light'), { lang: 'en' })),
  };
}

function withRelief(base: LayerSpecification[]): LayerSpecification[] {
  const anchor = base.findIndex((layer) => layer.id === RELIEF_ANCHOR);
  const at = anchor === -1 ? base.length : anchor;
  return [...base.slice(0, at), ...reliefLayers(), ...base.slice(at)];
}

function reliefLayers(): LayerSpecification[] {
  return [
    {
      id: 'offline-hillshade',
      type: 'hillshade',
      source: SOURCE_DEM,
      paint: {
        'hillshade-exaggeration': 0.4,
        'hillshade-shadow-color': '#4a4238',
      },
    },
    {
      id: 'offline-contours-line',
      type: 'line',
      source: SOURCE_CONTOURS,
      'source-layer': 'contours',
      paint: {
        'line-color': 'rgba(90, 78, 60, 0.5)',
        'line-width': ['match', ['get', 'level'], 1, 1, 0.6],
      },
    },
    {
      id: 'offline-contours-label',
      type: 'symbol',
      source: SOURCE_CONTOURS,
      'source-layer': 'contours',
      filter: ['>', ['get', 'level'], 0],
      layout: {
        'symbol-placement': 'line',
        'text-field': ['concat', ['number-format', ['get', 'ele'], {}], ' m'],
        'text-font': ['Noto Sans Regular'],
        'text-size': 10,
      },
      paint: {
        'text-color': 'rgba(90, 78, 60, 0.9)',
        'text-halo-color': 'rgba(255, 255, 255, 0.8)',
        'text-halo-width': 1,
      },
    },
  ];
}
