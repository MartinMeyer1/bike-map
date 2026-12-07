package apiHandlers

import (
	"bytes"
	"net/http"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/router"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// TrailArchiveSource hands out the current archive of every trail tile.
type TrailArchiveSource interface {
	// Current returns the archive, its ETag and build time; ok is false
	// until the first build.
	Current() (data []byte, etag string, built time.Time, ok bool)
}

// TrailArchiveHandler serves the trail archive for offline use. Public, like
// the tiles it holds.
type TrailArchiveHandler struct {
	archive TrailArchiveSource
}

func NewTrailArchiveHandler(archive TrailArchiveSource) *TrailArchiveHandler {
	return &TrailArchiveHandler{archive: archive}
}

func (h *TrailArchiveHandler) SetupRoutes(e *core.ServeEvent) {
	e.Router.GET("/api/offline/trails.pmtiles", func(re *core.RequestEvent) error {
		data, etag, built, ok := h.archive.Current()
		if !ok {
			re.Response.Header().Set("Retry-After", "30")
			return router.NewApiError(http.StatusServiceUnavailable, "the trail archive is being built", nil)
		}
		// Revalidated on each use: a 304 when the client's copy is current.
		re.Response.Header().Set("ETag", etag)
		re.Response.Header().Set("Cache-Control", "no-cache")
		re.Response.Header().Set("Content-Type", "application/vnd.pmtiles")
		http.ServeContent(re.Response, re.Request, "", built, bytes.NewReader(data))
		trailArchiveDownloads.Add(re.Request.Context(), 1, metric.WithAttributes(attribute.Int("status", re.Status())))
		return nil
	})
}
