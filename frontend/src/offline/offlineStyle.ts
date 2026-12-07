import type { LayerSpecification, StyleSpecification } from 'maplibre-gl';
import { layers, namedFlavor } from '@protomaps/basemaps';
import { tileUrl } from './archive';
import { ASSETS } from './assets';
import { contourTileUrl } from './contours';
import type { StoredArea } from './store';

/*
 * The offline base map's style, built here from the stored archives: the
 * Protomaps layers over the base map archive, and hillshade and contour
 * lines (traced by contours.worker.ts) from the terrain archive. Contours
 * are worth it: an offline map is for the ride, and shading alone does not
 * say how steep the next climb is.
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

const ATTRIBUTION =
  '<a href="https://protomaps.com">Protomaps</a> © <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a>, ' +
  '© <a href="https://mapterhorn.com">Mapterhorn</a>';

export function buildOfflineStyle(area: StoredArea): StyleSpecification {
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
        tiles: [tileUrl(area.dem)],
        tileSize: 512,
        maxzoom: DEM_MAX_ZOOM,
        bounds,
        encoding: 'terrarium',
      },
      [SOURCE_CONTOURS]: {
        type: 'vector',
        tiles: [contourTileUrl(area.dem)],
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
