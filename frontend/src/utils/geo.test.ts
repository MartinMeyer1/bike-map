// Geodesy helpers: distances for elevation profiles and drawn routes, and the
// GPS accuracy circle drawn around the user's position.
import { describe, expect, it } from "vitest";
import { circlePolygon, haversineDistance } from "./geo";

describe("haversineDistance", () => {
  it("measures one degree of latitude as ~111 km", () => {
    expect(haversineDistance(46, 7, 47, 7)).toBeCloseTo(111_195, -1);
  });

  it("is zero for the same point", () => {
    expect(haversineDistance(46.5, 6.6, 46.5, 6.6)).toBe(0);
  });
});

describe("circlePolygon", () => {
  it("is a closed ring whose points all sit at the radius", () => {
    const ring = circlePolygon(46.5, 6.6, 250, 32);

    expect(ring).toHaveLength(33);
    expect(ring[0][0]).toBeCloseTo(ring[32][0], 10);
    expect(ring[0][1]).toBeCloseTo(ring[32][1], 10);
    for (const [lng, lat] of ring) {
      expect(haversineDistance(46.5, 6.6, lat, lng)).toBeCloseTo(250, 3);
    }
  });
});
