// Package dem reads ground elevations from a PMTiles archive of
// terrarium-encoded WebP tiles, such as Mapterhorn's planet.pmtiles.
package dem

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"net/http"

	"bike-map/pmtiles"

	"github.com/paulmach/orb"
	"golang.org/x/image/webp"
)

// Zoom is the zoom elevations are read at: the most detailed of the planet
// archive, a pixel of about 13 m in Switzerland.
const Zoom = 12

// MaxTiles bounds the tiles one call reads, all held in memory at once
// (a Mapterhorn tile is up to a few hundred kB).
const MaxTiles = 100

const tileSize = 512

// maxLat is the edge of Web Mercator.
const maxLat = 85.05112878

// Source is an archive of elevation tiles at Zoom.
type Source struct {
	Client *http.Client
	URL    string
}

// Elevations returns the ground elevation of each point, in metres, in the
// order of the points. It fails if a point is not on the map or its tile is
// not in the archive.
func (s Source) Elevations(ctx context.Context, points []orb.Point) ([]float64, error) {
	if len(points) == 0 {
		return nil, errors.New("no point")
	}
	type at struct {
		i      int
		px, py float64
	}
	byTile := map[uint64][]at{}
	for i, p := range points {
		if !(math.Abs(p.Lon()) <= 180 && math.Abs(p.Lat()) <= maxLat) { // also NaN
			return nil, fmt.Errorf("point %v is not on the map", p)
		}
		x, y, px, py := pixel(p)
		id := pmtiles.TileID(Zoom, x, y)
		byTile[id] = append(byTile[id], at{i, px, py})
	}
	if len(byTile) > MaxTiles {
		return nil, fmt.Errorf("the points cross %d tiles, more than %d", len(byTile), MaxTiles)
	}

	ids := make([]uint64, 0, len(byTile))
	for id := range byTile {
		ids = append(ids, id)
	}
	tiles, err := pmtiles.Tiles(ctx, s.Client, s.URL, ids)
	if err != nil {
		return nil, err
	}

	out := make([]float64, len(points))
	for id, pts := range byTile {
		data, ok := tiles[id]
		if !ok {
			return nil, fmt.Errorf("no elevation tile for point %v", points[pts[0].i])
		}
		img, err := webp.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("elevation tile of point %v: %w", points[pts[0].i], err)
		}
		if b := img.Bounds(); b.Dx() != tileSize || b.Dy() != tileSize {
			return nil, fmt.Errorf("elevation tile of %dx%d pixels, want %d", b.Dx(), b.Dy(), tileSize)
		}
		for _, p := range pts {
			out[p.i] = elevationAt(img, p.px, p.py)
		}
	}
	return out, nil
}

// pixel returns the tile of p at Zoom and where p is in it, in pixels from
// its north-west corner.
func pixel(p orb.Point) (x, y uint32, px, py float64) {
	n := float64(uint32(1) << Zoom)
	r := p.Lat() * math.Pi / 180
	fx := (p.Lon() + 180) / 360 * n
	fy := (1 - math.Log(math.Tan(r)+1/math.Cos(r))/math.Pi) / 2 * n
	fx, fy = min(max(fx, 0), n-1e-9), min(max(fy, 0), n-1e-9) // 180° is the last column
	return uint32(fx), uint32(fy), (fx - math.Floor(fx)) * tileSize, (fy - math.Floor(fy)) * tileSize
}

// elevationAt interpolates the elevation at x, y pixels from the tile's
// north-west corner between the centres of the four nearest pixels. Past the
// outer pixel centres it holds the edge pixels' value.
func elevationAt(img image.Image, x, y float64) float64 {
	b := img.Bounds()
	u, v := x-0.5, y-0.5
	c0, r0 := math.Floor(u), math.Floor(v)
	fu, fv := u-c0, v-r0
	at := func(c, r float64) float64 {
		col := b.Min.X + int(min(max(c, 0), float64(b.Dx()-1)))
		row := b.Min.Y + int(min(max(r, 0), float64(b.Dy()-1)))
		return terrarium(img, col, row)
	}
	top := at(c0, r0)*(1-fu) + at(c0+1, r0)*fu
	bottom := at(c0, r0+1)*(1-fu) + at(c0+1, r0+1)*fu
	return top*(1-fv) + bottom*fv
}

// terrarium decodes the elevation of a pixel: R*256 + G + B/256 - 32768.
func terrarium(img image.Image, col, row int) float64 {
	c := color.NRGBAModel.Convert(img.At(col, row)).(color.NRGBA) // not premultiplied by alpha
	return float64(c.R)*256 + float64(c.G) + float64(c.B)/256 - 32768
}
