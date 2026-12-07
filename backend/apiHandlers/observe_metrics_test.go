package apiHandlers

import (
	"net/http"
	"strings"
	"testing"

	"bike-map/telemetry/telemetrytest"

	"ganigeorgiev.com/pocketbase/pocketbase/tests"
	"go.opentelemetry.io/otel/attribute"
)

// TestRequestDurationIsRecordedByRoute guarantees http.server.request.duration
// counts requests by route pattern, method and status, and nothing a client
// controls freely: no raw path, no made-up method. Each distinct value is a
// series, and the free tier has 10k.
func TestRequestDurationIsRecordedByRoute(t *testing.T) {
	m := telemetrytest.NewMetrics(t)
	for _, s := range []tests.ApiScenario{
		{Method: http.MethodGet, URL: "/api/tiles/12/2133/1453.mvt", ExpectedStatus: http.StatusOK, ExpectedContent: []string{"mvt"}, TestAppFactory: tilesApp},
		{Method: http.MethodGet, URL: "/api/tiles/12/2134/1453.mvt", ExpectedStatus: http.StatusNoContent, TestAppFactory: tilesApp},
		{Method: "PURGE", URL: "/api/tiles/12/2133/1453.mvt", ExpectedStatus: http.StatusNotFound, ExpectedContent: []string{`"message"`}, TestAppFactory: tilesApp},
	} {
		s.Test(t)
	}

	const name = "http.server.request.duration"
	route := attribute.String("http.route", "/api/tiles/{path...}")
	if got := m.Delta(t, name, route, attribute.Int("http.response.status_code", 200)); got != 1 {
		t.Errorf("%v requests answered 200, want 1", got)
	}
	if got := m.Delta(t, name, route, attribute.Int("http.response.status_code", 204)); got != 1 {
		t.Errorf("%v requests answered 204, want 1", got)
	}
	if got := m.Delta(t, name, attribute.String("http.request.method", "_OTHER")); got != 1 {
		t.Errorf("%v requests with an unknown method, want 1", got)
	}
	for _, set := range m.Attributes(t, name) {
		for _, kv := range set.ToSlice() {
			if v := kv.Value.Emit(); strings.Contains(v, "2133") || v == "PURGE" {
				t.Errorf("%s = %q", kv.Key, v)
			}
		}
	}
}
