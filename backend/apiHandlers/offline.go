package apiHandlers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"bike-map/pmtiles"
	"bike-map/telemetry"

	"ganigeorgiev.com/pocketbase/pocketbase/apis"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/router"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

// OfflineSource resolves the URL of a remote PMTiles archive.
type OfflineSource func(ctx context.Context) (string, error)

// OfflineLimits keep extracts from overloading a small server.
type OfflineLimits struct {
	Extract pmtiles.Limits // size of one extract
	Slots   int            // extracts at once, server-wide
	PerHour int            // extracts started per user per hour
	// Timeout bounds one extract, upstream and client included: a stalled
	// source or a stalled reader frees its slot.
	Timeout time.Duration
}

// OfflineHandler extracts an area of a remote archive for offline use and
// streams it to the client: nothing is written to disk.
type OfflineHandler struct {
	sources map[string]OfflineSource
	limits  OfflineLimits
	client  *http.Client
	gate    *extractGate
}

func NewOfflineHandler(sources map[string]OfflineSource, limits OfflineLimits) *OfflineHandler {
	return &OfflineHandler{
		sources: sources,
		limits:  limits,
		client:  telemetry.HTTPClient(),
		gate:    newExtractGate(limits.Slots, limits.PerHour),
	}
}

// SetupRoutes adds GET /api/offline/{source}.pmtiles?bbox=minLon,minLat,maxLon,maxLat
// for signed-in users.
func (h *OfflineHandler) SetupRoutes(e *core.ServeEvent) {
	e.Router.GET("/api/offline/{file}", func(re *core.RequestEvent) error {
		source, ok := strings.CutSuffix(re.Request.PathValue("file"), ".pmtiles")
		if !ok {
			return re.NotFoundError("", nil)
		}
		status, err := h.extract(re.Request.Context(), re.Auth.Id, source, re.Request.URL.Query().Get("bbox"), re.Response)
		if err == nil || status == http.StatusOK {
			return nil // streamed, or cut short with the connection
		}
		return router.NewApiError(status, err.Error(), nil)
	}).Bind(apis.RequireAuth())
}

// extract streams the extract to w and returns 200, or returns the status
// and the reason it refused. Once the status is 200 the response is
// underway; a failure then cuts it short of its Content-Length.
func (h *OfflineHandler) extract(ctx context.Context, userID, source, bboxParam string, w http.ResponseWriter) (status int, err error) {
	resolve, ok := h.sources[source]
	if !ok {
		countExtract(ctx, "unknown", "refused", "unknown_source") // the name comes from the URL
		return http.StatusNotFound, fmt.Errorf("unknown source %q", source)
	}
	request, start := ctx, time.Now()
	var refusal string // why it was refused, if it was
	var size int64     // of the extract streamed
	ctx, span := tracer.Start(ctx, "offline.extract", trace.WithAttributes(attribute.String("offline.source", source)))
	defer func() {
		span.SetAttributes(attribute.Int("offline.status", status))
		if status >= 500 || (status == http.StatusOK && err != nil) {
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()

		result := "success"
		switch {
		case refusal != "":
			result = "refused"
		case err != nil && request.Err() != nil:
			result = "cancelled" // the client left
		case err != nil:
			result = "failed"
		}
		countExtract(request, source, result, refusal)
		if status == http.StatusOK {
			src := metric.WithAttributes(attribute.String("source", source))
			extractDuration.Record(request, time.Since(start).Seconds(), src)
			extractSize.Record(request, size, src)
		}
	}()
	bbox, err := pmtiles.ParseBbox(bboxParam)
	if err != nil {
		refusal = "invalid_bbox"
		return http.StatusBadRequest, err
	}

	release, err := h.gate.acquire(userID)
	switch {
	case errors.Is(err, errQuota):
		refusal = "quota"
		w.Header().Set("Retry-After", "3600")
		return http.StatusTooManyRequests, err
	case errors.Is(err, errUserBusy):
		refusal = "busy_user"
		return http.StatusTooManyRequests, err
	case errors.Is(err, errServerBusy):
		refusal = "busy_server"
		w.Header().Set("Retry-After", "60")
		return http.StatusServiceUnavailable, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(ctx, h.limits.Timeout)
	defer cancel()

	url, err := resolve(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "offline: resolve source", "source", source, "error", err)
		return http.StatusBadGateway, errors.New("the map source is unavailable")
	}
	plan, err := pmtiles.Plan(ctx, h.client, url, bbox, h.limits.Extract)
	if errors.Is(err, pmtiles.ErrTooLarge) {
		refusal = "too_large"
		return http.StatusUnprocessableEntity, errors.New("area too large, choose a smaller one")
	}
	if err != nil {
		slog.ErrorContext(ctx, "offline: plan", "source", source, "error", err)
		return http.StatusBadGateway, errors.New("the map source is unavailable")
	}

	// The server's own write timeout (5 min) would cut a slow phone short.
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(h.limits.Timeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		slog.ErrorContext(ctx, "offline: write deadline", "error", err)
	}
	w.Header().Set("Content-Type", "application/vnd.pmtiles")
	w.Header().Set("Content-Length", strconv.FormatInt(plan.Size(), 10))
	w.Header().Set("Cache-Control", "no-store")
	size = plan.Size()
	span.SetAttributes(attribute.Int64("offline.bytes", size))
	w.WriteHeader(http.StatusOK)
	if err := plan.Stream(ctx, w); err != nil {
		slog.ErrorContext(ctx, "offline: stream", "source", source, "error", err)
		return http.StatusOK, err
	}
	return http.StatusOK, nil
}

// countExtract counts an extract asked for, and its refusal if any.
func countExtract(ctx context.Context, source, result, refusal string) {
	extracts.Add(ctx, 1, metric.WithAttributes(attribute.String("source", source), attribute.String("result", result)))
	if refusal != "" {
		extractRefusals.Add(ctx, 1, metric.WithAttributes(attribute.String("reason", refusal)))
	}
}

var (
	errServerBusy = errors.New("too many offline downloads right now, try again in a minute")
	errUserBusy   = errors.New("one offline download at a time")
	errQuota      = errors.New("too many offline downloads this hour")
)

// extractGate admits extracts: a bounded number server-wide, one at a time
// per user, a quota per user per hour. In memory: a restart resets it.
type extractGate struct {
	mu      sync.Mutex
	slots   int
	perHour int
	running map[string]bool        // users with an extract underway
	started map[string][]time.Time // extracts started in the last hour, per user
	now     func() time.Time
}

func newExtractGate(slots, perHour int) *extractGate {
	return &extractGate{
		slots:   slots,
		perHour: perHour,
		running: map[string]bool{},
		started: map[string][]time.Time{},
		now:     time.Now,
	}
}

// acquire admits an extract for user or says why not. Only admitted
// extracts count against the quota. release is safe to call twice.
func (g *extractGate) acquire(user string) (release func(), err error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	now := g.now()
	for u, times := range g.started {
		for len(times) > 0 && now.Sub(times[0]) > time.Hour {
			times = times[1:]
		}
		if len(times) == 0 {
			delete(g.started, u)
		} else {
			g.started[u] = times
		}
	}

	switch {
	case g.running[user]:
		return nil, errUserBusy
	case len(g.started[user]) >= g.perHour:
		return nil, errQuota
	case len(g.running) >= g.slots:
		return nil, errServerBusy
	}
	g.running[user] = true
	g.started[user] = append(g.started[user], now)

	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			delete(g.running, user)
			g.mu.Unlock()
		})
	}, nil
}
