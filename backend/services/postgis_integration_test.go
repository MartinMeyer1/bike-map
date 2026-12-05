//go:build integration

// Integration tests against a real PostGIS running mvt-server/initdb/init.sql,
// the same SQL production runs. They cover what a mock cannot: which tiles a
// trail is indexed on, where the rendered tile draws it, which properties the
// frontend gets, and that deleted or moved trails leave no ghost behind, up to
// the full chain from a PocketBase change to the tile a client is served.
//
// They need Docker (testcontainers): go test -tags=integration ./services/

package services

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"bike-map/config"
	"bike-map/entities"
	"bike-map/utils"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tests"
	"github.com/paulmach/orb"
	"github.com/paulmach/orb/encoding/mvt"
	"github.com/paulmach/orb/geo"
	"github.com/paulmach/orb/maptile"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

var (
	sharedPostGIS *MVTGeneratorPostgis
	// How the app's own config reaches the shared container.
	sharedPostGISConfig config.DatabaseConfig
)

// TestMain starts one PostGIS container, initialised with the production
// init.sql, for the whole package; each test empties it via postGIS(t).
func TestMain(m *testing.M) {
	ctx := context.Background()
	ctr, err := postgres.Run(ctx, "postgis/postgis:19-3.7-alpine@sha256:db5eb6a1798c1779ef8365329f9ac5ee5cb22bc619dfccb0e9bebd2f7a94294d",
		postgres.WithInitScripts(filepath.Join("..", "..", "mvt-server", "initdb", "init.sql")),
		postgres.WithDatabase("bikemap"),
		postgres.WithUsername("bikemap"),
		postgres.WithPassword("bikemap"),
		postgres.BasicWaitStrategies(),
	)
	if err != nil {
		fmt.Fprintln(os.Stderr, "start PostGIS:", err)
		os.Exit(1)
	}
	dsn := ctr.MustConnectionString(ctx, "sslmode=disable")
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open PostGIS:", err)
		os.Exit(1)
	}
	sharedPostGIS = &MVTGeneratorPostgis{db: db, minZoom: 6, maxZoom: 18}

	host, _ := ctr.Host(ctx)
	port, err := ctr.MappedPort(ctx, "5432/tcp")
	if err != nil {
		fmt.Fprintln(os.Stderr, "PostGIS port:", err)
		os.Exit(1)
	}
	sharedPostGISConfig = config.DatabaseConfig{
		Host: host, Port: int(port.Num()), Database: "bikemap", User: "bikemap", Password: "bikemap",
	}

	code := m.Run()

	db.Close()
	_ = testcontainers.TerminateContainer(ctr)
	os.Exit(code)
}

// postGIS hands a test the shared database, emptied.
func postGIS(t *testing.T) *MVTGeneratorPostgis {
	t.Helper()
	if err := sharedPostGIS.ClearAllTrails(context.Background()); err != nil {
		t.Fatal(err)
	}
	return sharedPostGIS
}

// A short descent above Lausanne.
var lausanneTrack = []orb.Point{
	{6.6400, 46.5500}, {6.6430, 46.5480}, {6.6465, 46.5462}, {6.6490, 46.5440},
}

// The same shape, moved to Zermatt.
var zermattTrack = []orb.Point{
	{7.7400, 46.0200}, {7.7430, 46.0180}, {7.7465, 46.0162}, {7.7490, 46.0140},
}

func gpxOf(track []orb.Point) string {
	s := `<gpx><trk><trkseg>`
	for i, p := range track {
		s += fmt.Sprintf(`<trkpt lat="%f" lon="%f"><ele>%d</ele></trkpt>`, p.Lat(), p.Lon(), 900-50*i)
	}
	return s + `</trkseg></trk></gpx>`
}

