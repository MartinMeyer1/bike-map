// Unit tests for the in-memory tile cache (MVTMemoryStorage): tile status
// transitions, zoom bounds and thread safety.
package services

import (
	"context"
	"sync"
	"testing"

	"bike-map/entities"
	"bike-map/interfaces"
)

// A tile goes through NotFound -> Empty/Valid -> Invalidated -> NotFound (after
// a clear), and an invalidated tile keeps serving its stale data when no
// generator is available.
func TestCacheTileLifecycle(t *testing.T) {
	cache := NewMVTService()
	c := entities.TileCoordinates{Z: 10, X: 532, Y: 362}

	expectStatus := func(want interfaces.TileStatus) {
		t.Helper()
		if _, got, _ := cache.GetTileWithStatus(c); got != want {
			t.Fatalf("status = %v, want %v", got, want)
		}
	}

	expectStatus(interfaces.TileNotFound)

	_ = cache.StoreTile(c, nil)
	expectStatus(interfaces.TileEmpty)

	_ = cache.StoreTile(c, []byte("tile"))
	expectStatus(interfaces.TileValid)

	_ = cache.InvalidateTiles([]entities.TileCoordinates{c})
	expectStatus(interfaces.TileInvalidated)

	// Without a requester, an invalidated tile falls back to its stale data
	// rather than serving nothing.
	data, err := cache.GetTile(context.Background(), c)
	if err != nil || string(data) != "tile" {
		t.Fatalf("GetTile = %q, %v; want stale data", data, err)
	}

	_ = cache.ClearAllTiles()
	expectStatus(interfaces.TileNotFound)
}

// Zoom levels outside the served range (6-18) are an error, not an empty tile.
func TestCacheRejectsZoomOutsideRange(t *testing.T) {
	cache := NewMVTService()
	for _, z := range []int{cache.GetMinZoom() - 1, cache.GetMaxZoom() + 1} {
		if _, err := cache.GetTile(context.Background(), entities.TileCoordinates{Z: z}); err == nil {
			t.Errorf("GetTile at zoom %d: want error", z)
		}
	}
}

// Run with -race: tiles are read by HTTP handlers while the hooks invalidate
// them and the worker stores them.
func TestCacheConcurrentAccess(t *testing.T) {
	cache := NewMVTService()
	c := entities.TileCoordinates{Z: 12, X: 2130, Y: 1450}
	_ = cache.StoreTile(c, []byte("tile"))

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(3)
		go func() { defer wg.Done(); _, _, _ = cache.GetTileWithStatus(c) }()
		go func() { defer wg.Done(); _ = cache.InvalidateTiles([]entities.TileCoordinates{c}) }()
		go func() { defer wg.Done(); _ = cache.StoreTile(c, []byte("tile")) }()
	}
	wg.Wait()
}
