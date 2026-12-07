package services

import (
	"context"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
)

// Business metrics, prefixed bikemap. Attributes stay few-valued (no ids,
// no tile coordinates): each combination is a series.
var (
	meter = otel.Meter("bike-map/services")

	tileRequests, _ = meter.Int64Counter("bikemap.tiles.requests",
		metric.WithUnit("{request}"), metric.WithDescription("Tiles served, by cache (hit, miss) and zoom."))
	tileRenderDuration, _ = meter.Float64Histogram("bikemap.tiles.render.duration",
		metric.WithUnit("s"), metric.WithDescription("Time to render a tile, by zoom."),
		metric.WithExplicitBucketBoundaries(0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1))
	tileSize, _ = meter.Int64Histogram("bikemap.tiles.size",
		metric.WithUnit("By"), metric.WithDescription("Size of the non-empty tiles rendered, by zoom."),
		metric.WithExplicitBucketBoundaries(1<<10, 4<<10, 16<<10, 64<<10, 256<<10, 1<<20))
	tilesInvalidated, _ = meter.Int64Counter("bikemap.tiles.invalidated",
		metric.WithUnit("{tile}"), metric.WithDescription("Tiles invalidated by trail changes."))
	tilesCached, _ = meter.Int64ObservableGauge("bikemap.tiles.cached",
		metric.WithUnit("{tile}"), metric.WithDescription("Tiles in the memory cache."))
)

// RegisterGauges observes the gauges read from the app's state at each
// collection.
func RegisterGauges(app core.App, cache *MVTMemoryStorage) (metric.Registration, error) {
	return meter.RegisterCallback(func(_ context.Context, o metric.Observer) error {
		o.ObserveInt64(tilesCached, int64(cache.Len()))
		return nil
	}, tilesCached)
}
