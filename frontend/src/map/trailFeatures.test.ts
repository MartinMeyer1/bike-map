// Turning vector tile features into the trail objects the sidebar and detail
// views use. The tile side of this contract is checked in the backend
// integration tests (TestTilePropertiesMatchTheFrontendContract).
import { describe, expect, it } from "vitest";
import type { Map as MapLibreMap } from "maplibre-gl";
import type { MVTTrailProperties } from "../types";
import { convertMVTPropertiesToTrail, queryVisibleTrails } from "./trailFeatures";

const props: MVTTrailProperties = {
  id: "t1",
  name: "Crêt de la Neuve",
  level: "S2",
  tags: "flow, roots ,jumps",
  owner_id: "u1",
  created_at: "2026-01-01",
  updated_at: "2026-01-02",
  gpx_file: "t1.gpx",
  start_lat: 46.5,
  start_lng: 6.6,
  end_lat: 46.4,
  end_lng: 6.7,
  bbox_north: 46.5,
  bbox_south: 46.4,
  bbox_east: 6.7,
  bbox_west: 6.6,
  distance_m: 4200,
  elevation_gain_meters: 50,
  elevation_loss_meters: 600,
  min_elevation_meters: 900,
  max_elevation_meters: 1450,
  elevation_start_meters: 1450,
  elevation_end_meters: 900,
  rating_average: 4.5,
  rating_count: 2,
  comment_count: 1,
  ridden: true,
};

describe("convertMVTPropertiesToTrail", () => {
  it("maps tile properties onto the app's trail shape", () => {
    const trail = convertMVTPropertiesToTrail(props);

    expect(trail.tags).toEqual(["flow", "roots", "jumps"]);
    expect(trail.owner).toBe("u1");
    expect(trail.startPoint).toEqual({ lat: 46.5, lng: 6.6 });
    expect(trail.bounds).toEqual({ north: 46.5, south: 46.4, east: 6.7, west: 6.6 });
    expect(trail.elevation.loss).toBe(600);
  });

  it("gives an empty tag list when the tile has none", () => {
    expect(convertMVTPropertiesToTrail({ ...props, tags: undefined }).tags).toEqual([]);
  });
});

describe("queryVisibleTrails", () => {
  const mapRendering = (features: Array<{ properties: Partial<MVTTrailProperties> | null }>) =>
    ({
      getLayer: () => ({}),
      queryRenderedFeatures: () => features,
    }) as unknown as MapLibreMap;

  it("lists a trail split across tile seams once", () => {
    const map = mapRendering([
      { properties: props },
      { properties: { ...props, id: "t2" } },
      { properties: props },
      { properties: null },
    ]);

    expect(queryVisibleTrails(map).map((t) => t.id)).toEqual(["t1", "t2"]);
  });

  it("is empty before the trails layer exists", () => {
    const map = { getLayer: () => undefined } as unknown as MapLibreMap;
    expect(queryVisibleTrails(map)).toEqual([]);
  });
});
