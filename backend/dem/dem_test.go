package dem

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"bike-map/pmtiles"

	"github.com/paulmach/orb"
)

// The fixtures are real z12 tiles of Mapterhorn's planet.pmtiles:
// testdata/zermatt.webp is tile 2136/1456 (Zermatt and the peaks around it),
// testdata/leman.webp is tile 2123/1449, all Lake Geneva at 372 m.

// serveArchive serves a z12 archive of the given tiles, as Mapterhorn
// would, and counts the requests it gets.
func serveArchive(t *testing.T, tiles map[uint64][]byte) (url string, requests *atomic.Int32) {
	t.Helper()
	archive, err := pmtiles.Build(tiles, Zoom, Zoom)
	if err != nil {
		t.Fatal(err)
	}
	requests = &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(archive))
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/planet.pmtiles", requests
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestElevationsOfRealMapterhornTiles guarantees points are looked up in the
// right tile, at the right pixel, and decoded as terrarium: known heights
// come out of real tiles, in the order of the points.
func TestElevationsOfRealMapterhornTiles(t *testing.T) {
	url, _ := serveArchive(t, map[uint64][]byte{
		pmtiles.TileID(Zoom, 2136, 1456): fixture(t, "zermatt.webp"),
		pmtiles.TileID(Zoom, 2123, 1449): fixture(t, "leman.webp"),
	})
	src := Source{Client: http.DefaultClient, URL: url}

	points := []orb.Point{
		{7.7491, 46.0207}, // Zermatt, the church square: 1608 m
		{6.6300, 46.4800}, // Lake Geneva: 372 m
	}
	got, err := src.Elevations(context.Background(), points)
	if err != nil {
		t.Fatal(err)
	}
	want := []float64{1608, 372}
	tolerance := []float64{15, 0} // a z12 pixel is 13 m wide here
	if len(got) != len(want) {
		t.Fatalf("got %d elevations for %d points", len(got), len(points))
	}
	for i := range want {
		if math.Abs(got[i]-want[i]) > tolerance[i] {
			t.Errorf("point %v: %.1f m, want %.0f ± %.0f", points[i], got[i], want[i], tolerance[i])
		}
	}
}

// TestElevationsFailWhenATileIsMissing guarantees a point the archive does
// not cover is an error, never an elevation of 0 or of another place.
func TestElevationsFailWhenATileIsMissing(t *testing.T) {
	url, _ := serveArchive(t, map[uint64][]byte{
		pmtiles.TileID(Zoom, 2123, 1449): fixture(t, "leman.webp"),
	})
	src := Source{Client: http.DefaultClient, URL: url}
	if _, err := src.Elevations(context.Background(), []orb.Point{{6.63, 46.48}, {7.7491, 46.0207}}); err == nil {
		t.Error("no error for a point outside the archive")
	}
}

// TestElevationsRefuseBadInputBeforeDownloading guarantees points that are
// not on the map, and tracks spread over too many tiles, are refused
// before any request: a huge GPX must not make the server pull hundreds of
// tiles into memory.
func TestElevationsRefuseBadInputBeforeDownloading(t *testing.T) {
	url, requests := serveArchive(t, map[uint64][]byte{
		pmtiles.TileID(Zoom, 2123, 1449): fixture(t, "leman.webp"),
	})
	src := Source{Client: http.DefaultClient, URL: url}

	var spread []orb.Point
	for i := 0; i <= MaxTiles; i++ {
		spread = append(spread, orb.Point{6 + float64(i)*0.1, 46})
	}
	for name, points := range map[string][]orb.Point{
		"no point":       nil,
		"NaN":            {{math.NaN(), 46}},
		"past the poles": {{6.63, 89}},
		"off the world":  {{181, 46}},
		"too many tiles": spread,
	} {
		if _, err := src.Elevations(context.Background(), points); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("%d requests to the archive, want none", n)
	}
}

// paint makes a terrarium tile whose elevation is f(column, row) at each pixel.
func paint(f func(col, row int) float64) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, 512, 512))
	for row := range 512 {
		for col := range 512 {
			v := f(col, row) + 32768
			img.SetNRGBA(col, row, color.NRGBA{
				R: uint8(int(v) / 256), G: uint8(int(v) % 256), B: uint8((v - math.Floor(v)) * 256), A: 255,
			})
		}
	}
	return img
}

// TestElevationAtInterpolatesBetweenPixelCentres guarantees the value of a
// pixel is at its centre, values between centres are interpolated (a plane
// comes out exact), and the edges of the tile hold the edge pixels' value.
func TestElevationAtInterpolatesBetweenPixelCentres(t *testing.T) {
	img := paint(func(col, row int) float64 { return 1000 + 2*float64(col) - 0.5*float64(row) })
	for _, c := range []struct{ x, y, want float64 }{
		{10.5, 20.5, 1000 + 20 - 10},         // the centre of pixel 10,20
		{11, 21, 1000 + 21 - 10.25},          // between four centres
		{300.25, 7.75, 1000 + 599.5 - 3.625}, // anywhere inside
		{0, 0, 1000},                         // the corner: pixel 0,0
		{512, 512, 1000 + 1022 - 255.5},      // the far corner: pixel 511,511
	} {
		if got := elevationAt(img, c.x, c.y); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("at %v,%v: %v, want %v", c.x, c.y, got, c.want)
		}
	}
}

// TestPixelOfAPoint guarantees the tile and pixel of a point: a tile's
// north-west corner is its pixel 0,0, and y grows southwards.
func TestPixelOfAPoint(t *testing.T) {
	// North-west corner of tile 2136/1456 at z12.
	n := math.Pi - 2*math.Pi*1456/4096
	lat := 180 / math.Pi * math.Atan(math.Sinh(n))
	lon := 2136.0/4096*360 - 180

	x, y, px, py := pixel(orb.Point{lon + 1e-9, lat - 1e-9}) // inside, by rounding
	if x != 2136 || y != 1456 || px < 0 || px > 1e-3 || py < 0 || py > 1e-3 {
		t.Errorf("corner: tile %d/%d pixel %v,%v, want 2136/1456 pixel 0,0", x, y, px, py)
	}
	_, y, _, py = pixel(orb.Point{lon + 1e-4, lat - 1e-4})
	if y != 1456 || py <= 0 {
		t.Errorf("just south-east of the corner: tile row %d pixel row %v, want 1456 and > 0", y, py)
	}
}
