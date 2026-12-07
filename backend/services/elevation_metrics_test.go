package services

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"bike-map/telemetry/telemetrytest"

	"ganigeorgiev.com/pocketbase/pocketbase/tests"
	"go.opentelemetry.io/otel/attribute"
)

// TestElevationLookupsAreMeasured guarantees each lookup of the elevation
// model is timed, by result: Mapterhorn's latency and failures show.
func TestElevationLookupsAreMeasured(t *testing.T) {
	m := telemetrytest.NewMetrics(t)
	if _, err := withDEMElevations(context.Background(), &fakeDEM{}, []byte(testGPX)); err != nil {
		t.Fatal(err)
	}
	if _, err := withDEMElevations(context.Background(), &fakeDEM{err: errors.New("down")}, []byte(testGPX)); err == nil {
		t.Fatal("no error from a failing DEM")
	}
	for _, result := range []string{"success", "error"} {
		if got := m.Delta(t, "bikemap.dem.request.duration", attribute.String("result", result)); got != 1 {
			t.Errorf("%s: %v lookups, want 1", result, got)
		}
	}
}

// TestTrailsGivenElevationsAreCounted guarantees every GPX stored with the
// model's elevations is counted, at upload and by the startup pass.
func TestTrailsGivenElevationsAreCounted(t *testing.T) {
	m := telemetrytest.NewMetrics(t)
	body, headers := trailUpload(editorID, testGPX)
	s := scenario(tests.ApiScenario{
		Method: http.MethodPost, URL: "/api/collections/trails/records",
		Body: body, Headers: headers, ExpectedStatus: http.StatusOK, ExpectedContent: []string{""},
	}, editorID)
	s.TestAppFactory = newDEMTestApp(&fakeDEM{})
	s.Test(t)

	SetDEMElevationsOfStoredTrails(context.Background(), newAccessTestApp(t), &fakeDEM{}) // two fixture trails

	if got := m.Delta(t, "bikemap.dem.trails_processed"); got != 3 {
		t.Errorf("%v trails, want 3", got)
	}
}
