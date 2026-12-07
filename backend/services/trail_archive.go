package services

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"bike-map/entities"
	"bike-map/interfaces"
	"bike-map/pmtiles"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
)

// trailTileSource is the part of the generator the archive reads.
type trailTileSource interface {
	AllTiles(ctx context.Context) ([]entities.TileCoordinates, error)
	GetTile(ctx context.Context, c entities.TileCoordinates) ([]byte, error)
	GetMinZoom() int
	GetMaxZoom() int
}

// TrailArchive is every trail tile of the world in one PMTiles file, for
// offline use (~10 MB). It is rendered from the generator, the source of
// truth, and held in memory: derived data, rebuilt at startup like the
// generator's own database.
type TrailArchive struct {
	tiles trailTileSource
	stale atomic.Bool
	build sync.Mutex // one build at a time

	mu      sync.RWMutex
	data    []byte
	etag    string
	builtAt time.Time
}

func NewTrailArchive(tiles trailTileSource) *TrailArchive {
	a := &TrailArchive{tiles: tiles}
	a.stale.Store(true)
	return a
}

// Invalidate marks the archive for rebuild at the next Snapshot.
func (a *TrailArchive) Invalidate() { a.stale.Store(true) }

// Snapshot rebuilds the archive if a trail changed since the last build.
// A change during the build is caught by the next Snapshot.
func (a *TrailArchive) Snapshot(ctx context.Context) error {
	a.build.Lock()
	defer a.build.Unlock()
	if !a.stale.Swap(false) {
		return nil
	}

	ctx, span := tracer.Start(ctx, "trail_archive.build")
	defer span.End()
	start := time.Now()
	data, n, err := a.render(ctx)
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		a.stale.Store(true)
		return err
	}
	span.SetAttributes(attribute.Int("trail_archive.tiles", n), attribute.Int("trail_archive.bytes", len(data)))
	sum := sha256.Sum256(data)

	a.mu.Lock()
	a.data, a.etag, a.builtAt = data, `"`+hex.EncodeToString(sum[:8])+`"`, time.Now()
	a.mu.Unlock()
	log.Printf("Trail archive: %d tiles, %.1f MB in %s", n, float64(len(data))/(1<<20), time.Since(start).Round(time.Millisecond))
	return nil
}

func (a *TrailArchive) render(ctx context.Context) ([]byte, int, error) {
	coords, err := a.tiles.AllTiles(ctx)
	if err != nil {
		return nil, 0, fmt.Errorf("list trail tiles: %w", err)
	}
	tiles := make(map[uint64][]byte, len(coords))
	for _, c := range coords {
		data, err := a.tiles.GetTile(ctx, c)
		if err != nil {
			return nil, 0, fmt.Errorf("render tile %d/%d/%d: %w", c.Z, c.X, c.Y, err)
		}
		tiles[pmtiles.TileID(uint8(c.Z), uint32(c.X), uint32(c.Y))] = data
	}
	data, err := pmtiles.Build(tiles, uint8(a.tiles.GetMinZoom()), uint8(a.tiles.GetMaxZoom()))
	return data, len(coords), err
}

// Current returns the last archive built; ok is false before the first.
func (a *TrailArchive) Current() (data []byte, etag string, built time.Time, ok bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.data, a.etag, a.builtAt, a.data != nil
}

var _ interfaces.TrailArchive = (*TrailArchive)(nil)
