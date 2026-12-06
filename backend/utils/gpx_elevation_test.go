package utils

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"testing"

	"github.com/paulmach/orb"
)

// richGPX has everything a GPX from a watch, an app or an editor may hold
// around its track points; only the elevations of the track points may
// change. Lines end with CRLF in places, on purpose.
const richGPX = "<?xml version=\"1.0\" encoding=\"UTF-8\" standalone=\"no\"?>\r\n" +
	`<!-- exported by a watch -->
<gpx version="1.1" creator="Watch &amp; Co" xmlns="http://www.topografix.com/GPX/1/1"
     xmlns:gpxtpx="http://www.garmin.com/xmlschemas/TrackPointExtension/v1"
     xmlns:ext="urn:other">
  <metadata><name>Col &lt;du&gt; Pillon</name><time>2026-07-01T08:00:00Z</time></metadata>
  <wpt lat="46.1" lon="7.1"><ele>1500</ele><name>Start</name></wpt>
  <rte><rtept lat="46.2" lon="7.2"><ele>1600</ele></rtept></rte>
  <trk>
    <name>Morning ride</name>
    <trkseg>
      <trkpt lat="46.30000" lon="7.30000"><ele>1700.4</ele><time>2026-07-01T08:00:00Z</time></trkpt>` + "\r\n" + `
      <trkpt   lon='7.31'  lat='46.31' ><ele> 1702 </ele>
        <time>2026-07-01T08:00:05Z</time>
        <extensions><gpxtpx:TrackPointExtension><gpxtpx:hr>140</gpxtpx:hr></gpxtpx:TrackPointExtension><ext:ele>9</ext:ele></extensions>
      </trkpt>
      <trkpt lat="46.32" lon="7.32"><time>2026-07-01T08:00:10Z</time></trkpt>
      <trkpt lat="46.33" lon="7.33"/>
      <trkpt lat="46.34" lon="7.34" /><!-- paused -->
      <trkpt lat="46.35" lon="7.35"><ele/></trkpt>
      <trkpt lat="46.36" lon="7.36"><ele><![CDATA[1710]]></ele></trkpt>
    </trkseg>
  </trk>
  <trk><trkseg><trkpt lat="46.4" lon="7.4"><ele>-3</ele></trkpt></trkseg></trk>
</gpx>`

// TestSetTrackElevationsChangesNothingElse guarantees, byte for byte, that
// setting elevations changes the content of the track points' <ele> (or
// adds one first in a point that has none) and appends the mark: names,
// times, extensions, comments, waypoints, routes, quotes, spacing and line
// endings are left as they were.
func TestSetTrackElevationsChangesNothingElse(t *testing.T) {
	elevations := []float64{1111.04, 1222.06, 1333, 1444.5, 1555, 1666, 1777, -0.04}
	got, err := SetTrackElevations([]byte(richGPX), elevations)
	if err != nil {
		t.Fatal(err)
	}

	want := strings.NewReplacer(
		`<ele>1700.4</ele><time>2026-07-01T08:00:00Z`, `<ele>1111.0</ele><time>2026-07-01T08:00:00Z`,
		`<ele> 1702 </ele>`, `<ele>1222.1</ele>`,
		`<trkpt lat="46.32" lon="7.32"><time>`, `<trkpt lat="46.32" lon="7.32"><ele>1333.0</ele><time>`,
		`<trkpt lat="46.33" lon="7.33"/>`, `<trkpt lat="46.33" lon="7.33"><ele>1444.5</ele></trkpt>`,
		`<trkpt lat="46.34" lon="7.34" />`, `<trkpt lat="46.34" lon="7.34" ><ele>1555.0</ele></trkpt>`,
		`<ele/>`, `<ele>1666.0</ele>`,
		`<ele><![CDATA[1710]]></ele>`, `<ele>1777.0</ele>`,
		`<ele>-3</ele>`, `<ele>0.0</ele>`,
	).Replace(richGPX) + "\n" + DEMMark + "\n"
	if string(got) != want {
		t.Errorf("got:\n%s\n\nwant:\n%s", got, want)
	}
}

