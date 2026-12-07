package services

import (
	"context"
	"testing"

	"bike-map/entities"
	"bike-map/telemetry/telemetrytest"

	"go.opentelemetry.io/otel/attribute"
)

// TestTileRequestsCountCacheHitsAndMisses guarantees each tile served is
// counted once, as a hit when the cache had it (a tile never invalidated is
// known to be empty) and as a miss when it had to be rendered, by zoom.
func TestTileRequestsCountCacheHitsAndMisses(t *testing.T) {
	gen := newFakeGenerator()
	gen.put("a", tileA)
	_, cache := newTestOrchestration(t, gen)
	cache.InvalidateTiles([]entities.TileCoordinates{tileA})
	m := telemetrytest.NewMetrics(t)

	served(t, cache, tileA)                                      // rendered
	served(t, cache, tileA)                                      // cached
	served(t, cache, entities.TileCoordinates{Z: 9, X: 1, Y: 1}) // never had a trail

	const name = "bikemap.tiles.requests"
	for _, c := range []struct {
		cache string
		zoom  int
		want  float64
	}{{"miss", 12, 1}, {"hit", 12, 1}, {"hit", 9, 1}} {
		if got := m.Delta(t, name, attribute.String("cache", c.cache), attribute.Int("zoom", c.zoom)); got != c.want {
			t.Errorf("%s at z%d: %v, want %v", c.cache, c.zoom, got, c.want)
		}
	}
}

// TestTileRendersAreMeasured guarantees every render of the generator is
// timed, and the size of non-empty tiles recorded, by zoom.
func TestTileRendersAreMeasured(t *testing.T) {
	g := tileDB(t)
	if err := g.UpdateTrail(context.Background(), trailOn(t, "lausanne", lausanneTrack)); err != nil {
		t.Fatal(err)
	}
	m := telemetrytest.NewMetrics(t)

	if _, err := g.GetTile(context.Background(), tileOf(lausanneTrack[0], 12)); err != nil {
		t.Fatal(err)
	}
	if _, err := g.GetTile(context.Background(), entities.TileCoordinates{Z: 12, X: 0, Y: 0}); err != nil {
		t.Fatal(err)
	}

	z12 := attribute.Int("zoom", 12)
	if got := m.Delta(t, "bikemap.tiles.render.duration", z12); got != 2 {
		t.Errorf("%v renders timed, want 2", got)
	}
	if got := m.Delta(t, "bikemap.tiles.size", z12); got != 1 {
		t.Errorf("%v sizes recorded, want 1 (the empty tile has none)", got)
	}
}

// TestInvalidatedTilesAreCountedAndCachedTilesGauged guarantees the tiles
// a trail change invalidates are counted, and the gauge of cached tiles
// follows the cache.
func TestInvalidatedTilesAreCountedAndCachedTilesGauged(t *testing.T) {
	cache := NewMVTService()
	reg, err := RegisterGauges(newAccessTestApp(t), cache, "")
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Unregister()
	m := telemetrytest.NewMetrics(t)

	cache.InvalidateTiles([]entities.TileCoordinates{tileA, tileB})
	cache.StoreTile(tileC, []byte("c"))

	if got := m.Delta(t, "bikemap.tiles.invalidated"); got != 2 {
		t.Errorf("%v invalidated, want 2", got)
	}
	if got, _ := m.Gauge(t, "bikemap.tiles.cached"); got != 3 {
		t.Errorf("%v tiles cached, want 3", got)
	}
}
