import type { StyleSpecification } from "maplibre-gl";
import { BaseMapDef, BaseMapId } from "./basemaps";
import { buildOfflineStyle } from "../offline/offlineStyle";
import { getOffline } from "../offline/store";

/**
 * Turns a base map into a style MapLibre can be handed.
 *
 * A raster base map is synthesised here from two lines of configuration. A
 * vector one is the provider's own style document, fetched and used as it is
 * served. The offline one is built from the stored archives.
 */

/**
 * Styles are ~100KB of JSON and never change within a session, so switching
 * back and forth refetches nothing.
 */
const cache = new Map<BaseMapId, StyleSpecification>();

export async function loadBaseStyle(
  def: BaseMapDef,
): Promise<StyleSpecification> {
  // Not cached: it follows whichever area is stored.
  if (def.source.kind === "offline") {
    const area = getOffline().area;
    if (!area) {
      throw new Error("No offline area is stored.");
    }
    return buildOfflineStyle(area);
  }

  const cached = cache.get(def.id);

  if (cached) {
    return clone(cached);
  }

  const style =
    def.source.kind === "raster"
      ? rasterStyle(def)
      : await fetchStyle(def.source.styleUrl);

  cache.set(def.id, style);

  return clone(style);
}

/**
 * MapLibre takes ownership of the style object it is given and edits it in
 * place, so the cache hands out copies rather than the thing it is holding.
 */
function clone(style: StyleSpecification): StyleSpecification {
  return structuredClone(style);
}

function rasterStyle(def: BaseMapDef): StyleSpecification {
  if (def.source.kind !== "raster") {
    throw new Error(`${def.id} is not a raster base map`);
  }

  const { tiles, attribution } = def.source;

  return {
    version: 8,
    sources: {
      [`basemap-${def.id}`]: {
        type: "raster",
        tiles,
        tileSize: 256,
        maxzoom: def.maxzoom,
        attribution,
      },
    },
    layers: [
      {
        id: `basemap-${def.id}-layer`,
        type: "raster",
        source: `basemap-${def.id}`,
      },
    ],
  };
}

async function fetchStyle(url: string): Promise<StyleSpecification> {
  const response = await fetch(url);

  if (!response.ok) {
    throw new Error(`Base map style ${url} returned ${response.status}`);
  }

  return (await response.json()) as StyleSpecification;
}