// TestSetTrackElevationsKeepsThePrefixOfTheGPXNamespace guarantees an
// added <ele> is in the GPX namespace when the file binds it to a prefix.
func TestSetTrackElevationsKeepsThePrefixOfTheGPXNamespace(t *testing.T) {
	in := `<g:gpx xmlns:g="http://www.topografix.com/GPX/1/1"><g:trk><g:trkseg>` +
		`<g:trkpt lat="1" lon="2"><g:ele>5</g:ele></g:trkpt><g:trkpt lat="1" lon="2.1"/><g:trkpt lat="1" lon="2.2"></g:trkpt><g:trkpt lat="1" lon="2.3"><g:ele/></g:trkpt>` +
		`</g:trkseg></g:trk></g:gpx>`
	got, err := SetTrackElevations([]byte(in), []float64{10, 20, 30, 40})
	if err != nil {
		t.Fatal(err)
	}
	want := `<g:gpx xmlns:g="http://www.topografix.com/GPX/1/1"><g:trk><g:trkseg>` +
		`<g:trkpt lat="1" lon="2"><g:ele>10.0</g:ele></g:trkpt><g:trkpt lat="1" lon="2.1"><g:ele>20.0</g:ele></g:trkpt><g:trkpt lat="1" lon="2.2"><g:ele>30.0</g:ele></g:trkpt><g:trkpt lat="1" lon="2.3"><g:ele>40.0</g:ele></g:trkpt>` +
		`</g:trkseg></g:trk></g:gpx>` + "\n" + DEMMark + "\n"
	if string(got) != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestTrackPointsAreReadInOrder guarantees the positions elevations are
// looked up at: every track point of every track, in document order, and
// nothing from waypoints, routes or extensions.
func TestTrackPointsAreReadInOrder(t *testing.T) {
	got, err := TrackPoints([]byte(richGPX))
	if err != nil {
		t.Fatal(err)
	}
	want := []orb.Point{{7.3, 46.3}, {7.31, 46.31}, {7.32, 46.32}, {7.33, 46.33}, {7.34, 46.34}, {7.35, 46.35}, {7.36, 46.36}, {7.4, 46.4}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// TestSetTrackElevationsIsIdempotent guarantees a file corrected twice is
// the file corrected once: the mark is not repeated.
func TestSetTrackElevationsIsIdempotent(t *testing.T) {
	elevations := []float64{1, 2, 3, 4, 5, 6, 7, 8}
	once, err := SetTrackElevations([]byte(richGPX), elevations)
	if err != nil {
		t.Fatal(err)
	}
	if !HasDEMMark(once) || HasDEMMark([]byte(richGPX)) {
		t.Fatal("the mark tells corrected files apart")
	}
	twice, err := SetTrackElevations(once, elevations)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(once, twice) {
		t.Errorf("corrected twice:\n%s\nonce:\n%s", twice, once)
	}
}

// TestSetTrackElevationsRefusesWhatItCannotEditSafely guarantees a file it
// cannot edit without guessing is an error, never a half-edited file.
func TestSetTrackElevationsRefusesWhatItCannotEditSafely(t *testing.T) {
	trk := func(points string) string {
		return `<gpx xmlns="http://www.topografix.com/GPX/1/1"><trk><trkseg>` + points + `</trkseg></trk></gpx>`
	}
	for name, c := range map[string]struct {
		gpx        string
		elevations []float64
	}{
		"fewer elevations than points": {trk(`<trkpt lat="1" lon="2"/><trkpt lat="1" lon="2"/>`), []float64{1}},
		"more elevations than points":  {trk(`<trkpt lat="1" lon="2"/>`), []float64{1, 2}},
		"no track point":               {trk(``), nil},
		"two elevations in a point":    {trk(`<trkpt lat="1" lon="2"><ele>1</ele><ele>2</ele></trkpt>`), []float64{1}},
		"markup in an elevation":       {trk(`<trkpt lat="1" lon="2"><ele>1<!-- m --></ele></trkpt>`), []float64{1}},
		"element in an elevation":      {trk(`<trkpt lat="1" lon="2"><ele><b>1</b></ele></trkpt>`), []float64{1}},
		"point without latitude":       {trk(`<trkpt lon="2"/>`), []float64{1}},
		"point with a bad longitude":   {trk(`<trkpt lat="1" lon="east"/>`), []float64{1}},
		"not well-formed":              {trk(`<trkpt lat="1" lon="2"><ele>1</trkpt>`), []float64{1}},
		"unknown entity":               {trk(`<trkpt lat="1" lon="2"><ele>&nbsp;1</ele></trkpt>`), []float64{1}},
		"NaN elevation":                {trk(`<trkpt lat="1" lon="2"/>`), []float64{math.NaN()}},
		"infinite elevation":           {trk(`<trkpt lat="1" lon="2"/>`), []float64{math.Inf(1)}},
	} {
		if got, err := SetTrackElevations([]byte(c.gpx), c.elevations); err == nil || got != nil {
			t.Errorf("%s: got %q, %v; want no file and an error", name, got, err)
		}
	}
}

// tokensOutsideTrackElevations is the file as an XML parser sees it, minus
// the <ele> elements of track points and the mark: what must not change.
// It walks the tokens on its own, apart from the code under test, and
// matches names as ParseGPXFile does: by local name.
func tokensOutsideTrackElevations(t *testing.T, data []byte) []string {
	t.Helper()
	mark := strings.TrimSuffix(strings.TrimPrefix(DEMMark, "<!--"), "-->")
	d := xml.NewDecoder(bytes.NewReader(data))
	var out, path []string
	inEle := 0 // depth inside a track point's <ele>
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatalf("not XML any more: %v", err)
		}
		switch tok := tok.(type) {
		case xml.StartElement:
			path = append(path, tok.Name.Local)
			if inEle > 0 || strings.Join(path, "/") == "gpx/trk/trkseg/trkpt/ele" {
				inEle++
				continue
			}
		case xml.EndElement:
			path = path[:len(path)-1]
			if inEle > 0 {
				inEle--
				continue
			}
		case xml.Comment:
			if len(path) == 0 && string(tok) == mark {
				continue
			}
		case xml.CharData:
			if len(path) == 0 && len(bytes.TrimSpace(tok)) == 0 {
				continue // spacing around the root, where the mark goes
			}
		}
		if inEle > 0 {
			continue
		}
		out = append(out, fmt.Sprintf("%#v", xml.CopyToken(tok)))
	}
}

// FuzzSetTrackElevations guarantees, for any file, that setting elevations
// either fails and returns nothing, or returns a file an XML parser reads
// exactly as before apart from the track points' elevations, with the same
// track points, holding the elevations given.
func FuzzSetTrackElevations(f *testing.F) {
	f.Add([]byte(richGPX))
	f.Add([]byte(twoSegmentTrack))
	f.Add([]byte(`<g:gpx xmlns:g="http://www.topografix.com/GPX/1/1"><g:trk><g:trkseg><g:trkpt lat="1" lon="2"/></g:trkseg></g:trk></g:gpx>`))
	f.Fuzz(func(t *testing.T, data []byte) {
		points, err := TrackPoints(data)
		if err != nil {
			return
		}
		elevations := make([]float64, len(points))
		for i := range elevations {
			elevations[i] = float64(i)*10.5 - 7
		}
		out, err := SetTrackElevations(data, elevations)
		if err != nil {
			if out != nil {
				t.Fatal("a failure returned a file")
			}
			return
		}

		before, after := tokensOutsideTrackElevations(t, data), tokensOutsideTrackElevations(t, out)
		if strings.Join(before, "\n") != strings.Join(after, "\n") {
			t.Fatalf("the file changed outside track elevations:\nbefore %v\nafter  %v", before, after)
		}
		again, err := TrackPoints(out)
		if err != nil || fmt.Sprint(again) != fmt.Sprint(points) {
			t.Fatalf("track points %v, %v; want %v", again, err, points)
		}
		if parsed, err := ParseGPXFile(out); err == nil {
			for i, p := range parsed.ElevationData.Profile {
				if math.Abs(p.Elevation-elevations[i]) > 0.05 {
					t.Fatalf("point %d: elevation %v, want %v", i, p.Elevation, elevations[i])
				}
			}
		}
	})
}
