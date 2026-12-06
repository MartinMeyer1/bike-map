//go:build integration

// What the map must keep showing whatever renders the tiles: these tests only
// go through the MVTGenerator interface and decode the tiles it returns, so
// they pin the current PostGIS output and hold any replacement to it. Helpers
// (trailOn, decodedTile, tileOf...) live in postgis_integration_test.go.

package services

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"bike-map/entities"
	"bike-map/utils"

	"github.com/paulmach/orb"
	"github.com/paulmach/orb/geo"
	"github.com/paulmach/orb/maptile"
	"github.com/paulmach/orb/maptile/tilecover"
)

// newGenerator hands a test an empty tile generator; the one line to change
// when the generator does.
var newGenerator = postGIS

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

// The centre of the z14 tile above Lausanne: a track drawn around it fits
// in that tile and therefore in its parent at every lower zoom.
var z14Centre = maptile.At(orb.Point{6.64, 46.55}, 14).Center()

// zigzagTrack is 21 points every 0.0005° of longitude around z14Centre, odd
// points `amplitude` degrees south of the even ones.
func zigzagTrack(amplitude float64) []orb.Point {
	var track []orb.Point
	for i := 0; i <= 20; i++ {
		lat := z14Centre.Lat()
		if i%2 == 1 {
			lat -= amplitude
		}
		track = append(track, orb.Point{z14Centre.Lon() + 0.0005*float64(i-10), lat})
	}
	return track
}

// The index must hold exactly the tiles the line passes through, at every
// zoom: a missing tile leaves a gap in the line (and is never refreshed when
// the trail changes), so between two GPX points too, not only under them. And
// each of those tiles draws the trail. Expected tiles come from orb's
// tilecover, independently of the generator.
func TestEveryTileTheLineCrossesIsIndexedAndDrawsIt(t *testing.T) {
	g := newGenerator(t)
	if err := g.CreateTrail(context.Background(), trailOn(t, "lausanne", lausanneTrack)); err != nil {
		t.Fatal(err)
	}
	indexed := indexedTiles(t, g, "lausanne")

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

// Every property value the frontend reads off the line, not just its name.
// distance_m has its own test; created_at and updated_at are left out on
// purpose: their format may change with the renderer.
func TestTilePropertyValues(t *testing.T) {
	g := newGenerator(t)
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
	props := decodedTile(t, g, tileOf(lausanneTrack[0], 14))["trails"][0].props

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
	if props["created_at"] == "" || props["created_at"] == nil {
		t.Errorf("created_at is empty")
	}
}

// A GPX without elevations still renders: gain and loss read 0 and the
// elevation extremes are left out (the frontend shows no profile), rather
// than the tile failing or claiming the trail sits at 0 m.
func TestTrailWithoutElevationStillRenders(t *testing.T) {
	g := newGenerator(t)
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

	trails := decodedTile(t, g, tileOf(lausanneTrack[0], 14))["trails"]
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
// PostGIS fails the corner case (the start lands in up to 3 tiles at z13–17).
func TestEachMarkerIsInExactlyOneTile(t *testing.T) {
	corner := maptile.At(orb.Point{6.64, 46.55}, 14).Bound().Min
	for name, track := range map[string][]orb.Point{
		"mid-tile":         lausanneTrack,
		"on a tile corner": {corner, {corner.Lon() + 0.003, corner.Lat() - 0.002}, {corner.Lon() + 0.006, corner.Lat() - 0.003}},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGenerator(t)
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
// it. PostGIS measures it in Web Mercator, which stretches lengths by
// 1/cos(latitude): ~45% too long in Switzerland.
func TestDistanceIsTheLengthOnTheGround(t *testing.T) {
	g := newGenerator(t)
	if err := g.CreateTrail(context.Background(), trailOn(t, "lausanne", lausanneTrack)); err != nil {
		t.Fatal(err)
	}
	props := decodedTile(t, g, tileOf(lausanneTrack[0], 14))["trails"][0].props

	want := geo.LengthHaversine(orb.LineString(lausanneTrack))
	if got := asFloat(t, props, "distance_m"); math.Abs(got-want) > 1 {
		t.Errorf("distance_m = %.0f m, want %.0f m (%.0f%% off)", got, want, (got/want-1)*100)
	}
}

// At full detail a line crossing a tile seam is drawn a little past the edge
// of each tile, so the two halves join without a gap or a cap at the seam.
func TestLineIsDrawnPastTheSeamAtFullDetail(t *testing.T) {
	g := newGenerator(t)
	west := maptile.At(orb.Point{6.64, 46.55}, 14)
	seam := west.Bound().Right()
	track := []orb.Point{{seam - 0.003, 46.551}, {seam - 0.001, 46.5505}, {seam + 0.001, 46.5502}, {seam + 0.003, 46.5498}}
	if err := g.CreateTrail(context.Background(), trailOn(t, "crossing", track)); err != nil {
		t.Fatal(err)
	}

	east := maptile.New(west.X+1, west.Y, 14)
	for _, tile := range []maptile.Tile{west, east} {
		trails := decodedTile(t, g, entities.TileCoordinates{Z: 14, X: int(tile.X), Y: int(tile.Y)})["trails"]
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

// Each zoom draws the trail with its simplification tolerance (degrees):
// 0.01 up to z6, 0.001 at z7–8, 0.0005 at z9–11, none from z12. Two zigzags
// tell the bands apart: one whose wiggles (0.0007° off the start–end line)
// survive 0.0005 but not 0.001, and one (0.0002°) that only full detail keeps.
// A shifted band shows up as a trail suddenly straightened or wiggling when
// zooming in.
func TestEachZoomDrawsTheTrailWithItsSimplification(t *testing.T) {
	cases := []struct {
		amplitude   float64
		wigglesFrom int // first zoom keeping the wiggles; below it, a straight line
	}{
		{amplitude: 0.0002, wigglesFrom: 12},
		{amplitude: 0.0007, wigglesFrom: 9},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprint(tc.amplitude), func(t *testing.T) {
			g := newGenerator(t)
			track := zigzagTrack(tc.amplitude)
			if err := g.CreateTrail(context.Background(), trailOn(t, "zigzag", track)); err != nil {
				t.Fatal(err)
			}
			for z := g.GetMinZoom(); z <= 14; z++ {
				trails := decodedTile(t, g, tileOf(z14Centre, z))["trails"]
				if len(trails) != 1 {
					t.Fatalf("z%d draws %v, want the trail", z, idsIn(trails, "id"))
				}
				n := len(trails[0].geom.(orb.LineString))
				switch {
				case z >= 12 && n != len(track):
					t.Errorf("z%d draws %d vertices, want all %d GPX points", z, n, len(track))
				case z < tc.wigglesFrom && n != 2:
					t.Errorf("z%d draws %d vertices, want a straight line", z, n)
				case z >= tc.wigglesFrom && n < len(track)-4:
					t.Errorf("z%d draws %d vertices, want the wiggles kept", z, n)
				}
			}
		})
	}
}

// Updating a trail in place (new name and level, same GPX) replaces what its
// tiles carry, on the line and on the markers, without leaving the old
// version alongside.
func TestUpdatedTrailReplacesItsFeatures(t *testing.T) {
	g := newGenerator(t)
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
	for _, f := range decodedTile(t, g, tileOf(lausanneTrack[0], 14))["trail_endpoints"] {
		if f.props["role"] == "start" {
			if d := geo.Distance(f.geom.(orb.Point), lausanneTrack[0]); d > 2 {
				t.Errorf("start marker %.1f m from the GPX start", d)
			}
		}
	}
}