func trailOn(t *testing.T, id string, track []orb.Point) entities.Trail {
	t.Helper()
	parsed, err := utils.ParseGPXFile([]byte(gpxOf(track)))
	if err != nil {
		t.Fatal(err)
	}
	elevation, _ := json.Marshal(parsed.ElevationData)
	return entities.Trail{
		ID: id, Name: id, Level: "S2", Tags: `["flow","roots"]`, OwnerID: "owner",
		GPXFile: "trail.gpx", LineStringWKT: parsed.LineStringWKT, ElevationJSON: string(elevation),
		CreatedAt: time.Now(), UpdatedAt: time.Now(), RatingAvg: 4.5, RatingCount: 2, Ridden: true,
	}
}

func indexedTiles(t *testing.T, g *MVTGeneratorPostgis, id string) []entities.TileCoordinates {
	t.Helper()
	tiles, err := g.GetTrailTiles(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return tiles
}

func tileOf(p orb.Point, z int) entities.TileCoordinates {
	tile := maptile.At(p, maptile.Zoom(z))
	return entities.TileCoordinates{Z: z, X: int(tile.X), Y: int(tile.Y)}
}

// decodedTile renders a tile through generate_mvt_tile and decodes it back to
// WGS84 features, keyed by layer name.
func decodedTile(t *testing.T, g *MVTGeneratorPostgis, c entities.TileCoordinates) map[string][]*mvtFeature {
	t.Helper()
	data, err := g.GetTile(context.Background(), c)
	if err != nil {
		t.Fatalf("GetTile(%v): %v", c, err)
	}
	layers, err := mvt.Unmarshal(data)
	if err != nil {
		t.Fatalf("decode tile %v: %v", c, err)
	}
	layers.ProjectToWGS84(maptile.New(uint32(c.X), uint32(c.Y), maptile.Zoom(c.Z)))

	out := map[string][]*mvtFeature{}
	for _, l := range layers {
		for _, f := range l.Features {
			out[l.Name] = append(out[l.Name], &mvtFeature{geom: f.Geometry, props: f.Properties})
		}
	}
	return out
}

type mvtFeature struct {
	geom  orb.Geometry
	props map[string]any
}

func idsIn(features []*mvtFeature, key string) []string {
	var ids []string
	for _, f := range features {
		ids = append(ids, fmt.Sprint(f.props[key]))
	}
	return ids
}

// The trail_tiles index (filled by the trigger in init.sql) is what decides
// which tiles a trail is drawn on and which are refreshed when it changes. At
// every zoom it must hold every tile under the track and nothing outside the
// track's bounding box. Expected tiles are computed in Go, independently of
// the SQL.
func TestTrailIsIndexedOnTheTilesItCrosses(t *testing.T) {
	g := postGIS(t)
	if err := g.CreateTrail(context.Background(), trailOn(t, "lausanne", lausanneTrack)); err != nil {
		t.Fatal(err)
	}
	tiles := indexedTiles(t, g, "lausanne")

	bound := orb.LineString(lausanneTrack).Bound()
	for z := g.GetMinZoom(); z <= g.GetMaxZoom(); z++ {
		// Every point of the track must be on an indexed tile, computed here
		// independently of the SQL...
		for _, p := range lausanneTrack {
			if want := tileOf(p, z); !slices.Contains(tiles, want) {
				t.Errorf("z%d: tile %v under a track point is not indexed", z, want)
			}
		}
		// ...and no indexed tile may lie outside the track's bounding box.
		nw, se := tileOf(bound.LeftTop(), z), tileOf(bound.RightBottom(), z)
		for _, c := range tiles {
			if c.Z == z && (c.X < nw.X || c.X > se.X || c.Y < nw.Y || c.Y > se.Y) {
				t.Errorf("z%d: tile %v is outside the trail's bounding box", z, c)
			}
		}
	}
}

// A rendered tile, decoded back to coordinates, draws the trail line and its
// start/end markers within 2 m of the GPX points.
func TestTileDrawsTheTrailWhereTheGPXSaysItIs(t *testing.T) {
	g := postGIS(t)
	if err := g.CreateTrail(context.Background(), trailOn(t, "lausanne", lausanneTrack)); err != nil {
		t.Fatal(err)
	}

	start, end := lausanneTrack[0], lausanneTrack[len(lausanneTrack)-1]
	layers := decodedTile(t, g, tileOf(start, 14))

	trails := layers["trails"]
	if len(trails) != 1 || trails[0].props["id"] != "lausanne" {
		t.Fatalf("trails layer = %v, want the one trail", idsIn(trails, "id"))
	}
	// At z14 a tile unit is ~0.6 m: decoded vertices must land on the GPX.
	line, ok := trails[0].geom.(orb.LineString)
	if !ok {
		t.Fatalf("trail geometry is %T, want LineString", trails[0].geom)
	}
	for i, p := range lausanneTrack {
		if d := geo.Distance(line[i], p); d > 2 {
			t.Errorf("vertex %d drawn %.1f m away from the GPX point", i, d)
		}
	}

	roles := map[string]orb.Point{}
	for _, f := range layers["trail_endpoints"] {
		roles[fmt.Sprint(f.props["role"])] = f.geom.(orb.Point)
	}
	if d := geo.Distance(roles["start"], start); d > 2 {
		t.Errorf("start marker %.1f m away from the GPX start", d)
	}
	if d := geo.Distance(roles["end"], end); d > 2 {
		t.Errorf("end marker %.1f m away from the GPX end", d)
	}
}

// The frontend reads these properties straight off the tile (MVTTrailProperties
// in frontend/src/types). Renaming a column in init.sql must fail here, not on
// the map.
func TestTilePropertiesMatchTheFrontendContract(t *testing.T) {
	g := postGIS(t)
	if err := g.CreateTrail(context.Background(), trailOn(t, "lausanne", lausanneTrack)); err != nil {
		t.Fatal(err)
	}
	props := decodedTile(t, g, tileOf(lausanneTrack[0], 14))["trails"][0].props

	for _, key := range []string{
		"id", "name", "level", "tags", "owner_id", "created_at", "updated_at", "gpx_file",
		"start_lat", "start_lng", "end_lat", "end_lng",
		"bbox_north", "bbox_south", "bbox_east", "bbox_west",
		"distance_m", "elevation_gain_meters", "elevation_loss_meters",
		"min_elevation_meters", "max_elevation_meters", "elevation_start_meters", "elevation_end_meters",
		"rating_average", "rating_count", "comment_count", "ridden",
	} {
		if _, ok := props[key]; !ok {
			t.Errorf("tile is missing property %q", key)
		}
	}
	if props["tags"] != "flow,roots" || props["elevation_loss_meters"] != 150.0 {
		t.Errorf("tags=%v loss=%v, want flow,roots and 150", props["tags"], props["elevation_loss_meters"])
	}
}

// findTrailById in the frontend relies on this: whichever tile a start or end
// marker lands in also carries the full trail line.
func TestEveryTileWithAMarkerAlsoHasItsLine(t *testing.T) {
	g := postGIS(t)
	if err := g.CreateTrail(context.Background(), trailOn(t, "lausanne", lausanneTrack)); err != nil {
		t.Fatal(err)
	}
	for _, c := range indexedTiles(t, g, "lausanne") {
		if c.Z < 12 {
			continue
		}
		layers := decodedTile(t, g, c)
		if len(layers["trail_endpoints"]) > 0 && !slices.Contains(idsIn(layers["trails"], "id"), "lausanne") {
			t.Errorf("tile %v has a marker but not the line", c)
		}
	}
}

// Deleting a trail removes it from the tile index and from the rendered tile,
// line and markers alike, without touching another trail on the same tile.
func TestDeletedTrailLeavesNoTraceInPostGIS(t *testing.T) {
	g := postGIS(t)
	ctx := context.Background()
	_ = g.CreateTrail(ctx, trailOn(t, "gone", lausanneTrack))
	_ = g.CreateTrail(ctx, trailOn(t, "kept", lausanneTrack))
	tile := tileOf(lausanneTrack[0], 14)

	if err := g.DeleteTrail(ctx, "gone"); err != nil {
		t.Fatal(err)
	}

	if tiles := indexedTiles(t, g, "gone"); len(tiles) != 0 {
		t.Errorf("deleted trail still indexed on %d tiles", len(tiles))
	}
	if ids := idsIn(decodedTile(t, g, tile)["trails"], "id"); !slices.Equal(ids, []string{"kept"}) {
		t.Errorf("tile trails = %v, want only [kept]", ids)
	}
	if ids := idsIn(decodedTile(t, g, tile)["trail_endpoints"], "trail_id"); slices.Contains(ids, "gone") {
		t.Errorf("deleted trail still has markers on the tile")
	}
}

// Moving a trail (a new GPX) re-indexes it: it leaves the tiles of its old
// position and is drawn at the new one.
func TestMovedTrailLeavesItsOldTilesInPostGIS(t *testing.T) {
	g := postGIS(t)
	ctx := context.Background()
	_ = g.CreateTrail(ctx, trailOn(t, "moving", lausanneTrack))
	oldTiles := indexedTiles(t, g, "moving")

	if err := g.UpdateTrail(ctx, trailOn(t, "moving", zermattTrack)); err != nil {
		t.Fatal(err)
	}

	// Lausanne and Zermatt share the same large tiles at low zoom, so only
	// compare from zoom 10, where they are far apart.
	newTiles := indexedTiles(t, g, "moving")
	for _, c := range newTiles {
		if c.Z >= 10 && slices.Contains(oldTiles, c) {
			t.Errorf("tile %v is still indexed after the trail moved away", c)
		}
	}
	if ids := idsIn(decodedTile(t, g, tileOf(lausanneTrack[0], 14))["trails"], "id"); len(ids) != 0 {
		t.Errorf("old tile still draws %v", ids)
	}
	if ids := idsIn(decodedTile(t, g, tileOf(zermattTrack[0], 14))["trails"], "id"); !slices.Equal(ids, []string{"moving"}) {
		t.Errorf("new tile draws %v, want [moving]", ids)
	}
}

// A trail without tags reaches PostGIS as JSON null (PocketBase's value for an
// empty JSON field). Rendering it must not fail, or every tile it crosses fails
// with it and all the other trails on those tiles disappear from the map.
func TestTrailWithoutTagsDoesNotBreakItsTiles(t *testing.T) {
	g := postGIS(t)
	ctx := context.Background()
	untagged := trailOn(t, "untagged", lausanneTrack)
	untagged.Tags = "null"
	_ = g.CreateTrail(ctx, untagged)
	_ = g.CreateTrail(ctx, trailOn(t, "neighbour", lausanneTrack))

	for _, z := range []int{6, 14} {
		layers := decodedTile(t, g, tileOf(lausanneTrack[0], z))
		ids := idsIn(layers["trails"], "id")
		slices.Sort(ids)
		if !slices.Equal(ids, []string{"neighbour", "untagged"}) {
			t.Errorf("z%d tile draws %v, want both trails", z, ids)
		}
	}
}

// The whole chain, PocketBase hooks included: deleting a trail cascades to its
// ratings, whose hooks then try to re-sync the trail. Nothing of it may stay
// on the map.
func TestTrailDeletedInPocketBaseVanishesFromServedTiles(t *testing.T) {
	g := postGIS(t)
	cache := NewMVTService()
	app := newTestApp(t, nil)
	orchestration := NewOrchestrationService(g, NewEngagementService(app), cache, nil, SnapshotConfig{})
	cache.SetTileRequester(orchestration)
	t.Cleanup(orchestration.Stop)
	NewHookManagerService(NewAuthService(nil), orchestration).SetupAllHooks(app)

	// Fixtures were saved before the hooks existed: sync them like startup does.
	if err := orchestration.SyncAllTrails(context.Background(), app); err != nil {
		t.Fatal(err)
	}
	waitForQueuesToDrain(t, orchestration)

	// The fixture GPX starts at 46.5, 6.6.
	tile := tileOf(orb.Point{6.6, 46.5}, 14)
	served := func() []string {
		data, err := cache.GetTile(context.Background(), tile)
		if err != nil {
			t.Fatal(err)
		}
		layers, err := mvt.Unmarshal(data)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, l := range layers {
			if l.Name == "trails" {
				for _, f := range l.Features {
					ids = append(ids, fmt.Sprint(f.Properties["id"]))
				}
			}
		}
		slices.Sort(ids)
		return ids
	}
	if ids := served(); !slices.Equal(ids, []string{draftTrailID, riddenTrailID}) {
		t.Fatalf("before delete, tile serves %v", ids)
	}

	// The ridden trail carries the fixture rating, so this cascades.
	trail, err := app.FindRecordById("trails", riddenTrailID)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Delete(trail); err != nil {
		t.Fatal(err)
	}
	waitForQueuesToDrain(t, orchestration)

	if ids := served(); !slices.Equal(ids, []string{draftTrailID}) {
		t.Errorf("after delete, tile serves %v; want only the remaining trail", ids)
	}
	if tiles := indexedTiles(t, g, riddenTrailID); len(tiles) != 0 {
		t.Errorf("deleted trail was re-synced into PostGIS (%d tiles)", len(tiles))
	}
}

// A new rating saved in PocketBase updates the rating average and count that
// the map reads from the served tile.
func TestRatingReachesTheTile(t *testing.T) {
	g := postGIS(t)
	cache := NewMVTService()
	app := newTestApp(t, nil)
	orchestration := NewOrchestrationService(g, NewEngagementService(app), cache, nil, SnapshotConfig{})
	cache.SetTileRequester(orchestration)
	t.Cleanup(orchestration.Stop)
	NewHookManagerService(NewAuthService(nil), orchestration).SetupAllHooks(app)
	if err := orchestration.SyncAllTrails(context.Background(), app); err != nil {
		t.Fatal(err)
	}
	waitForQueuesToDrain(t, orchestration)

	ratings, _ := app.FindCollectionByNameOrId("trail_ratings")
	r := core.NewRecord(ratings)
	r.Set("trail", riddenTrailID)
	r.Set("user", viewerID)
	r.Set("rating", 2)
	if err := app.Save(r); err != nil {
		t.Fatal(err)
	}
	waitForQueuesToDrain(t, orchestration)

	data, _ := cache.GetTile(context.Background(), tileOf(orb.Point{6.6, 46.5}, 14))
	layers, err := mvt.Unmarshal(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range layers {
		for _, f := range l.Features {
			if l.Name == "trails" && f.Properties["id"] == riddenTrailID {
				if f.Properties["rating_count"] != 2.0 || f.Properties["rating_average"] != 3.0 {
					t.Errorf("tile shows %v ratings averaging %v, want 2 averaging 3",
						f.Properties["rating_count"], f.Properties["rating_average"])
				}
				return
			}
		}
	}
	t.Error("rated trail is missing from its tile")
}

// The backend is useless without PostGIS: no tiles, so an empty map. When
// PostGIS is unreachable at startup, building the app must fail, so that the
// process exits (and Docker restarts it) instead of serving on silently
// without tiles. With PostGIS reachable, startup succeeds.
func TestStartupFailsWithoutPostGIS(t *testing.T) {
	app, err := tests.NewTestApp(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer app.Cleanup()

	cfg := &config.Config{Database: sharedPostGISConfig, MBTiles: config.MBTilesConfig{Path: t.TempDir()}}
	cfg.Database.Port = 1 // nothing listens there

	if service, err := NewAppService(cfg, app); err == nil {
		service.Close()
		t.Fatal("app started without PostGIS; want a startup error")
	}

	cfg.Database = sharedPostGISConfig
	service, err := NewAppService(cfg, app)
	if err != nil {
		t.Fatalf("app failed to start with PostGIS reachable: %v", err)
	}
	service.Close()
}
