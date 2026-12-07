package apiHandlers

import (
	"context"
	"math"
	"net/http"
	"testing"
	"time"

	"bike-map/pmtiles"
	"bike-map/telemetry/telemetrytest"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tests"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

const switzerland = "6.9,45.9,7.6,46.3"

// extractScenario runs one signed-in extract of the test planet.
func extractScenario(t *testing.T, source, bbox string, limits OfflineLimits, status int) {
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
		Method: http.MethodGet, URL: "/api/offline/" + source + ".pmtiles?bbox=" + bbox,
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
	extractScenario(t, "osm", switzerland, generous, http.StatusOK)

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

// TestOfflineExtractsAreCountedByResult guarantees every extract asked for
// is counted once by source and result, each refusal by its reason (the
// limits' tuning reads them), and a served extract's duration and size.
// A made-up source name is counted as "unknown": it comes from the URL.
func TestOfflineExtractsAreCountedByResult(t *testing.T) {
	m := telemetrytest.NewMetrics(t)
	tiny := OfflineLimits{Extract: pmtiles.Limits{MaxTiles: 3, MaxBytes: math.MaxInt64}, Slots: 1, PerHour: 1, Timeout: time.Minute}
	noQuota := OfflineLimits{Extract: generous.Extract, Slots: 1, PerHour: 0, Timeout: time.Minute}

	extractScenario(t, "osm", switzerland, generous, http.StatusOK)
	extractScenario(t, "osm", switzerland, tiny, http.StatusUnprocessableEntity)
	extractScenario(t, "osm", switzerland, noQuota, http.StatusTooManyRequests)
	extractScenario(t, "osm", "7.6,45.9,6.9,46.3", generous, http.StatusBadRequest)
	extractScenario(t, "made-up", switzerland, generous, http.StatusNotFound)

	osm := attribute.String("source", "osm")
	for _, c := range []struct {
		name  string
		attrs []attribute.KeyValue
		want  float64
	}{
		{"bikemap.offline.extracts", []attribute.KeyValue{osm, attribute.String("result", "success")}, 1},
		{"bikemap.offline.extracts", []attribute.KeyValue{osm, attribute.String("result", "refused")}, 3},
		{"bikemap.offline.extracts", []attribute.KeyValue{attribute.String("source", "unknown"), attribute.String("result", "refused")}, 1},
		{"bikemap.offline.extract.refusals", []attribute.KeyValue{attribute.String("reason", "too_large")}, 1},
		{"bikemap.offline.extract.refusals", []attribute.KeyValue{attribute.String("reason", "quota")}, 1},
		{"bikemap.offline.extract.refusals", []attribute.KeyValue{attribute.String("reason", "invalid_bbox")}, 1},
		{"bikemap.offline.extract.refusals", []attribute.KeyValue{attribute.String("reason", "unknown_source")}, 1},
		{"bikemap.offline.extract.duration", []attribute.KeyValue{osm}, 1},
		{"bikemap.offline.extract.size", []attribute.KeyValue{osm}, 1},
	} {
		if got := m.Delta(t, c.name, c.attrs...); got != c.want {
			t.Errorf("%s %v: %v, want %v", c.name, c.attrs, got, c.want)
		}
	}
	for _, set := range m.Attributes(t, "bikemap.offline.extracts") {
		if v, _ := set.Value("source"); v.AsString() == "made-up" {
			t.Error("a source from the URL became an attribute value")
		}
	}
}

// TestTrailArchiveDownloadsAreCountedByStatus guarantees the trail archive
// requests are counted with their status: 304s show how many phones
// checked a copy that was current.
func TestTrailArchiveDownloadsAreCountedByStatus(t *testing.T) {
	m := telemetrytest.NewMetrics(t)
	built := fixedArchive{data: []byte("PMTiles archive bytes"), etag: `"v7"`}
	for _, c := range []struct {
		headers map[string]string
		status  int
		body    []string
	}{
		{nil, http.StatusOK, []string{"PMTiles"}},
		{map[string]string{"If-None-Match": `"v7"`}, http.StatusNotModified, nil},
	} {
		(&tests.ApiScenario{
			Method: http.MethodGet, URL: "/api/offline/trails.pmtiles", Headers: c.headers,
			ExpectedStatus: c.status, ExpectedContent: c.body,
			TestAppFactory: func(t testing.TB) *tests.TestApp {
				app, _ := tests.NewTestApp()
				app.OnServe().BindFunc(func(e *core.ServeEvent) error {
					NewTrailArchiveHandler(built).SetupRoutes(e)
					return e.Next()
				})
				return app
			},
		}).Test(t)
	}
	for _, status := range []int{200, 304} {
		if got := m.Delta(t, "bikemap.offline.trail_archive.downloads", attribute.Int("status", status)); got != 1 {
			t.Errorf("%d: %v, want 1", status, got)
		}
	}
}
