package services

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"

	"bike-map/apiHandlers"
	"bike-map/entities"
	"bike-map/telemetry/telemetrytest"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tests"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
)

// TestUploadIsTracedWithinItsRequest guarantees the costly steps of an
// upload, checking the GPX and looking up its elevations, show up inside
// the request's trace: a slow upload is explained by its own trace.
func TestUploadIsTracedWithinItsRequest(t *testing.T) {
	ended := telemetrytest.Spans(t)
	body, headers := trailUpload(editorID, testGPX)
	s := tests.ApiScenario{
		Method: http.MethodPost, URL: "/api/collections/trails/records",
		Body: body, Headers: headers, ExpectedStatus: http.StatusOK, ExpectedContent: []string{""},
		TestAppFactory: newDEMTestApp(&fakeDEM{}),
		BeforeTestFunc: func(t testing.TB, app *tests.TestApp, e *core.ServeEvent) {
			apiHandlers.ObserveRequests(e)
			headers["Authorization"] = authHeader(t, app, editorID)["Authorization"]
		},
	}
	s.Test(t)

	spans := ended()
	server := telemetrytest.Named(spans, "POST /api/collections/{collection}/records")
	if len(server) != 1 {
		t.Fatalf("%d request spans", len(server))
	}
	for _, name := range []string{"gpx.validate", "elevation.lookup"} {
		got := telemetrytest.Named(spans, name)
		if len(got) == 0 {
			t.Errorf("no %s span", name)
			continue
		}
		if got[0].SpanContext.TraceID() != server[0].SpanContext.TraceID() {
			t.Errorf("%s is not in the request's trace", name)
		}
	}
	if v, _ := telemetrytest.Attr(telemetrytest.Named(spans, "elevation.lookup")[0], "gpx.points"); v.AsInt64() != 2 {
		t.Errorf("gpx.points = %v", v.Emit())
	}
}

// TestTrailSyncIsTraced guarantees reading a trail's GPX into the tile
// index is traced, under the startup sync when it is part of it.
func TestTrailSyncIsTraced(t *testing.T) {
	o, _ := newTestOrchestration(t, newFakeGenerator())
	app := newTestApp(t, nil)
	ended := telemetrytest.Spans(t)

	if err := o.SyncAllTrails(context.Background(), app); err != nil {
		t.Fatal(err)
	}
	spans := ended()
	all := telemetrytest.Named(spans, "trails.sync_all")
	syncs := telemetrytest.Named(spans, "trail.sync")
	if len(all) != 1 || len(syncs) != 2 {
		t.Fatalf("%d sync_all, %d trail.sync spans", len(all), len(syncs))
	}
	for _, s := range syncs {
		if s.Parent.SpanID() != all[0].SpanContext.SpanID() {
			t.Error("trail.sync is not under trails.sync_all")
		}
	}
}

// TestTileRenderedForARequestIsTraced guarantees a tile rendered because a
// client asked for it is a child span of that request, with its zoom.
func TestTileRenderedForARequestIsTraced(t *testing.T) {
	gen := newFakeGenerator()
	gen.put("a", tileA)
	_, cache := newTestOrchestration(t, gen)
	cache.InvalidateTiles([]entities.TileCoordinates{tileA})
	ended := telemetrytest.Spans(t)

	ctx, request := otel.Tracer("test").Start(context.Background(), "request")
	if _, err := cache.GetTile(ctx, tileA); err != nil {
		t.Fatal(err)
	}
	request.End()

	renders := telemetrytest.Named(ended(), "tile.render")
	if len(renders) != 1 {
		t.Fatalf("%d tile.render spans", len(renders))
	}
	if renders[0].Parent.SpanID() != request.SpanContext().SpanID() {
		t.Error("tile.render is not a child of the request")
	}
	if v, _ := telemetrytest.Attr(renders[0], "tile.zoom"); v.AsInt64() != 12 {
		t.Errorf("tile.zoom = %v", v.Emit())
	}
}

// TestAbandonedRequestStillCachesItsTile guarantees a client giving up on a
// tile (its request context cancelled) does not leave an empty tile in the
// cache: the render does not inherit the request's cancellation.
func TestAbandonedRequestStillCachesItsTile(t *testing.T) {
	gen := newFakeGenerator()
	gen.put("a", tileA)
	o, cache := newTestOrchestration(t, gen)
	cache.InvalidateTiles([]entities.TileCoordinates{tileA})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := o.RequestTile(ctx, tileA); err != nil {
		t.Fatal(err)
	}
	if got := served(t, cache, tileA); got != "a" {
		t.Errorf("tile A = %q after an abandoned request", got)
	}
}

// TestTrailArchiveBuildIsTraced guarantees each rebuild of the offline
// trail archive is one span, with how many tiles it holds.
func TestTrailArchiveBuildIsTraced(t *testing.T) {
	gen, err := NewMVTGeneratorSQLite(filepath.Join(t.TempDir(), "tiles.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer gen.Close()
	ended := telemetrytest.Spans(t)

	if err := NewTrailArchive(gen).Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	builds := telemetrytest.Named(ended(), "trail_archive.build")
	if len(builds) != 1 {
		t.Fatalf("%d trail_archive.build spans", len(builds))
	}
	if _, ok := telemetrytest.Attr(builds[0], "trail_archive.tiles"); !ok {
		t.Error("no trail_archive.tiles attribute")
	}
	if builds[0].SpanKind != trace.SpanKindInternal {
		t.Errorf("kind %v", builds[0].SpanKind)
	}
}
