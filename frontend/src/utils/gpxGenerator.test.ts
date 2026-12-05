// @vitest-environment jsdom
// The route drawer writes GPX with generateGPX and reads it back with
// parseGPXDetailed when a drawn trail is edited; the backend parses the same
// file to place the trail on the map.
import { describe, expect, it } from "vitest";
import { generateGPX, parseGPXDetailed } from "./gpxGenerator";

describe("GPX round trip", () => {
  const route = [
    { lat: 46.5, lng: 6.6, ele: 500 },
    { lat: 46.501, lng: 6.601, ele: 512.5 },
    { lat: 46.502, lng: 6.602 },
  ];
  const waypoints = [route[0], route[2]];

  it("reads back the route and waypoints it wrote", () => {
    const parsed = parseGPXDetailed(generateGPX(route, "Test", waypoints));

    expect(parsed.route).toEqual(route);
    expect(parsed.waypoints).toEqual(waypoints);
  });

  it("writes a track the backend parser accepts (trk > trkseg > trkpt)", () => {
    const doc = new DOMParser().parseFromString(generateGPX(route), "text/xml");

    expect(doc.querySelector("parsererror")).toBeNull();
    expect(doc.querySelectorAll("trk > trkseg > trkpt")).toHaveLength(3);
  });

  it("returns nothing for empty or malformed input", () => {
    expect(parseGPXDetailed("")).toEqual({ waypoints: [], route: [] });
    expect(parseGPXDetailed("<gpx><trk>")).toEqual({ waypoints: [], route: [] });
  });
});
