package apiHandlers

import (
	"net/http"
	"strings"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/hook"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/router"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.40.0"
	"go.opentelemetry.io/otel/trace"
)

var tracer = otel.Tracer("bike-map/apiHandlers")

// ObserveRequests traces every request, PocketBase's own included, by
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
	method := knownMethod(re.Request.Method)
	route := route(re.Request.Pattern)
	ctx, span := tracer.Start(re.Request.Context(), method+" "+route,
		trace.WithSpanKind(trace.SpanKindServer),
		trace.WithAttributes(semconv.HTTPRequestMethodKey.String(method), semconv.HTTPRoute(route)),
	)
	defer span.End()
	re.Request = re.Request.WithContext(ctx)

	err := re.Next()

	status := responseStatus(re, err)
	span.SetAttributes(semconv.HTTPResponseStatusCode(status))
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

// responseStatus is the status sent, or about to be: an error returned by
// the chain is written by PocketBase after the middlewares.
func responseStatus(re *core.RequestEvent, err error) int {
	if re.Written() {
		return re.Status()
	}
	if err != nil {
		return router.ToApiError(err).Status
	}
	return http.StatusOK
}
