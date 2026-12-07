package apiHandlers

import (
	"context"
	"net/http"
	"testing"

	"bike-map/telemetry/telemetrytest"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tests"
	"go.opentelemetry.io/otel/trace"
)

// extractScenario runs one signed-in extract of the test planet.
func extractScenario(t *testing.T, source string, limits OfflineLimits, status int) {
	t.Helper()
	planet := planetHost(t)
	sources := map[string]OfflineSource{"osm": func(context.Context) (string, error) { return planet, nil }}
	var token string
	headers := map[string]string{}
	expected := []string{`"message"`}
	if status == http.StatusOK {
		expected = []string{"PMTiles"}
	}
	(&tests.ApiScenario{
		Method: http.MethodGet, URL: "/api/offline/" + source + ".pmtiles?bbox=6.9,45.9,7.6,46.3",
		Headers: headers, ExpectedStatus: status, ExpectedContent: expected,
		TestAppFactory: func(t testing.TB) *tests.TestApp {
			app, tok := offlineApp(t, sources, limits)
			token = tok
			return app
		},
		BeforeTestFunc: func(t testing.TB, _ *tests.TestApp, e *core.ServeEvent) {
			ObserveRequests(e)
			headers["Authorization"] = token
		},
	}).Test(t)
}

// TestOfflineExtractIsTraced guarantees an extract is one span inside its
// request, with the source, and that its reads of the remote archive are
// client spans inside it: where an extract spends its time is visible.
func TestOfflineExtractIsTraced(t *testing.T) {
	ended := telemetrytest.Spans(t)
	extractScenario(t, "osm", generous, http.StatusOK)

	spans := ended()
	extracts := telemetrytest.Named(spans, "offline.extract")
	if len(extracts) != 1 {
		t.Fatalf("%d offline.extract spans", len(extracts))
	}
	if v, _ := telemetrytest.Attr(extracts[0], "offline.source"); v.AsString() != "osm" {
		t.Errorf("offline.source = %q", v.AsString())
	}
	server := telemetrytest.Named(spans, "GET /api/offline/{file}")
	if len(server) != 1 || extracts[0].Parent.SpanID() != server[0].SpanContext.SpanID() {
		t.Error("offline.extract is not a child of its request")
	}
	clients := 0
	for _, s := range spans {
		if s.SpanKind == trace.SpanKindClient && s.SpanContext.TraceID() == extracts[0].SpanContext.TraceID() {
			clients++
		}
	}
	if clients == 0 {
		t.Error("no client span for the reads of the remote archive")
	}
}
