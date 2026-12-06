package utils

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/paulmach/orb"
)

// DEMMark ends a GPX whose track elevations were set from the elevation
// model, so they are not looked up again.
const DEMMark = "<!-- bike-map: track elevations from Mapterhorn -->"

// HasDEMMark tells whether the track elevations of a GPX were set from the
// elevation model.
func HasDEMMark(data []byte) bool {
	return bytes.HasSuffix(bytes.TrimRight(data, " \t\r\n"), []byte(DEMMark))
}

// TrackPoints returns the position of every track point of the GPX, of all
// its tracks, in document order.
func TrackPoints(data []byte) ([]orb.Point, error) {
	points, err := scanTrackPoints(data)
	if err != nil {
		return nil, err
	}
	out := make([]orb.Point, len(points))
	for i, p := range points {
		out[i] = p.at
	}
	return out, nil
}

// SetTrackElevations returns the GPX with the elevation of each track point,
// in the order of TrackPoints, set to elevations, and DEMMark at its end.
// Nothing else changes, byte for byte: a point's <ele> keeps its place, a
// point without one gets it as its first child (where GPX puts it). A file
// it cannot edit that way is an error, and no file is returned.
func SetTrackElevations(data []byte, elevations []float64) ([]byte, error) {
	points, err := scanTrackPoints(data)
	if err != nil {
		return nil, err
	}
	if len(points) != len(elevations) {
		return nil, fmt.Errorf("%d elevations for %d track points", len(elevations), len(points))
	}

	var out bytes.Buffer
	out.Grow(len(data) + len(points)*16 + len(DEMMark) + 2)
	last := 0
	for i, p := range points {
		e := math.Round(elevations[i]*10) / 10
		if math.IsNaN(e) || math.IsInf(e, 0) {
			return nil, fmt.Errorf("elevation %v of track point %d", elevations[i], i)
		}
		if e == 0 {
			e = 0 // not -0
		}
		out.Write(data[last:p.start])
		out.WriteString(p.open)
		out.WriteString(strconv.FormatFloat(e, 'f', 1, 64))
		out.WriteString(p.close)
		last = p.end
	}
	out.Write(data[last:])
	if !HasDEMMark(data) {
		out.WriteString("\n" + DEMMark + "\n")
	}
	return out.Bytes(), nil
}

// trackPoint is where a track point is and how to set its elevation:
// data[start:end] becomes open + elevation + close.
type trackPoint struct {
	at          orb.Point
	start, end  int
	open, close string
}

// scanTrackPoints finds the track points of a GPX, as ParseGPXFile reads
// them: gpx/trk/trkseg/trkpt and its <ele>, by local name.
func scanTrackPoints(data []byte) ([]trackPoint, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	var (
		points []trackPoint
		path   []string
		pt     *trackPoint // the track point being read
		ptDone bool        // its elevation is placed
		inEle  bool
	)
	for {
		start := int(d.InputOffset())
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		end := int(d.InputOffset())

		switch tok := tok.(type) {
		case xml.StartElement:
			if inEle {
				return nil, errors.New("markup in an <ele>")
			}
			path = append(path, tok.Name.Local)
			raw := string(data[start:end])
			selfClosing := strings.HasSuffix(raw, "/>")
			name := rawName(raw)

			switch {
			case strings.Join(path, "/") == "gpx/trk/trkseg/trkpt":
				at, err := position(tok)
				if err != nil {
					return nil, err
				}
				pt, ptDone = &trackPoint{at: at}, false
				ele := elementName(name, "ele")
				if selfClosing {
					// <trkpt …/> becomes <trkpt …><ele>…</ele></trkpt>.
					pt.start, pt.end = end-2, end
					pt.open, pt.close = "><"+ele+">", "</"+ele+"></"+name+">"
				} else {
					// Until an <ele> shows up: insert one first.
					pt.start, pt.end = end, end
					pt.open, pt.close = "<"+ele+">", "</"+ele+">"
				}

			case pt != nil && len(path) == 5 && tok.Name.Local == "ele":
				if ptDone {
					return nil, errors.New("a track point with two <ele>")
				}
				ptDone = true
				if selfClosing {
					pt.start, pt.end = start, end
					pt.open, pt.close = "<"+name+">", "</"+name+">"
				} else {
					pt.start, pt.end = end, -1 // up to </ele>
					pt.open, pt.close = "", ""
					inEle = true
				}
			}

		case xml.EndElement:
			if inEle && len(path) == 5 {
				pt.end = start
				inEle = false
			}
			if pt != nil && len(path) == 4 {
				points = append(points, *pt)
				pt = nil
			}
			path = path[:len(path)-1]

		case xml.CharData:
			// Text, CDATA included, is what an <ele> may hold.

		default:
			if inEle {
				return nil, errors.New("markup in an <ele>")
			}
		}
	}
	if len(points) == 0 {
		return nil, errors.New("no track point")
	}
	return points, nil
}

// rawName is the element name as written in its start tag, prefix included.
func rawName(tag string) string {
	tag = tag[1:]
	if i := strings.IndexAny(tag, " \t\r\n/>"); i >= 0 {
		return tag[:i]
	}
	return tag
}

// elementName is local with the prefix of the sibling name, if any.
func elementName(sibling, local string) string {
	if i := strings.IndexByte(sibling, ':'); i >= 0 {
		return sibling[:i+1] + local
	}
	return local
}

// position reads lat and lon like encoding/xml would.
func position(tok xml.StartElement) (orb.Point, error) {
	var lat, lon *float64
	for _, a := range tok.Attr {
		if a.Name.Space != "" {
			continue
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(a.Value), 64)
		switch a.Name.Local {
		case "lat":
			if err != nil {
				return orb.Point{}, fmt.Errorf("track point latitude %q", a.Value)
			}
			lat = &v
		case "lon":
			if err != nil {
				return orb.Point{}, fmt.Errorf("track point longitude %q", a.Value)
			}
			lon = &v
		}
	}
	if lat == nil || lon == nil {
		return orb.Point{}, errors.New("a track point without lat and lon")
	}
	return orb.Point{*lon, *lat}, nil
}
