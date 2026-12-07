package apiHandlers

import (
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
)

// Business metrics, prefixed bikemap. Attributes stay few-valued: each
// combination is a series.
var (
	meter = otel.Meter("bike-map/apiHandlers")

	shareViews, _ = meter.Int64Counter("bikemap.shares.views",
		metric.WithUnit("{view}"), metric.WithDescription("Shared trail links opened (social network previews included)."))

	extracts, _ = meter.Int64Counter("bikemap.offline.extracts",
		metric.WithUnit("{extract}"), metric.WithDescription("Offline extracts asked for, by source and result (success, refused, failed, cancelled)."))
	extractRefusals, _ = meter.Int64Counter("bikemap.offline.extract.refusals",
		metric.WithUnit("{extract}"), metric.WithDescription("Offline extracts refused, by reason."))
	extractDuration, _ = meter.Float64Histogram("bikemap.offline.extract.duration",
		metric.WithUnit("s"), metric.WithDescription("Time to stream an offline extract, by source."),
		metric.WithExplicitBucketBoundaries(1, 5, 15, 30, 60, 120, 300, 600))
	extractSize, _ = meter.Int64Histogram("bikemap.offline.extract.size",
		metric.WithUnit("By"), metric.WithDescription("Size of the offline extracts streamed, by source."),
		metric.WithExplicitBucketBoundaries(1<<20, 5<<20, 10<<20, 25<<20, 50<<20, 100<<20, 200<<20, 300<<20))
	trailArchiveDownloads, _ = meter.Int64Counter("bikemap.offline.trail_archive.downloads",
		metric.WithUnit("{request}"), metric.WithDescription("Requests of the trail archive, by status (304: the phone's copy was current)."))
)
