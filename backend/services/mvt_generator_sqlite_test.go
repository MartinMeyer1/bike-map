// Tests of the tile generator against a real SQLite file, decoding the tiles
// it serves. They cover what a mock cannot: which tiles a trail is indexed on,
// where and how simplified the tile draws it, which properties the frontend
// gets, and that deleted or moved trails leave no ghost behind, up to the full
// chain from a PocketBase change to the tile a client is served. Most were
// first written against PostGIS, which the generator had to match.

package services

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"testing"
	"time"

	"bike-map/entities"
	"bike-map/utils"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/paulmach/orb"
	"github.com/paulmach/orb/encoding/mvt"
	"github.com/paulmach/orb/geo"
	"github.com/paulmach/orb/maptile"
	"github.com/paulmach/orb/maptile/tilecover"
)

// tileDB hands a test its own empty tile database.
func tileDB(t *testing.T) *MVTGeneratorSQLite {
	t.Helper()
	g, err := NewMVTGeneratorSQLite(filepath.Join(t.TempDir(), "trails_geo.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.Close() })
	return g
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

func indexedTiles(t *testing.T, g *MVTGeneratorSQLite, id string) []entities.TileCoordinates {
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

// decodedTile renders a tile through GetTile and decodes it back to
// WGS84 features, keyed by layer name.
func decodedTile(t *testing.T, g *MVTGeneratorSQLite, c entities.TileCoordinates) map[string][]*mvtFeature {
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

// A rendered tile, decoded back to coordinates, draws the trail line and its
// start/end markers within 2 m of the GPX points.
func TestTileDrawsTheTrailWhereTheGPXSaysItIs(t *testing.T) {
	g := tileDB(t)
	if err := g.CreateTrail(context.Background(), trailOn(t, "lausanne", lausanneTrack)); err != nil {
		t.Fatal(err)
	}

	start, end := lausanneTrack[0], lausanneTrack[len(lausanneTrack)-1]
	layers := decodedTile(t, g, tileOf(start, 12))

	trails := layers["trails"]
	if len(trails) != 1 || trails[0].props["id"] != "lausanne" {
		t.Fatalf("trails layer = %v, want the one trail", idsIn(trails, "id"))
	}
	// At z12 a tile unit is ~1.6 m on the ground, so snapping moves a vertex
	// by 1.2 m at most: decoded vertices must land on the GPX.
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

// Every layer says it follows the vector tile spec v2, as its geometry does:
// MapLibre warns in the console for each layer of another version.
func TestTileLayersAreSpecV2(t *testing.T) {
	g := tileDB(t)
	if err := g.CreateTrail(context.Background(), trailOn(t, "lausanne", lausanneTrack)); err != nil {
		t.Fatal(err)
	}
	data, err := g.GetTile(context.Background(), tileOf(lausanneTrack[0], 12))
	if err != nil {
		t.Fatal(err)
	}
	layers, err := mvt.Unmarshal(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(layers) != 2 {
		t.Fatalf("tile has %d layers, want trails and trail_endpoints", len(layers))
	}
	for _, l := range layers {
		if l.Version != 2 {
			t.Errorf("layer %q has version %d, want 2", l.Name, l.Version)
		}
	}
}

// findTrailById in the frontend relies on this: whichever tile a start or end
// marker lands in also carries the full trail line.
func TestEveryTileWithAMarkerAlsoHasItsLine(t *testing.T) {
	g := tileDB(t)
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
func TestDeletedTrailLeavesNoTraceInTheTileDB(t *testing.T) {
	g := tileDB(t)
	ctx := context.Background()
	_ = g.CreateTrail(ctx, trailOn(t, "gone", lausanneTrack))
	_ = g.CreateTrail(ctx, trailOn(t, "kept", lausanneTrack))
	tile := tileOf(lausanneTrack[0], 12)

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
func TestMovedTrailLeavesItsOldTilesInTheTileDB(t *testing.T) {
	g := tileDB(t)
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
	if ids := idsIn(decodedTile(t, g, tileOf(lausanneTrack[0], 12))["trails"], "id"); len(ids) != 0 {
		t.Errorf("old tile still draws %v", ids)
	}
	if ids := idsIn(decodedTile(t, g, tileOf(zermattTrack[0], 12))["trails"], "id"); !slices.Equal(ids, []string{"moving"}) {
		t.Errorf("new tile draws %v, want [moving]", ids)
	}
}

// A trail without tags reaches the generator as JSON null (PocketBase's value for an
// empty JSON field). Rendering it must not fail, or every tile it crosses fails
// with it and all the other trails on those tiles disappear from the map.
func TestTrailWithoutTagsDoesNotBreakItsTiles(t *testing.T) {
	g := tileDB(t)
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
	g := tileDB(t)
	cache := NewMVTService()
	app := newTestApp(t, nil)
	orchestration := NewOrchestrationService(g, NewEngagementService(app), cache, nil, SnapshotConfig{})
	cache.SetTileRequester(orchestration)
	t.Cleanup(orchestration.Stop)
	NewHookManagerService(NewAuthService(nil), orchestration, nil).SetupAllHooks(app)

	// Fixtures were saved before the hooks existed: sync them like startup does.
	if err := orchestration.SyncAllTrails(context.Background(), app); err != nil {
		t.Fatal(err)
	}
	waitForQueuesToDrain(t, orchestration)

	// The fixture GPX starts at 46.5, 6.6.
	tile := tileOf(orb.Point{6.6, 46.5}, 12)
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
		t.Errorf("deleted trail was re-synced into the tile database (%d tiles)", len(tiles))
	}
}

// A new rating saved in PocketBase updates the rating average and count that
// the map reads from the served tile.
func TestRatingReachesTheTile(t *testing.T) {
	g := tileDB(t)
	cache := NewMVTService()
	app := newTestApp(t, nil)
	orchestration := NewOrchestrationService(g, NewEngagementService(app), cache, nil, SnapshotConfig{})
	cache.SetTileRequester(orchestration)
	t.Cleanup(orchestration.Stop)
	NewHookManagerService(NewAuthService(nil), orchestration, nil).SetupAllHooks(app)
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

	data, _ := cache.GetTile(context.Background(), tileOf(orb.Point{6.6, 46.5}, 12))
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

// A tile without trails is empty, which the cache stores as TileEmpty and the
// handler serves as a cacheable empty tile.
func TestTileWithoutTrailsIsEmpty(t *testing.T) {
	g := tileDB(t)
	if err := g.CreateTrail(context.Background(), trailOn(t, "zermatt", zermattTrack)); err != nil {
		t.Fatal(err)
	}
	data, err := g.GetTile(context.Background(), tileOf(lausanneTrack[0], 12))
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 0 {
		t.Errorf("tile without trails is %d bytes, want empty", len(data))
	}
}

// asFloat reads a numeric tile property whatever MVT value type encoded it:
// the frontend only ever sees a JS number.
func asFloat(t *testing.T, props map[string]any, key string) float64 {
	t.Helper()
	switch v := props[key].(type) {
	case float64:
		return v
	case float32:
		return float64(v)
	case int64:
		return float64(v)
	case uint64:
		return float64(v)
	}
	t.Fatalf("property %s = %#v, want a number", key, props[key])
	return 0
}

// The centre of the z12 tile above Lausanne: a track drawn around it fits
// in that tile and therefore in its parent at every lower zoom.
var z12Centre = maptile.At(orb.Point{6.64, 46.55}, 12).Center()

// zigzagTrack is 21 points every 0.0005° of longitude around z12Centre, odd
// points `amplitude` degrees south of the even ones. Up to 0.011° it fits in
// the z12 tile, and so in its parent at every lower zoom.
func zigzagTrack(amplitude float64) []orb.Point {
	var track []orb.Point
	for i := 0; i <= 20; i++ {
		lat := z12Centre.Lat() + amplitude/2
		if i%2 == 1 {
			lat -= amplitude
		}
		track = append(track, orb.Point{z12Centre.Lon() + 0.0005*float64(i-10), lat})
	}
	return track
}

// The index must hold exactly the tiles the line passes through, at every
// zoom served, and none outside: a missing tile leaves a gap in the line (and
// is never refreshed when the trail changes), so between two GPX points too,
// not only under them. And
// each of those tiles draws the trail. Expected tiles come from orb's
// tilecover, independently of the generator.
func TestEveryTileTheLineCrossesIsIndexedAndDrawsIt(t *testing.T) {
	g := tileDB(t)
	if err := g.CreateTrail(context.Background(), trailOn(t, "lausanne", lausanneTrack)); err != nil {
		t.Fatal(err)
	}
	indexed := indexedTiles(t, g, "lausanne")

	for _, c := range indexed {
		if c.Z < g.GetMinZoom() || c.Z > g.GetMaxZoom() {
			t.Errorf("tile %v is indexed outside the served zooms", c)
		}
	}
	for z := g.GetMinZoom(); z <= g.GetMaxZoom(); z++ {
		var want, got []entities.TileCoordinates
		for tile := range tilecover.LineString(lausanneTrack, maptile.Zoom(z)) {
			want = append(want, entities.TileCoordinates{Z: z, X: int(tile.X), Y: int(tile.Y)})
		}
		for _, c := range indexed {
			if c.Z == z {
				got = append(got, c)
			}
		}
		less := func(a, b entities.TileCoordinates) int { return (a.X-b.X)*1<<20 + (a.Y - b.Y) }
		slices.SortFunc(want, less)
		slices.SortFunc(got, less)
		if !slices.Equal(got, want) {
			t.Errorf("z%d: indexed %v, the line crosses %v", z, got, want)
		}
		for _, c := range want {
			if ids := idsIn(decodedTile(t, g, c)["trails"], "id"); !slices.Equal(ids, []string{"lausanne"}) {
				t.Errorf("tile %v draws %v, want [lausanne]", c, ids)
			}
		}
	}
}

// The frontend source (TrailsLayer.tsx) requests tiles from SOURCE_MIN_ZOOM
// to SOURCE_MAX_ZOOM and overzooms the last one: those must be the zooms the
// backend serves, and SOURCE_MAX_ZOOM the first one at full detail, or the
// map shows simplified trails up close, or tiles nobody requests get rendered.
func TestServedZoomsMatchTheFrontendSource(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "frontend", "src", "components", "TrailsLayer.tsx"))
	if err != nil {
		t.Fatal(err)
	}
	zoom := func(name string) int {
		m := regexp.MustCompile(`const ` + name + ` = (\d+);`).FindSubmatch(src)
		if m == nil {
			t.Fatalf("%s not found in TrailsLayer.tsx", name)
		}
		z, _ := strconv.Atoi(string(m[1]))
		return z
	}
	minZoom, maxZoom := zoom("SOURCE_MIN_ZOOM"), zoom("SOURCE_MAX_ZOOM")

	g, cache := tileDB(t), NewMVTService()
	if g.GetMinZoom() != minZoom || g.GetMaxZoom() != maxZoom || cache.GetMinZoom() != minZoom || cache.GetMaxZoom() != maxZoom {
		t.Errorf("frontend z%d–%d, generator z%d–%d, cache z%d–%d", minZoom, maxZoom,
			g.GetMinZoom(), g.GetMaxZoom(), cache.GetMinZoom(), cache.GetMaxZoom())
	}
	if simplificationTolerance(maxZoom) != 0 || simplificationTolerance(maxZoom-1) == 0 {
		t.Errorf("z%d is not the first zoom at full detail", maxZoom)
	}
}

// Every property value the frontend reads off the line, not just its name.
// distance_m has its own test; created_at and updated_at are only checked
// to be set.
func TestTilePropertyValues(t *testing.T) {
	g := tileDB(t)
	trail := trailOn(t, "proposal", lausanneTrack)
	trail.Name = "Descente de l'Écluse"
	trail.Description = "Racines après la ferme"
	trail.Level = "S3"
	trail.OwnerID = "owner123"
	trail.GPXFile = "descente_abc.gpx"
	trail.RatingAvg, trail.RatingCount, trail.CommentCount = 3.5, 4, 7
	trail.Ridden = false
	if err := g.CreateTrail(context.Background(), trail); err != nil {
		t.Fatal(err)
	}
	props := decodedTile(t, g, tileOf(lausanneTrack[0], 12))["trails"][0].props

	start, end := lausanneTrack[0], lausanneTrack[len(lausanneTrack)-1]
	bound := orb.LineString(lausanneTrack).Bound()
	for key, want := range map[string]any{
		"id": "proposal", "name": "Descente de l'Écluse", "description": "Racines après la ferme",
		"level": "S3", "tags": "flow,roots", "owner_id": "owner123", "gpx_file": "descente_abc.gpx",
		"ridden": false,
	} {
		if props[key] != want {
			t.Errorf("%s = %#v, want %#v", key, props[key], want)
		}
	}
	// gpxOf gives the points elevations 900, 850, 800, 750.
	for key, want := range map[string]float64{
		"start_lng": start.Lon(), "start_lat": start.Lat(), "end_lng": end.Lon(), "end_lat": end.Lat(),
		"bbox_west": bound.Left(), "bbox_south": bound.Bottom(), "bbox_east": bound.Right(), "bbox_north": bound.Top(),
		"elevation_gain_meters": 0, "elevation_loss_meters": 150,
		"min_elevation_meters": 750, "max_elevation_meters": 900,
		"elevation_start_meters": 900, "elevation_end_meters": 750,
		"rating_average": 3.5, "rating_count": 4, "comment_count": 7,
	} {
		if got := asFloat(t, props, key); math.Abs(got-want) > 1e-6 {
			t.Errorf("%s = %v, want %v", key, got, want)
		}
	}
	for _, key := range []string{"created_at", "updated_at"} {
		if props[key] == "" || props[key] == nil {
			t.Errorf("%s is empty", key)
		}
	}
}

// A GPX without elevations still renders: gain and loss read 0 and the
// elevation extremes are left out (the frontend shows no profile), rather
// than the tile failing or claiming the trail sits at 0 m.
func TestTrailWithoutElevationStillRenders(t *testing.T) {
	g := tileDB(t)
	gpx := `<gpx><trk><trkseg>`
	for _, p := range lausanneTrack {
		gpx += fmt.Sprintf(`<trkpt lat="%f" lon="%f"></trkpt>`, p.Lat(), p.Lon())
	}
	parsed, err := utils.ParseGPXFile([]byte(gpx + `</trkseg></trk></gpx>`))
	if err != nil {
		t.Fatal(err)
	}
	elevation, _ := json.Marshal(parsed.ElevationData)
	trail := trailOn(t, "flat", lausanneTrack)
	trail.LineStringWKT, trail.ElevationJSON = parsed.LineStringWKT, string(elevation)
	if err := g.CreateTrail(context.Background(), trail); err != nil {
		t.Fatal(err)
	}

	trails := decodedTile(t, g, tileOf(lausanneTrack[0], 12))["trails"]
	if len(trails) != 1 {
		t.Fatalf("tile draws %v, want the trail", idsIn(trails, "id"))
	}
	props := trails[0].props
	if asFloat(t, props, "elevation_gain_meters") != 0 || asFloat(t, props, "elevation_loss_meters") != 0 {
		t.Errorf("gain/loss = %v/%v, want 0/0", props["elevation_gain_meters"], props["elevation_loss_meters"])
	}
	for _, key := range []string{"min_elevation_meters", "max_elevation_meters", "elevation_start_meters", "elevation_end_meters"} {
		if v, ok := props[key]; ok {
			t.Errorf("%s = %v, want it left out", key, v)
		}
	}
}

// At every zoom, a trail has exactly one start and one end marker across all
// of its tiles, each carrying what the symbol layer reads (trail_id, level,
// role), even when the start lies on a tile corner: a marker drawn twice
// collides with itself, a missing one leaves the trail without its start.
// PostGIS drew such a start in up to 3 tiles.
func TestEachMarkerIsInExactlyOneTile(t *testing.T) {
	corner := maptile.At(orb.Point{6.64, 46.55}, 12).Bound().Min
	for name, track := range map[string][]orb.Point{
		"mid-tile":         lausanneTrack,
		"on a tile corner": {corner, {corner.Lon() + 0.003, corner.Lat() - 0.002}, {corner.Lon() + 0.006, corner.Lat() - 0.003}},
	} {
		t.Run(name, func(t *testing.T) {
			g := tileDB(t)
			if err := g.CreateTrail(context.Background(), trailOn(t, "marked", track)); err != nil {
				t.Fatal(err)
			}
			tiles := indexedTiles(t, g, "marked")
			for z := g.GetMinZoom(); z <= g.GetMaxZoom(); z++ {
				roles := map[string]int{}
				for _, c := range tiles {
					if c.Z != z {
						continue
					}
					for _, f := range decodedTile(t, g, c)["trail_endpoints"] {
						if f.props["trail_id"] != "marked" || f.props["level"] != "S2" {
							t.Errorf("z%d marker props = %v", z, f.props)
						}
						roles[fmt.Sprint(f.props["role"])]++
					}
				}
				if roles["start"] != 1 || roles["end"] != 1 || len(roles) != 2 {
					t.Errorf("z%d: markers %v, want one start and one end", z, roles)
				}
			}
		})
	}
}

// distance_m is the trail's length on the ground, as the GPX points measure
// it. PostGIS measured it in Web Mercator, which stretches lengths by
// 1/cos(latitude): ~45% too long in Switzerland.
func TestDistanceIsTheLengthOnTheGround(t *testing.T) {
	g := tileDB(t)
	if err := g.CreateTrail(context.Background(), trailOn(t, "lausanne", lausanneTrack)); err != nil {
		t.Fatal(err)
	}
	props := decodedTile(t, g, tileOf(lausanneTrack[0], 12))["trails"][0].props

	want := geo.LengthHaversine(orb.LineString(lausanneTrack))
	if got := asFloat(t, props, "distance_m"); math.Abs(got-want) > 1 {
		t.Errorf("distance_m = %.0f m, want %.0f m (%.0f%% off)", got, want, (got/want-1)*100)
	}
}

// At full detail (z12) a line crossing a tile seam is drawn a little past the edge
// of each tile, so the two halves join without a gap or a cap at the seam.
func TestLineIsDrawnPastTheSeamAtFullDetail(t *testing.T) {
	g := tileDB(t)
	west := maptile.At(orb.Point{6.64, 46.55}, 12)
	seam := west.Bound().Right()
	track := []orb.Point{{seam - 0.003, 46.551}, {seam - 0.001, 46.5505}, {seam + 0.001, 46.5502}, {seam + 0.003, 46.5498}}
	if err := g.CreateTrail(context.Background(), trailOn(t, "crossing", track)); err != nil {
		t.Fatal(err)
	}

	east := maptile.New(west.X+1, west.Y, 12)
	for _, tile := range []maptile.Tile{west, east} {
		trails := decodedTile(t, g, entities.TileCoordinates{Z: 12, X: int(tile.X), Y: int(tile.Y)})["trails"]
		if len(trails) != 1 {
			t.Fatalf("tile %v draws %v, want the trail", tile, idsIn(trails, "id"))
		}
		line := trails[0].geom.(orb.LineString)
		lons := []float64{line[0].Lon(), line[len(line)-1].Lon()}
		// Past the seam: west of it for the east tile, east of it for the west one.
		if (tile == west && slices.Max(lons) <= seam) || (tile == east && slices.Min(lons) >= seam) {
			t.Errorf("tile %v stops the line at the seam (ends at lon %v, seam %v)", tile, lons, seam)
		}
	}
}

// Each zoom draws the trail with the same Douglas-Peucker tolerance as
// PostGIS did (degrees): 0.01 up to z6, 0.001 at z7–8, 0.0005 at z9–11, none
// from z12. For each tolerance, a zigzag whose wiggles (`amplitude` off the
// start–end line) are 10% under it must be drawn straight, one 10% over it
// must keep its wiggles; from z12 every GPX point is drawn. A shifted band or
// a changed tolerance shows up as trails suddenly straightened or wiggling
// when zooming.
func TestEachZoomDrawsTheTrailWithItsSimplification(t *testing.T) {
	tolerance := func(z int) float64 {
		switch {
		case z >= 12:
			return 0
		case z >= 9:
			return 0.0005
		case z >= 7:
			return 0.001
		}
		return 0.01
	}
	for _, amplitude := range []float64{0.0001, 0.00045, 0.00055, 0.0009, 0.0011, 0.009, 0.011} {
		t.Run(fmt.Sprint(amplitude), func(t *testing.T) {
			g := tileDB(t)
			track := zigzagTrack(amplitude)
			if err := g.CreateTrail(context.Background(), trailOn(t, "zigzag", track)); err != nil {
				t.Fatal(err)
			}
			for z := g.GetMinZoom(); z <= g.GetMaxZoom(); z++ {
				trails := decodedTile(t, g, tileOf(z12Centre, z))["trails"]
				if len(trails) != 1 {
					t.Fatalf("z%d draws %v, want the trail", z, idsIn(trails, "id"))
				}
				n := len(trails[0].geom.(orb.LineString))
				switch tol := tolerance(z); {
				case tol == 0 && n != len(track):
					t.Errorf("z%d draws %d vertices, want all %d GPX points", z, n, len(track))
				case amplitude < tol && n != 2:
					t.Errorf("z%d draws %d vertices, want a straight line (tolerance %v)", z, n, tol)
				case amplitude > tol && n <= 2:
					t.Errorf("z%d draws a straight line, want the wiggles kept (tolerance %v)", z, tol)
				}
			}
		})
	}
}

// Updating a trail in place (new name and level, same GPX) replaces what its
// tiles carry, on the line and on the markers, without leaving the old
// version alongside.
func TestUpdatedTrailReplacesItsFeatures(t *testing.T) {
	g := tileDB(t)
	ctx := context.Background()
	trail := trailOn(t, "renamed", lausanneTrack)
	if err := g.CreateTrail(ctx, trail); err != nil {
		t.Fatal(err)
	}
	trail.Name, trail.Level, trail.UpdatedAt = "New name", "S4", time.Now()
	if err := g.UpdateTrail(ctx, trail); err != nil {
		t.Fatal(err)
	}

	for _, z := range []int{6, 14} {
		layers := decodedTile(t, g, tileOf(lausanneTrack[0], z))
		if lines := layers["trails"]; len(lines) != 1 || lines[0].props["name"] != "New name" || lines[0].props["level"] != "S4" {
			t.Errorf("z%d lines = %d, first %v", z, len(lines), lines[0].props)
		}
		for _, f := range layers["trail_endpoints"] {
			if f.props["level"] != "S4" {
				t.Errorf("z%d %v marker still has level %v", z, f.props["role"], f.props["level"])
			}
		}
	}
	// The start marker still sits on the GPX start.
	for _, f := range decodedTile(t, g, tileOf(lausanneTrack[0], 12))["trail_endpoints"] {
		if f.props["role"] == "start" {
			if d := geo.Distance(f.geom.(orb.Point), lausanneTrack[0]); d > 2 {
				t.Errorf("start marker %.1f m from the GPX start", d)
			}
		}
	}
}
