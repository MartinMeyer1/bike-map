package apiHandlers

import (
	"net/http"
	"strings"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/hook"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/router"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.40.0"
	"go.opentelemetry.io/otel/trace"
)

var (
	tracer = otel.Tracer("bike-map/apiHandlers")
	meter  = otel.Meter("bike-map/apiHandlers")

	requestDuration, _ = meter.Float64Histogram("http.server.request.duration",
		metric.WithUnit("s"), metric.WithDescription("Duration of HTTP server requests."),
		metric.WithExplicitBucketBoundaries(0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5, 10))

	shareViews, _ = meter.Int64Counter("bikemap.shares.views",
		metric.WithUnit("{view}"), metric.WithDescription("Shared trail links opened (social network previews included)."))
)

// ObserveRequests traces and measures every request, PocketBase's own included, by
// route pattern: never the raw path, which holds ids and tile coordinates.
// Incoming trace headers are ignored: clients are the public, a request
// starts its own trace.
func ObserveRequests(e *core.ServeEvent) {
	e.Router.Bind(&hook.Handler[*core.RequestEvent]{
		Id:       "bikemapObserveRequests",
		Priority: -100_000, // around PocketBase's middlewares too
		Func:     observeRequest,
	})
}

func observeRequest(re *core.RequestEvent) error {
	start := time.Now()
	method := knownMethod(re.Request.Method)
	route := route(re.Request.Pattern)
	ctx, span := tracer.Start(re.Request.Context(), method+" "+route,
		trace.WithSpanKind(trace.SpanKindServer),
		trace.WithAttributes(semconv.HTTPRequestMethodKey.String(method), semconv.HTTPRoute(route)),
	)
	defer span.End()
	re.Request = re.Request.WithContext(ctx)

	err := re.Next()

	status := ResponseStatus(re, err)
	span.SetAttributes(semconv.HTTPResponseStatusCode(status))
	requestDuration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(
		semconv.HTTPRequestMethodKey.String(method), semconv.HTTPRoute(route), semconv.HTTPResponseStatusCode(status)))
	if status >= 500 {
		span.SetStatus(codes.Error, http.StatusText(status))
	}
	return err
}

// route is the path of a ServeMux pattern ("GET /api/tiles/{path...}").
func route(pattern string) string {
	if _, path, ok := strings.Cut(pattern, " "); ok {
		return path
	}
	return pattern
}

// knownMethod bounds the method to the standard ones: it comes from the
// client.
func knownMethod(m string) string {
	switch m {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodOptions, http.MethodConnect, http.MethodTrace:
		return m
	}
	return "_OTHER"
}

// ResponseStatus is the status sent, or about to be: an error returned by
// the chain is written by PocketBase after the middlewares.
func ResponseStatus(re *core.RequestEvent, err error) int {
	if re.Written() {
		return re.Status()
	}
	if err != nil {
		return router.ToApiError(err).Status
	}
	return http.StatusOK
}
