package services

import (
	"context"
	"errors"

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

	trailUploads, _ = meter.Int64Counter("bikemap.trails.uploads",
		metric.WithUnit("{upload}"), metric.WithDescription("Trail uploads, by result (success, invalid_gpx, refused, error)."))
	trailUpdates, _ = meter.Int64Counter("bikemap.trails.updates",
		metric.WithUnit("{update}"), metric.WithDescription("Trails edited through the API."))
	trailDeletes, _ = meter.Int64Counter("bikemap.trails.deletes",
		metric.WithUnit("{delete}"), metric.WithDescription("Trails deleted through the API."))
	trailsTotal, _ = meter.Int64ObservableGauge("bikemap.trails.total",
		metric.WithUnit("{trail}"), metric.WithDescription("Trails stored."))
	ratingsCreated, _ = meter.Int64Counter("bikemap.ratings.created",
		metric.WithUnit("{rating}"), metric.WithDescription("Ratings given."))
	commentsCreated, _ = meter.Int64Counter("bikemap.comments.created",
		metric.WithUnit("{comment}"), metric.WithDescription("Comments written."))
	gpxDownloads, _ = meter.Int64Counter("bikemap.gpx.downloads",
		metric.WithUnit("{download}"), metric.WithDescription("Trail GPX files served (the elevation profile fetches one per trail opened)."))
	usersTotal, _ = meter.Int64ObservableGauge("bikemap.users.total",
		metric.WithUnit("{user}"), metric.WithDescription("Registered users."))
	userSignups, _ = meter.Int64Counter("bikemap.users.signups",
		metric.WithUnit("{user}"), metric.WithDescription("Users created by signing in for the first time."))
	authLogins, _ = meter.Int64Counter("bikemap.auth.logins",
		metric.WithUnit("{login}"), metric.WithDescription("Sign-ins, by provider."))

	demRequestDuration, _ = meter.Float64Histogram("bikemap.dem.request.duration",
		metric.WithUnit("s"), metric.WithDescription("Time to look up the elevations of one GPX in the elevation model, by result."),
		metric.WithExplicitBucketBoundaries(0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30))
	demTrailsProcessed, _ = meter.Int64Counter("bikemap.dem.trails_processed",
		metric.WithUnit("{trail}"), metric.WithDescription("GPX files stored with the elevations of the model."))
)

// RegisterGauges observes the gauges read from the app's state at each
// collection.
func RegisterGauges(app core.App, cache *MVTMemoryStorage) (metric.Registration, error) {
	return meter.RegisterCallback(func(_ context.Context, o metric.Observer) error {
		o.ObserveInt64(tilesCached, int64(cache.Len()))
		var errs []error
		for gauge, collection := range map[metric.Int64Observable]string{trailsTotal: "trails", usersTotal: "users"} {
			n, err := app.CountRecords(collection)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			o.ObserveInt64(gauge, n)
		}
		return errors.Join(errs...)
	}, tilesCached, trailsTotal, usersTotal)
}
