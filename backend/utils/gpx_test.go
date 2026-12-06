// Unit tests for the GPX parser that turns an uploaded file into the line
// the tiles are drawn from and the elevation profile.
package utils

import (
	"math"
	"strings"
	"testing"
)

const twoSegmentTrack = `<?xml version="1.0" encoding="UTF-8"?>
<gpx version="1.1" xmlns="http://www.topografix.com/GPX/1/1">
  <trk><name>Test</name>
    <trkseg>
      <trkpt lat="46.5000" lon="6.6000"><ele>500</ele></trkpt>
      <trkpt lat="46.5010" lon="6.6000"><ele>520</ele></trkpt>
    </trkseg>
    <trkseg>
      <trkpt lat="46.5020" lon="6.6000"><ele>510</ele></trkpt>
    </trkseg>
  </trk>
  <trk><name>Ignored second track</name>
    <trkseg><trkpt lat="0" lon="0"/><trkpt lat="1" lon="1"/></trkseg>
  </trk>
</gpx>`

// A typical file: coordinates come out as WKT in lon/lat order, segments are
// joined, only the first track is used, and gain, loss and the distance-indexed
// elevation profile are computed.
func TestParseGPXFile(t *testing.T) {
	got, err := ParseGPXFile([]byte(twoSegmentTrack))
	if err != nil {
		t.Fatal(err)
	}

	// Lon before lat (WKT is x y), segments joined, only the first track used.
	wantWKT := "LINESTRING(6.600000 46.500000,6.600000 46.501000,6.600000 46.502000)"
	if got.LineStringWKT != wantWKT {
		t.Errorf("WKT = %s\nwant  %s", got.LineStringWKT, wantWKT)
	}

	e := got.ElevationData
	if e.Gain != 20 || e.Loss != 10 {
		t.Errorf("gain/loss = %v/%v, want 20/10", e.Gain, e.Loss)
	}
	if len(e.Profile) != 3 {
		t.Fatalf("profile has %d points, want 3", len(e.Profile))
	}
	// 0.002° of latitude is ~222 m.
	if last := e.Profile[2].Distance; math.Abs(last-222.4) > 1 {
		t.Errorf("profile ends at %.1f m, want ~222.4", last)
	}
}

// A track without <ele> still parses, with zero gain/loss and no profile.
func TestParseGPXFileWithoutElevation(t *testing.T) {
	gpx := `<gpx><trk><trkseg>
		<trkpt lat="46.5" lon="6.6"/><trkpt lat="46.6" lon="6.6"/>
	</trkseg></trk></gpx>`

	got, err := ParseGPXFile([]byte(gpx))
	if err != nil {
		t.Fatal(err)
	}
	if e := got.ElevationData; e.Gain != 0 || e.Loss != 0 || len(e.Profile) != 0 {
		t.Errorf("elevation = %+v, want zero gain/loss and empty profile", e)
	}
}

// Files that hold no track points are errors. The upload hook relies on this
// to refuse trails that could never be drawn.
func TestParseGPXFileRejectsUnusableInput(t *testing.T) {
	cases := map[string]string{
		"not xml":     "this is not a gpx file",
		"no track":    `<gpx><wpt lat="46.5" lon="6.6"/></gpx>`,
		"route only":  `<gpx><rte><rtept lat="46.5" lon="6.6"/><rtept lat="46.6" lon="6.6"/></rte></gpx>`,
		"empty track": `<gpx><trk><trkseg></trkseg></trk></gpx>`,
	}
	for name, gpx := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseGPXFile([]byte(gpx)); err == nil {
				t.Error("want error")
			}
		})
	}
}

// Great-circle distance, checked against known distances.
func TestHaversineDistance(t *testing.T) {
	cases := []struct {
		name                   string
		lat1, lng1, lat2, lng2 float64
		wantMeters, tolerance  float64
	}{
		{"same point", 46.5, 6.6, 46.5, 6.6, 0, 0},
		{"one degree of latitude", 46, 7, 47, 7, 111_195, 10},
		{"Lausanne to Geneva", 46.5197, 6.6323, 46.2044, 6.1432, 51_000, 1_000},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := haversineDistance(c.lat1, c.lng1, c.lat2, c.lng2)
			if math.Abs(got-c.wantMeters) > c.tolerance {
				t.Errorf("got %.0f m, want %.0f ± %.0f", got, c.wantMeters, c.tolerance)
			}
		})
	}
}

// GPX files come straight from user uploads: whatever they contain, parsing
// must either fail cleanly or produce a well-formed LineString.
func FuzzParseGPXFile(f *testing.F) {
	f.Add([]byte(twoSegmentTrack))
	f.Add([]byte(`<gpx><trk><trkseg><trkpt lat="1" lon="2"/></trkseg></trk></gpx>`))
	f.Add([]byte(`<gpx><trk/></gpx>`))

	f.Fuzz(func(t *testing.T, data []byte) {
		got, err := ParseGPXFile(data)
		if err != nil {
			return
		}
		if !strings.HasPrefix(got.LineStringWKT, "LINESTRING(") || !strings.HasSuffix(got.LineStringWKT, ")") {
			t.Fatalf("malformed WKT: %s", got.LineStringWKT)
		}
		if got.ElevationData.Gain < 0 || got.ElevationData.Loss < 0 {
			t.Fatalf("negative gain/loss: %+v", got.ElevationData)
		}
	})
}
