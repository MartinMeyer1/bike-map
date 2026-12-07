package apiHandlers

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"bike-map/telemetry/telemetrytest"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tests"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// tilesApp serves oneTrailTiles with the requests observed.
func tilesApp(t testing.TB) *tests.TestApp {
	app, err := tests.NewTestApp()
	if err != nil {
		t.Fatal(err)
	}
	app.OnServe().BindFunc(func(e *core.ServeEvent) error {
		ObserveRequests(e)
		NewMVTHandler(oneTrailTiles{}).SetupRoutes(e)
		return e.Next()
	})
	return app
}

// TestRequestsAreTracedByRoute guarantees every request is a server span
// named after its route pattern, never its raw path (no tile coordinates,
// no ids), with its status; server errors mark the span as failed.
func TestRequestsAreTracedByRoute(t *testing.T) {
	ended := telemetrytest.Spans(t)
	for _, s := range []tests.ApiScenario{
		{Method: http.MethodGet, URL: "/api/tiles/12/2133/1453.mvt", ExpectedStatus: http.StatusOK, ExpectedContent: []string{"mvt"}, TestAppFactory: tilesApp},
		{Method: http.MethodGet, URL: "/api/tiles/99/0/0.mvt", ExpectedStatus: http.StatusBadRequest, ExpectedContent: []string{"invalid"}, TestAppFactory: tilesApp},
	} {
		s.Test(t)
	}

	spans := telemetrytest.Named(ended(), "GET /api/tiles/{path...}")
	if len(spans) != 2 {
		t.Fatalf("%d spans named after the route", len(spans))
	}
	for i, want := range []int64{200, 400} {
		s := spans[i]
		if s.SpanKind != trace.SpanKindServer {
			t.Errorf("kind %v", s.SpanKind)
		}
		if v, _ := telemetrytest.Attr(s, "http.response.status_code"); v.AsInt64() != want {
			t.Errorf("status %v, want %d", v.Emit(), want)
		}
		if v, _ := telemetrytest.Attr(s, "http.route"); v.AsString() != "/api/tiles/{path...}" {
			t.Errorf("http.route %q", v.AsString())
		}
		for _, kv := range s.Attributes {
			if strings.Contains(kv.Value.Emit(), "2133") {
				t.Errorf("raw path in %s", kv.Key)
			}
		}
		if s.Status.Code == codes.Error {
			t.Error("a client error marks the server span as failed")
		}
	}
}

// TestServerErrorsFailTheSpan guarantees a 5xx marks its span as failed,
// so that Tempo finds failed requests.
func TestServerErrorsFailTheSpan(t *testing.T) {
	ended := telemetrytest.Spans(t)
	s := tests.ApiScenario{
		Method: http.MethodGet, URL: "/api/health", ExpectedStatus: http.StatusServiceUnavailable, ExpectedContent: []string{"Unhealthy"},
		TestAppFactory: func(t testing.TB) *tests.TestApp {
			app, _ := tests.NewTestApp()
			app.OnServe().BindFunc(func(e *core.ServeEvent) error {
				ObserveRequests(e)
				NewHealthHandler(map[string]HealthCheck{"x": func(context.Context) error { return context.DeadlineExceeded }}).SetupRoutes(e)
				return e.Next()
			})
			return app
		},
	}
	s.Test(t)
	spans := telemetrytest.Named(ended(), "GET /api/health")
	if len(spans) != 1 || spans[0].Status.Code != codes.Error {
		t.Errorf("got %+v", spans)
	}
}
